package javaschema

import (
	"fmt"
	"strings"
)

// goDerived are the *_derived tables go's import builds with the same rows
// as Java's; the written studies' rows are copied (go's tables are scoped
// by sql). A column can take another value where go's differs on purpose.
var goDerived = []struct {
	table    string
	override map[string]string
	join     string
	// parts copies one study and profile type at a time, listing a
	// study's profile types from these tables of go's: these tables have a
	// row per sample and gene or entity, billions for a few large studies,
	// more than one query can insert within its time and memory limits.
	parts []string
}{
	{table: "sample_to_gene_panel_derived"},
	{table: "gene_panel_to_gene_derived"},
	// go's sample_derived carries go's internal ids; the scoped table maps
	// them, but the patient's id needs its own map.
	{table: "sample_derived", override: map[string]string{
		"patient_internal_id": lookup("t.patient_internal_id", "old", "new", "_go_map_patient"),
		"internal_id":         lookup("t.internal_id", "old", "new", "_go_map_sample")}},
	// go leaves a copy-number event's mutation status empty, and the
	// driver fields of its annotation that were not given; Java's are NA.
	{table: "genomic_event_derived", override: map[string]string{
		"mutation_status":                "if(t.variant_type = 'cna', 'NA', t.mutation_status)",
		"driver_filter":                  cnaDriver("driver_filter"),
		"driver_filter_annotation":       cnaDriver("driver_filter_annotation"),
		"driver_tiers_filter":            cnaDriver("driver_tiers_filter"),
		"driver_tiers_filter_annotation": cnaDriver("driver_tiers_filter_annotation"),
	}},
	{table: "clinical_event_data_derived"},
	{table: "genetic_alteration_derived", parts: []string{"genetic_alteration_lines", "genetic_alteration_cells"}},
	// Generic assay entities have this database's ids.
	{table: "generic_assay_data_derived", override: map[string]string{"genetic_entity_id": "e.id"},
		join:  " INNER JOIN (SELECT id, stable_id FROM genetic_entity WHERE entity_type = 'GENERIC_ASSAY') e ON e.stable_id = t.entity_stable_id",
		parts: []string{"generic_assay_data_derived"}},
}

func cnaDriver(col string) string {
	annotated := "(t.driver_filter != '' OR t.driver_filter_annotation != '' OR t.driver_tiers_filter != '' OR t.driver_tiers_filter_annotation != '')"
	return "if(t.variant_type = 'cna' AND " + annotated + " AND t." + col + " = '', 'NA', t." + col + ")"
}

