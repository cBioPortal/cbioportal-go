package javaschema

import (
	"bufio"
	_ "embed"
	"fmt"
	"io"
	"strings"
)

// schemaSQL creates Java's tables.
//
//go:embed schema.sql
var schemaSQL string

// statements splits a SQL script into its statements: comment lines are
// dropped and a statement ends with a line ending in ";".
func statements(r io.Reader) ([]string, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<30)
	var out []string
	var cur strings.Builder
	for sc.Scan() {
		line := sc.Text()
		trim := strings.TrimSpace(line)
		if cur.Len() == 0 && (trim == "" || strings.HasPrefix(trim, "--")) {
			continue
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
		if strings.HasSuffix(trim, ";") {
			out = append(out, strings.TrimSuffix(strings.TrimSpace(cur.String()), ";"))
			cur.Reset()
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out, nil
}

// The info row of release v7.2.8's schema; geneset_version is go's when it
// has loaded gene sets.
const (
	dbSchemaVersion  = "3.1.0"
	genesetVersion   = "msigdb_v2025.1.Hs"
	geneTableVersion = "hgnc_v7_2025.10.7"
)

// reference fills a new database's reference tables from go's reference
// database: genes and their entities, aliases, reference genomes, cancer
// types and, when go has loaded them, gene sets with their hierarchy.
func (w *writer) reference() error {
	steps := []string{
		"INSERT INTO gene (entrez_gene_id, hugo_gene_symbol, genetic_entity_id, type) " +
			"SELECT entrez_gene_id, hugo_gene_symbol, genetic_entity_id, type FROM {f}.gene",
		"INSERT INTO genetic_entity (id, entity_type, stable_id) SELECT genetic_entity_id, 'GENE', NULL FROM {f}.gene",
		"INSERT INTO gene_alias (entrez_gene_id, gene_alias) SELECT entrez_gene_id, gene_alias FROM {f}.gene_alias",
		"INSERT INTO reference_genome (reference_genome_id, species, name, build_name, genome_size, url, release_date) " +
			"SELECT reference_genome_id, species, name, build_name, genome_size, url, parseDateTime64BestEffortOrNull(release_date, 6) " +
			"FROM {f}.reference_genome",
		"INSERT INTO reference_genome_gene (entrez_gene_id, reference_genome_id, chr, cytoband, start, end) " +
			"SELECT entrez_gene_id, reference_genome_id, chr, cytoband, start, end FROM {f}.reference_genome_gene",
		"INSERT INTO type_of_cancer (type_of_cancer_id, name, dedicated_color, short_name, parent) " +
			"SELECT type_of_cancer_id, name, dedicated_color, short_name, parent FROM {f}.type_of_cancer",
	}
	for _, s := range steps {
		if _, err := w.exec(s); err != nil {
			return fmt.Errorf("%.60s: %w", s, err)
		}
	}
	version := genesetVersion
	hasGenesets := true
	for _, t := range []string{"geneset", "geneset_gene", "geneset_hierarchy_node", "geneset_hierarchy_leaf", "geneset_info"} {
		ok, err := w.exists(w.cfg.RefDB, t)
		if err != nil {
			return err
		}
		hasGenesets = hasGenesets && ok
	}
	if hasGenesets {
		// Gene sets get entities after the genes', in gene set order.
		for _, s := range []string{
			"INSERT INTO genetic_entity (id, entity_type, stable_id) " +
				"SELECT toInt64({base seq_genetic_entity genetic_entity.id} + row_number() OVER (ORDER BY id)), 'GENESET', NULL FROM {f}.geneset",
			"INSERT INTO geneset (id, genetic_entity_id, external_id, name, description, ref_link) " +
				"SELECT g.id, toInt64({base seq_genetic_entity genetic_entity.id} - (SELECT count() FROM {f}.geneset) + row_number() OVER (ORDER BY g.id)), " +
				"g.external_id, g.name, g.description, g.ref_link FROM {f}.geneset g",
			"INSERT INTO geneset_gene (geneset_id, entrez_gene_id) SELECT geneset_id, entrez_gene_id FROM {f}.geneset_gene",
			"INSERT INTO geneset_hierarchy_node (node_id, node_name, parent_id) " +
				"SELECT node_id, node_name, if(parent_id = 0, NULL, parent_id) FROM {f}.geneset_hierarchy_node",
			"INSERT INTO geneset_hierarchy_leaf (node_id, geneset_id) SELECT node_id, geneset_id FROM {f}.geneset_hierarchy_leaf",
		} {
			if _, err := w.exec(s); err != nil {
				return fmt.Errorf("%.60s: %w", s, err)
			}
		}
		text, err := w.exec("SELECT any(geneset_version) FROM {f}.geneset_info FORMAT TabSeparatedRaw")
		if err != nil {
			return err
		}
		if v := strings.TrimSpace(text); v != "" {
			version = v
		}
	}
	_, err := w.j.Execute(fmt.Sprintf("INSERT INTO info (db_schema_version, geneset_version, gene_table_version) VALUES ('%s', '%s', '%s')",
		dbSchemaVersion, sqlString(version), geneTableVersion))
	return err
}

// studyTables are the tables with rows of a study, each with the column
// that names it and the work table of ids of the deleted studies that
// column holds.
var studyTables = [][3]string{
	{"cancer_study", "cancer_study_id", "_go_del_study"}, {"cancer_study_tags", "cancer_study_id", "_go_del_study"},
	{"clinical_attribute_meta", "cancer_study_id", "_go_del_study"}, {"copy_number_seg", "cancer_study_id", "_go_del_study"},
	{"copy_number_seg_file", "cancer_study_id", "_go_del_study"}, {"gistic", "cancer_study_id", "_go_del_study"},
	{"gistic_to_gene", "gistic_roi_id", "_go_del_gistic"}, {"mut_sig", "cancer_study_id", "_go_del_study"},
	{"resource_definition", "cancer_study_id", "_go_del_study"}, {"resource", "cancer_study_id", "_go_del_study"},
	{"sample_list", "cancer_study_id", "_go_del_study"}, {"sample_list_list", "list_id", "_go_del_list"},
	{"patient", "cancer_study_id", "_go_del_study"}, {"sample", "patient_id", "_go_del_patient"},
	{"clinical_patient", "internal_id", "_go_del_patient"}, {"clinical_sample", "internal_id", "_go_del_sample"},
	{"clinical_event", "patient_id", "_go_del_patient"}, {"clinical_event_data", "clinical_event_id", "_go_del_event"},
	{"genetic_profile", "cancer_study_id", "_go_del_study"}, {"genetic_profile_link", "referring_genetic_profile_id", "_go_del_profile"},
	{"genetic_profile_samples", "genetic_profile_id", "_go_del_profile"}, {"genetic_alteration", "genetic_profile_id", "_go_del_profile"},
	{"sample_profile", "genetic_profile_id", "_go_del_profile"}, {"mutation", "genetic_profile_id", "_go_del_profile"},
	{"mutation_count_by_keyword", "genetic_profile_id", "_go_del_profile"},
	{"allele_specific_copy_number", "genetic_profile_id", "_go_del_profile"},
	{"alteration_driver_annotation", "genetic_profile_id", "_go_del_profile"},
	{"sample_cna_event", "genetic_profile_id", "_go_del_profile"}, {"structural_variant", "genetic_profile_id", "_go_del_profile"},
	{"sample_derived", "cancer_study_identifier", "_go_del_name"}, {"clinical_data_derived", "cancer_study_identifier", "_go_del_name"},
	{"clinical_event_derived", "cancer_study_identifier", "_go_del_name"},
	{"clinical_event_data_derived", "cancer_study_identifier", "_go_del_name"},
	{"genetic_alteration_derived", "cancer_study_identifier", "_go_del_name"},
	{"genomic_event_derived", "cancer_study_identifier", "_go_del_name"}, {"mutation_derived", "studyId", "_go_del_name"},
	{"sample_to_gene_panel_derived", "cancer_study_identifier", "_go_del_name"},
	{"generic_assay_data_derived", "profile_stable_id", "_go_del_profile_name"},
	{"generic_assay_profile_entity_derived", "profile_stable_id", "_go_del_profile_name"},
}

// deleteStudies removes the studies' rows from every table, as
// cbioportal-core's RemoveCancerStudy does, and the mutation events no
// mutation refers to any more. Shared rows (genes, panels, generic assay
// entities, copy-number events) stay.
func (w *writer) deleteStudies(studies []string) error {
	names := make([]string, len(studies))
	for i, s := range studies {
		names[i] = "'" + sqlString(s) + "'"
	}
	in := strings.Join(names, ", ")
	sets := []string{
		"CREATE TABLE _go_del_name ENGINE = MergeTree ORDER BY id AS SELECT arrayJoin([" + in + "]) AS id",
		"CREATE TABLE _go_del_study ENGINE = MergeTree ORDER BY id AS SELECT cancer_study_id AS id FROM cancer_study " +
			"WHERE cancer_study_identifier IN (SELECT id FROM _go_del_name)",
		"CREATE TABLE _go_del_patient ENGINE = MergeTree ORDER BY id AS SELECT internal_id AS id FROM patient " +
			"WHERE cancer_study_id IN (SELECT id FROM _go_del_study)",
		"CREATE TABLE _go_del_sample ENGINE = MergeTree ORDER BY id AS SELECT internal_id AS id FROM sample " +
			"WHERE patient_id IN (SELECT id FROM _go_del_patient)",
		"CREATE TABLE _go_del_list ENGINE = MergeTree ORDER BY id AS SELECT list_id AS id FROM sample_list " +
			"WHERE cancer_study_id IN (SELECT id FROM _go_del_study)",
		"CREATE TABLE _go_del_event ENGINE = MergeTree ORDER BY id AS SELECT clinical_event_id AS id FROM clinical_event " +
			"WHERE patient_id IN (SELECT id FROM _go_del_patient)",
		"CREATE TABLE _go_del_gistic ENGINE = MergeTree ORDER BY id AS SELECT gistic_roi_id AS id FROM gistic " +
			"WHERE cancer_study_id IN (SELECT id FROM _go_del_study)",
		"CREATE TABLE _go_del_profile ENGINE = MergeTree ORDER BY id AS SELECT genetic_profile_id AS id FROM genetic_profile " +
			"WHERE cancer_study_id IN (SELECT id FROM _go_del_study)",
		"CREATE TABLE _go_del_profile_name ENGINE = MergeTree ORDER BY id AS SELECT stable_id AS id FROM genetic_profile " +
			"WHERE cancer_study_id IN (SELECT id FROM _go_del_study)",
	}
	for _, s := range sets {
		if _, err := w.j.Execute(s); err != nil {
			return err
		}
	}
	for _, t := range studyTables {
		if _, err := w.j.Execute(fmt.Sprintf("DELETE FROM `%s` WHERE `%s` IN (SELECT id FROM %s)", t[0], t[1], t[2])); err != nil {
			return fmt.Errorf("%s: %w", t[0], err)
		}
	}
	_, err := w.j.Execute("DELETE FROM mutation_event WHERE mutation_event_id NOT IN (SELECT mutation_event_id FROM mutation)")
	return err
}
