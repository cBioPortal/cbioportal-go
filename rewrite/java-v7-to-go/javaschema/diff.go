package javaschema

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// A canonical query lists a table's rows with every internal id replaced by
// the stable key it stands for (a study's identifier, a sample's stable id,
// a mutation's event fields and so on). Two databases hold the same data
// when the canonical rows of every table are the same, whatever ids each
// importer handed out. {d} is the database.
type canonical struct {
	table string
	sql   string
}

// Stable keys of the id-keyed rows other tables point at.
const (
	studyKey   = "(SELECT cancer_study_id, cancer_study_identifier AS study FROM {d}.cancer_study)"
	patientKey = "(SELECT p.internal_id AS internal_id, cs.cancer_study_identifier AS study, p.stable_id AS patient " +
		"FROM {d}.patient p INNER JOIN {d}.cancer_study cs ON cs.cancer_study_id = p.cancer_study_id)"
	sampleKey = "(SELECT s.internal_id AS internal_id, p.study AS study, s.stable_id AS sample, p.patient AS patient " +
		"FROM {d}.sample s INNER JOIN " + patientKey + " p ON p.internal_id = s.patient_id)"
	profileKey = "(SELECT genetic_profile_id, stable_id AS profile, genetic_alteration_type AS alteration_type FROM {d}.genetic_profile)"
	panelKey   = "(SELECT internal_id, stable_id AS panel FROM {d}.gene_panel)"
	// A gene's entity is keyed by its Entrez id, any other entity by its
	// type and stable id.
	entityKey = "(SELECT e.id AS id, multiIf(e.entity_type = 'GENE', concat('GENE:', toString(g.entrez_gene_id)), " +
		"e.entity_type = 'GENESET', concat('GENESET:', gs.external_id), concat(e.entity_type, ':', ifNull(e.stable_id, ''))) AS entity " +
		"FROM {d}.genetic_entity e LEFT JOIN {d}.gene g ON g.genetic_entity_id = e.id " +
		"LEFT JOIN {d}.geneset gs ON gs.genetic_entity_id = e.id)"
	eventKey = "(SELECT mutation_event_id, tuple(entrez_gene_id, chr, start_position, end_position, reference_allele, " +
		"tumor_seq_allele, protein_change, mutation_type) AS event FROM {d}.mutation_event)"
	cnaEventKey = "(SELECT cna_event_id, tuple(entrez_gene_id, alteration) AS event FROM {d}.cna_event)"
	listKey     = "(SELECT list_id, stable_id AS list FROM {d}.sample_list)"
)