// derivedSteps build the *_derived tables go has no copy of from this
// database's own tables, for the written studies (_go_written_study, their
// ids here). go keeps only clinical values that are set, where Java has a
// row for every attribute of every sample and patient, and go numbers
// timeline events its own way.
var derivedSteps = []string{
	"CREATE TABLE _go_written_study ENGINE = MergeTree ORDER BY id AS SELECT new AS id FROM _go_map_study",
	// Every sample attribute of a study for each of its samples, empty
	// when the sample has no value, and the same for patients.
	"INSERT INTO clinical_data_derived (internal_id, sample_unique_id, patient_unique_id, attribute_name, attribute_value, " +
		"cancer_study_identifier, type) SELECT sd.internal_id, sd.sample_unique_id, sd.patient_unique_id, m.attr_id, " +
		"ifNull(c.attr_value, ''), cs.cancer_study_identifier, 'sample' FROM sample_derived sd " +
		"INNER JOIN cancer_study cs ON cs.cancer_study_identifier = sd.cancer_study_identifier " +
		"INNER JOIN clinical_attribute_meta m ON m.cancer_study_id = cs.cancer_study_id " +
		"LEFT JOIN clinical_sample c ON c.internal_id = sd.internal_id AND c.attr_id = m.attr_id " +
		"WHERE m.patient_attribute = 0 AND cs.cancer_study_id IN (SELECT id FROM _go_written_study)",
	"INSERT INTO clinical_data_derived (internal_id, sample_unique_id, patient_unique_id, attribute_name, attribute_value, " +
		"cancer_study_identifier, type) SELECT p.internal_id, '', concat(cs.cancer_study_identifier, '_', p.stable_id), m.attr_id, " +
		"ifNull(c.attr_value, ''), cs.cancer_study_identifier, 'patient' FROM patient p " +
		"INNER JOIN cancer_study cs ON cs.cancer_study_id = p.cancer_study_id " +
		"INNER JOIN clinical_attribute_meta m ON m.cancer_study_id = cs.cancer_study_id " +
		"LEFT JOIN clinical_patient c ON c.internal_id = p.internal_id AND c.attr_id = m.attr_id " +
		"WHERE m.patient_attribute = 1 AND cs.cancer_study_id IN (SELECT id FROM _go_written_study)",
	"INSERT INTO clinical_event_derived (clinical_event_id, patient_id, patient_stable_id, start_date, stop_date, event_type, " +
		"cancer_study_identifier) SELECT e.clinical_event_id, e.patient_id, p.stable_id, e.start_date, e.stop_date, e.event_type, " +
		"cs.cancer_study_identifier FROM clinical_event e INNER JOIN patient p ON p.internal_id = e.patient_id " +
		"INNER JOIN cancer_study cs ON cs.cancer_study_id = p.cancer_study_id WHERE cs.cancer_study_id IN (SELECT id FROM _go_written_study)",
	// Each mutation with its event, gene, driver annotation and
	// allele-specific copy number.
	"INSERT INTO mutation_derived SELECT gp.stable_id, s.stable_id, s.internal_id, p.stable_id, m.entrez_gene_id, " +
		"cs.cancer_study_identifier, m.center, m.mutation_status, m.validation_status, m.tumor_alt_count, m.tumor_ref_count, " +
		"m.normal_alt_count, m.normal_ref_count, m.amino_acid_change, e.chr, e.start_position, e.end_position, e.reference_allele, " +
		"e.tumor_seq_allele, e.protein_change, e.mutation_type, e.ncbi_build, e.variant_type, e.refseq_mrna_id, e.protein_pos_start, " +
		"e.protein_pos_end, e.keyword, m.annotation_json, d.driver_filter, d.driver_filter_annotation, d.driver_tiers_filter, " +
		"d.driver_tiers_filter_annotation, g.entrez_gene_id, g.hugo_gene_symbol, g.type, a.ascn_integer_copy_number, " +
		"nullIf(a.ascn_method, ''), a.ccf_expected_copies_upper, a.ccf_expected_copies, a.clonal, a.minor_copy_number, " +
		"a.expected_alt_copies, a.total_copy_number FROM mutation m " +
		"INNER JOIN genetic_profile gp ON gp.genetic_profile_id = m.genetic_profile_id " +
		"INNER JOIN sample s ON s.internal_id = m.sample_id INNER JOIN patient p ON p.internal_id = s.patient_id " +
		"INNER JOIN cancer_study cs ON cs.cancer_study_id = p.cancer_study_id " +
		"LEFT JOIN alteration_driver_annotation d ON d.genetic_profile_id = m.genetic_profile_id AND d.sample_id = m.sample_id " +
		"AND d.alteration_event_id = m.mutation_event_id " +
		"INNER JOIN mutation_event e ON e.mutation_event_id = m.mutation_event_id INNER JOIN gene g ON g.entrez_gene_id = m.entrez_gene_id " +
		"LEFT JOIN allele_specific_copy_number a ON a.mutation_event_id = m.mutation_event_id " +
		"AND a.genetic_profile_id = m.genetic_profile_id AND a.sample_id = m.sample_id " +
		"WHERE gp.cancer_study_id IN (SELECT id FROM _go_written_study)",
	"INSERT INTO generic_assay_profile_entity_derived (profile_stable_id, entity_stable_id) " +
		"SELECT DISTINCT gp.stable_id, ge.stable_id FROM genetic_alteration a " +
		"INNER JOIN genetic_profile gp ON gp.genetic_profile_id = a.genetic_profile_id INNER JOIN genetic_entity ge ON ge.id = a.genetic_entity_id " +
		"WHERE gp.genetic_alteration_type = 'GENERIC_ASSAY' AND gp.cancer_study_id IN (SELECT id FROM _go_written_study)",
	// Generic assay entities are shared, so their table is built again:
	// each entity's properties with a value, in the order stored.
	"TRUNCATE TABLE generic_assay_meta_derived",
	"INSERT INTO generic_assay_meta_derived (entity_stable_id, entity_type, properties) " +
		"SELECT ge.stable_id, ge.entity_type, CAST((groupArrayIf(p.name, p.value != ''), groupArrayIf(p.value, p.value != '')) " +
		"AS Map(String, String)) FROM genetic_entity ge LEFT JOIN (SELECT * FROM generic_entity_properties ORDER BY id) p " +
		"ON p.genetic_entity_id = ge.id WHERE ge.entity_type = 'GENERIC_ASSAY' GROUP BY ge.stable_id, ge.entity_type",
}

// derived fills the written studies' rows of the *_derived tables: copies
// of go's where it has them in Java's shape, and derivedSteps for the
// others. It also adds the sample_profile rows Java adds for samples only
// in a mutation case list.
func (w *writer) derived() error {
	for _, d := range goDerived {
		if ok, err := w.exists(w.cfg.DB, d.table); err != nil {
			return err
		} else if !ok {
			continue
		}
		cols, err := w.columns(w.j.Database(), d.table)
		if err != nil {
			return err
		}
		sel := make([]string, len(cols))
		for i, c := range cols {
			sel[i] = "t.`" + c + "`"
			if e, ok := d.override[c]; ok {
				sel[i] = e
			}
		}
		from := "{g}." + d.table
		if d.table == "sample_derived" || d.table == "gene_panel_to_gene_derived" || d.parts != nil {
			// Read unmapped: the overrides map the ids. Gene panels are
			// shared, so only those not yet listed are added. A table
			// copied in parts is filtered by its study and profile type only: through the
			// scoped subquery, go's genetic_alteration_derived view runs
			// out of memory on a study of thousands of samples.
			from = "`" + w.cfg.DB + "`.`" + d.table + "`"
		}
		q := fmt.Sprintf("INSERT INTO `%s` (`%s`) SELECT %s FROM %s t%s", d.table, strings.Join(cols, "`, `"), strings.Join(sel, ", "), from, d.join)
		switch d.table {
		case "sample_derived":
			q += " WHERE t.cancer_study_identifier IN (SELECT study_id FROM _go_scope)"
		case "gene_panel_to_gene_derived":
			q += " WHERE t.gene_panel_id NOT IN (SELECT gene_panel_id FROM gene_panel_to_gene_derived)"
		}
		if d.parts == nil {
			if _, err := w.exec(q); err != nil {
				return fmt.Errorf("%s: %w", d.table, err)
			}
			continue
		}
		studies, err := w.scopeStudies()
		if err != nil {
			return err
		}
		for _, id := range studies {
			types, err := w.profileTypes(d.parts, id)
			if err != nil {
				return fmt.Errorf("%s of %s: %w", d.table, id, err)
			}
			for _, pt := range types {
				where := " WHERE t.cancer_study_identifier = '" + sqlString(id) + "' AND t.profile_type = '" + sqlString(pt) + "'"
				if _, err := w.exec(q + where + partSettings); err != nil {
					return fmt.Errorf("%s of %s, %s: %w", d.table, id, pt, err)
				}
			}
		}
	}
	if _, err := w.exec("INSERT INTO sample_profile (sample_id, genetic_profile_id, panel_id) " +
		"SELECT toInt64(s.internal_id), p.genetic_profile_id, NULL FROM {g}.sample_profile sp " +
		"INNER JOIN {g}.sample s ON s.study_id = sp.study_id AND s.sample_id = sp.sample_id " +
		"INNER JOIN _go_profile p ON p.molecular_profile_id = sp.molecular_profile_id WHERE sp.case_list_only = 1"); err != nil {
		return fmt.Errorf("sample_profile: %w", err)
	}
	for _, s := range derivedSteps {
		if _, err := w.j.Execute(s); err != nil {
			return fmt.Errorf("%.60s: %w", s, err)
		}
	}
	return nil
}

// scopeStudies lists the studies being written (_go_scope).
func (w *writer) scopeStudies() ([]string, error) {
	text, err := w.j.Execute("SELECT study_id FROM _go_scope ORDER BY study_id FORMAT TabSeparatedRaw")
	if err != nil {
		return nil, err
	}
	return strings.Fields(text), nil
}

// partSettings read go's rows in small blocks: a row of
// genetic_alteration_lines holds a gene's values for all of a study's
// samples, thousands of them. The inserted blocks stay large.
const partSettings = " SETTINGS max_block_size = 256, min_insert_block_size_rows = 1048576"

// profileTypes lists a study's profile types in go's tables.
func (w *writer) profileTypes(tables []string, study string) ([]string, error) {
	sel := make([]string, len(tables))
	for i, t := range tables {
		sel[i] = fmt.Sprintf("SELECT profile_type FROM `%s`.`%s` WHERE cancer_study_identifier = '%s'", w.cfg.DB, t, sqlString(study))
	}
	text, err := w.j.Execute("SELECT DISTINCT profile_type FROM (" + strings.Join(sel, " UNION ALL ") + ") ORDER BY profile_type FORMAT TabSeparatedRaw")
	if err != nil {
		return nil, err
	}
	var types []string
	for _, line := range strings.Split(text, "\n") {
		if line != "" {
			types = append(types, line)
		}
	}
	return types, nil
}

func (w *writer) columns(db, table string) ([]string, error) {
	text, err := w.j.Execute(fmt.Sprintf("SELECT name FROM system.columns WHERE database = '%s' AND table = '%s' "+
		"ORDER BY position FORMAT TabSeparatedRaw", sqlString(db), sqlString(table)))
	if err != nil {
		return nil, err
	}
	return strings.Fields(text), nil
}