var canonicals = []canonical{
	// The tables themselves: their columns and types.
	{"columns", "SELECT table, name, type, position FROM system.columns WHERE database = '{name}' " +
		"AND table NOT LIKE '\\_go\\_%' AND table != 'cbioportal_sequence_state'"},
	{"cancer_study", "SELECT cancer_study_identifier, type_of_cancer_id, name, description, public, pmid, citation, groups, status, " +
		"reference_genome_id FROM {d}.cancer_study"},
	{"cancer_study_tags", "SELECT s.study, t.tags FROM {d}.cancer_study_tags t INNER JOIN " + studyKey + " s USING cancer_study_id"},
	{"type_of_cancer", "SELECT * FROM {d}.type_of_cancer"},
	{"clinical_attribute_meta", "SELECT s.study, m.attr_id, m.display_name, m.description, m.datatype, m.patient_attribute, m.priority " +
		"FROM {d}.clinical_attribute_meta m INNER JOIN " + studyKey + " s USING cancer_study_id"},
	{"patient", "SELECT study, patient FROM " + patientKey},
	{"sample", "SELECT k.study, k.sample, k.patient, s.sample_type FROM {d}.sample s INNER JOIN " + sampleKey + " k USING internal_id"},
	{"clinical_patient", "SELECT k.study, k.patient, c.attr_id, c.attr_value FROM {d}.clinical_patient c FINAL " +
		"INNER JOIN " + patientKey + " k USING internal_id"},
	{"clinical_sample", "SELECT k.study, k.sample, c.attr_id, c.attr_value FROM {d}.clinical_sample c FINAL " +
		"INNER JOIN " + sampleKey + " k USING internal_id"},
	{"sample_list", "SELECT s.study, l.stable_id, l.category, l.name, l.description FROM {d}.sample_list l " +
		"INNER JOIN " + studyKey + " s USING cancer_study_id"},
	{"sample_list_list", "SELECT l.list, k.study, k.sample FROM {d}.sample_list_list sl INNER JOIN " + listKey + " l USING list_id " +
		"INNER JOIN " + sampleKey + " k ON k.internal_id = sl.sample_id"},
	// An event has no stable id; it is its fields and its attributes.
	{"clinical_event", "SELECT k.study, k.patient, e.start_date, e.stop_date, e.event_type, " +
		"arraySort(groupArray((d.key, d.value))) AS data FROM {d}.clinical_event e " +
		"INNER JOIN " + patientKey + " k ON k.internal_id = e.patient_id " +
		"LEFT JOIN {d}.clinical_event_data d ON d.clinical_event_id = e.clinical_event_id " +
		"GROUP BY e.clinical_event_id, k.study, k.patient, e.start_date, e.stop_date, e.event_type"},
	{"genetic_profile", "SELECT gp.stable_id, s.study, gp.genetic_alteration_type, gp.generic_assay_type, gp.datatype, gp.name, " +
		"gp.description, gp.show_profile_in_analysis_tab, gp.pivot_threshold, gp.sort_order, gp.patient_level " +
		"FROM {d}.genetic_profile gp INNER JOIN " + studyKey + " s USING cancer_study_id"},
	{"genetic_profile_link", "SELECT a.profile, b.profile, l.reference_type FROM {d}.genetic_profile_link l " +
		"INNER JOIN " + profileKey + " a ON a.genetic_profile_id = l.referring_genetic_profile_id " +
		"INNER JOIN " + profileKey + " b ON b.genetic_profile_id = l.referred_genetic_profile_id"},
	// The samples of a profile in matrix order.
	{"genetic_profile_samples", "SELECT p.profile, groupArray(k.sample) AS samples FROM (SELECT genetic_profile_id, " +
		"toInt64(id) AS internal_id, n FROM (SELECT genetic_profile_id, arrayFilter(x -> x != '', splitByChar(',', ordered_sample_list)) AS ids " +
		"FROM {d}.genetic_profile_samples FINAL) ARRAY JOIN ids AS id, arrayEnumerate(ids) AS n ORDER BY genetic_profile_id, n) s " +
		"INNER JOIN " + profileKey + " p USING genetic_profile_id INNER JOIN " + sampleKey + " k ON k.internal_id = s.internal_id " +
		"GROUP BY p.profile"},
	{"genetic_alteration", "SELECT p.profile, e.entity, a.values FROM {d}.genetic_alteration a FINAL " +
		"INNER JOIN " + profileKey + " p USING genetic_profile_id INNER JOIN " + entityKey + " e ON e.id = a.genetic_entity_id"},
	// Gene set entities and genes count only for the gene sets there are:
	// cbioportal-core's gene set import leaves the seed's behind.
	{"genetic_entity", "SELECT e.entity FROM " + entityKey + " e INNER JOIN {d}.genetic_entity g USING id " +
		"WHERE g.entity_type != 'GENE' AND (g.entity_type != 'GENESET' OR id IN (SELECT genetic_entity_id FROM {d}.geneset))"},
	{"generic_entity_properties", "SELECT e.entity, p.name, p.value FROM {d}.generic_entity_properties p " +
		"INNER JOIN " + entityKey + " e ON e.id = p.genetic_entity_id"},
	{"sample_profile", "SELECT k.study, k.sample, p.profile, g.panel FROM {d}.sample_profile sp FINAL " +
		"INNER JOIN " + sampleKey + " k ON k.internal_id = sp.sample_id INNER JOIN " + profileKey + " p USING genetic_profile_id " +
		"LEFT JOIN " + panelKey + " g ON g.internal_id = sp.panel_id"},
	{"gene_panel", "SELECT g.stable_id, g.description, arraySort(groupArray(l.gene_id)) FROM {d}.gene_panel g " +
		"LEFT JOIN {d}.gene_panel_list l ON l.internal_id = g.internal_id GROUP BY g.stable_id, g.description"},
	// Events are shared between studies; each distinct event once.
	{"mutation_event", "SELECT DISTINCT * EXCEPT mutation_event_id FROM {d}.mutation_event"},
	{"mutation", "SELECT p.profile, k.study, k.sample, e.event, m.* EXCEPT (mutation_event_id, genetic_profile_id, sample_id) " +
		"FROM {d}.mutation m INNER JOIN " + profileKey + " p USING genetic_profile_id " +
		"INNER JOIN " + sampleKey + " k ON k.internal_id = m.sample_id INNER JOIN " + eventKey + " e USING mutation_event_id"},
	{"mutation_count_by_keyword", "SELECT p.profile, c.* EXCEPT genetic_profile_id FROM {d}.mutation_count_by_keyword c " +
		"INNER JOIN " + profileKey + " p USING genetic_profile_id"},
	// cbioportal-core writes these rows with mutation_event_id 0, which no
	// event has; such rows keep the 0, so the copy's linked rows differ.
	{"allele_specific_copy_number", "SELECT p.profile, k.study, k.sample, a.mutation_event_id = 0, e.event, " +
		"a.* EXCEPT (mutation_event_id, genetic_profile_id, sample_id) " +
		"FROM {d}.allele_specific_copy_number a INNER JOIN " + profileKey + " p USING genetic_profile_id " +
		"INNER JOIN " + sampleKey + " k ON k.internal_id = a.sample_id LEFT JOIN " + eventKey + " e USING mutation_event_id"},
	// The event a driver annotation is for, by the kind of its profile.
	{"alteration_driver_annotation", "SELECT p.profile, k.study, k.sample, multiIf(" +
		"p.alteration_type IN ('MUTATION_EXTENDED', 'MUTATION_UNCALLED'), toString(me.event), " +
		"p.alteration_type = 'COPY_NUMBER_ALTERATION', toString(ce.event), " +
		"toString(tuple(sv.site1_entrez_gene_id, sv.site2_entrez_gene_id, sv.site1_position, sv.site2_position, sv.event_info))) AS event, " +
		"a.driver_filter, a.driver_filter_annotation, a.driver_tiers_filter, a.driver_tiers_filter_annotation " +
		"FROM {d}.alteration_driver_annotation a INNER JOIN " + profileKey + " p USING genetic_profile_id " +
		"INNER JOIN " + sampleKey + " k ON k.internal_id = a.sample_id " +
		"LEFT JOIN " + eventKey + " me ON me.mutation_event_id = a.alteration_event_id " +
		"LEFT JOIN " + cnaEventKey + " ce ON ce.cna_event_id = a.alteration_event_id " +
		"LEFT JOIN {d}.structural_variant sv ON sv.internal_id = a.alteration_event_id"},
	{"cna_event", "SELECT DISTINCT entrez_gene_id, alteration FROM {d}.cna_event"},
	{"sample_cna_event", "SELECT p.profile, k.study, k.sample, e.event, s.annotation_json FROM {d}.sample_cna_event s " +
		"INNER JOIN " + profileKey + " p USING genetic_profile_id INNER JOIN " + sampleKey + " k ON k.internal_id = s.sample_id " +
		"INNER JOIN " + cnaEventKey + " e USING cna_event_id"},
	{"structural_variant", "SELECT p.profile, k.study, k.sample, v.* EXCEPT (internal_id, genetic_profile_id, sample_id) " +
		"FROM {d}.structural_variant v INNER JOIN " + profileKey + " p USING genetic_profile_id " +
		"INNER JOIN " + sampleKey + " k ON k.internal_id = v.sample_id"},
	{"copy_number_seg", "SELECT s.study, k.sample, c.chr, c.start, c.end, c.num_probes, c.segment_mean FROM {d}.copy_number_seg c " +
		"INNER JOIN " + studyKey + " s USING cancer_study_id INNER JOIN " + sampleKey + " k ON k.internal_id = c.sample_id"},
	{"copy_number_seg_file", "SELECT s.study, f.reference_genome_id, f.description, f.filename FROM {d}.copy_number_seg_file f " +
		"INNER JOIN " + studyKey + " s USING cancer_study_id"},
	{"gistic", "SELECT s.study, g.chromosome, g.cytoband, g.wide_peak_start, g.wide_peak_end, g.q_value, g.amp, " +
		"arraySort(groupArray(gg.entrez_gene_id)) FROM {d}.gistic g INNER JOIN " + studyKey + " s USING cancer_study_id " +
		"LEFT JOIN {d}.gistic_to_gene gg ON gg.gistic_roi_id = g.gistic_roi_id " +
		"GROUP BY g.gistic_roi_id, s.study, g.chromosome, g.cytoband, g.wide_peak_start, g.wide_peak_end, g.q_value, g.amp"},
	{"mut_sig", "SELECT s.study, m.* EXCEPT cancer_study_id FROM {d}.mut_sig m INNER JOIN " + studyKey + " s USING cancer_study_id"},
	{"resource_definition", "SELECT s.study, r.* EXCEPT cancer_study_id FROM {d}.resource_definition r " +
		"INNER JOIN " + studyKey + " s USING cancer_study_id"},
	// Resources name their patient and sample by stable id.
	{"resource", "SELECT s.study, r.* EXCEPT (internal_id, cancer_study_id) FROM {d}.resource r " +
		"INNER JOIN " + studyKey + " s USING cancer_study_id"},
	{"info", "SELECT * FROM {d}.info"},
	// Reference data.
	{"gene", "SELECT * FROM {d}.gene"},
	{"gene_alias", "SELECT * FROM {d}.gene_alias"},
	{"reference_genome", "SELECT * FROM {d}.reference_genome"},
	{"reference_genome_gene", "SELECT * FROM {d}.reference_genome_gene"},
	{"geneset", "SELECT g.* EXCEPT genetic_entity_id FROM {d}.geneset g"},
	{"geneset_gene", "SELECT * FROM {d}.geneset_gene WHERE geneset_id IN (SELECT id FROM {d}.geneset)"},
	{"geneset_hierarchy_node", "SELECT * FROM {d}.geneset_hierarchy_node"},
	{"geneset_hierarchy_leaf", "SELECT * FROM {d}.geneset_hierarchy_leaf"},
	// Derived tables, without the internal ids some of them carry.
	{"sample_derived", "SELECT * EXCEPT (internal_id, patient_internal_id) FROM {d}.sample_derived"},
	{"clinical_data_derived", "SELECT * EXCEPT internal_id FROM {d}.clinical_data_derived"},
	{"clinical_event_derived", "SELECT * EXCEPT (clinical_event_id, patient_id) FROM {d}.clinical_event_derived"},
	{"clinical_event_data_derived", "SELECT * FROM {d}.clinical_event_data_derived"},
	{"gene_panel_to_gene_derived", "SELECT * FROM {d}.gene_panel_to_gene_derived"},
	{"generic_assay_data_derived", "SELECT * EXCEPT genetic_entity_id FROM {d}.generic_assay_data_derived"},
	{"generic_assay_meta_derived", "SELECT * FROM {d}.generic_assay_meta_derived"},
	{"generic_assay_profile_entity_derived", "SELECT * FROM {d}.generic_assay_profile_entity_derived"},
	{"genetic_alteration_derived", "SELECT * FROM {d}.genetic_alteration_derived"},
	{"genomic_event_derived", "SELECT * FROM {d}.genomic_event_derived"},
	{"mutation_derived", "SELECT * EXCEPT sampleInternalId FROM {d}.mutation_derived"},
	{"sample_to_gene_panel_derived", "SELECT * FROM {d}.sample_to_gene_panel_derived"},
}

// knownDiffs are tables whose rows differ on purpose, with the reason.
var knownDiffs = map[string]string{
	"allele_specific_copy_number": "cbioportal-core writes allele-specific copy number with event id 0; the copy links " +
		"each row to its mutation's event, as www.cbioportal.org's data are",
	"geneset_gene": "cbioportal-core's gene set import keeps the seed's gene set genes, so a new gene set " +
		"also lists the genes of the seed's gene set with the same id; go lists only the gene set's own genes",
}

// TableDiff is how one table's canonical rows differ between two databases.
type TableDiff struct {
	Table      string
	RowsA      uint64
	RowsB      uint64
	OnlyA      uint64 // rows (with repeats) in A and not in B
	OnlyB      uint64
	ExamplesA  []string
	ExamplesB  []string
	QueryError string
}

// Same reports whether the table holds the same rows in both databases.
func (d TableDiff) Same() bool { return d.QueryError == "" && d.OnlyA == 0 && d.OnlyB == 0 }

func canonicalSQL(c canonical, db string) string {
	return strings.NewReplacer("{d}", "`"+db+"`", "{name}", db).Replace(c.sql)
}

// Diff compares the canonical rows of each table (all when tables is empty)
// of databases a and b, and gives up to examples rows only one side has.
func Diff(c *ch.Client, a, b string, tables []string, examples int) ([]TableDiff, error) {
	want := map[string]bool{}
	for _, t := range tables {
		want[t] = true
	}
	var out []TableDiff
	for _, can := range canonicals {
		if len(want) > 0 && !want[can.table] {
			continue
		}
		out = append(out, diffTable(c, can, a, b, examples))
	}
	var unknown []string
	for t := range want {
		if !slices.ContainsFunc(canonicals, func(c canonical) bool { return c.table == t }) {
			unknown = append(unknown, t)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return out, fmt.Errorf("no canonical query for %s", strings.Join(unknown, ", "))
	}
	return out, nil
}

func diffTable(c *ch.Client, can canonical, a, b string, examples int) TableDiff {
	d := TableDiff{Table: can.table}
	qa, qb := canonicalSQL(can, a), canonicalSQL(can, b)
	// Each distinct row with how many more times A has it than B.
	balance := fmt.Sprintf("SELECT h, sum(n) AS n FROM (SELECT cityHash64(tuple(*)) AS h, toInt64(1) AS n FROM (%s) "+
		"UNION ALL SELECT cityHash64(tuple(*)) AS h, toInt64(-1) AS n FROM (%s)) GROUP BY h HAVING n != 0", qa, qb)
	text, err := c.Execute(fmt.Sprintf("SELECT (SELECT count() FROM (%s)), (SELECT count() FROM (%s)), "+
		"sumIf(n, n > 0), -sumIf(n, n < 0) FROM (%s) FORMAT TabSeparated", qa, qb, balance))
	if err != nil {
		d.QueryError = err.Error()
		return d
	}
	if _, err := fmt.Sscan(text, &d.RowsA, &d.RowsB, &d.OnlyA, &d.OnlyB); err != nil {
		d.QueryError = fmt.Sprintf("reading counts %q: %v", text, err)
		return d
	}
	if examples > 0 && !d.Same() {
		d.ExamplesA = exampleRows(c, qa, balance, "n > 0", examples)
		d.ExamplesB = exampleRows(c, qb, balance, "n < 0", examples)
	}
	return d
}

func exampleRows(c *ch.Client, q, balance, side string, limit int) []string {
	text, err := c.Execute(fmt.Sprintf("SELECT * FROM (%s) WHERE cityHash64(tuple(*)) IN (SELECT h FROM (%s) WHERE %s) "+
		"ORDER BY ALL LIMIT %d FORMAT TabSeparated", q, balance, side, limit))
	if err != nil {
		return []string{"(error: " + err.Error() + ")"}
	}
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// WriteReport prints one line per table and the example rows of each that
// differs; it reports whether every table is the same.
func WriteReport(w io.Writer, diffs []TableDiff, a, b string) bool {
	same := true
	for _, d := range diffs {
		switch {
		case d.QueryError != "":
			same = false
			fmt.Fprintf(w, "ERROR %-38s %s\n", d.Table, firstLine(d.QueryError))
		case d.Same():
			fmt.Fprintf(w, "same  %-38s %d rows\n", d.Table, d.RowsA)
		case knownDiffs[d.Table] != "":
			fmt.Fprintf(w, "known %-38s %s %d rows, %s %d: %s\n", d.Table, a, d.RowsA, b, d.RowsB, knownDiffs[d.Table])
		default:
			same = false
			fmt.Fprintf(w, "DIFF  %-38s %s %d rows, %s %d; only in %s %d, only in %s %d\n",
				d.Table, a, d.RowsA, b, d.RowsB, a, d.OnlyA, b, d.OnlyB)
			for _, r := range d.ExamplesA {
				fmt.Fprintf(w, "        < %s\n", r)
			}
			for _, r := range d.ExamplesB {
				fmt.Fprintf(w, "        > %s\n", r)
			}
		}
	}
	return same
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
