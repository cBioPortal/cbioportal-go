package transform

import (
	"fmt"
	"maps"
	"regexp"
	"strings"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// sourceColumn is a staging column the transform SQL reads unconditionally.
type sourceColumn struct {
	name, typ string
}

func strCols(names ...string) []sourceColumn {
	out := make([]sourceColumn, len(names))
	for i, n := range names {
		out[i] = sourceColumn{n, "String"}
	}
	return out
}

// stagingSources lists, per raw staging table the transform reads, the columns
// its SQL references without first checking that they exist. A study set
// lacking a data type has no such table, and a file may lack an optional
// column; the transform then reads an empty or column-completed stand-in so
// every view and table the API queries is still built, with the same column
// names and types as when the data is present.
var stagingSources = map[string][]sourceColumn{
	"cancer_study": append(strCols("study_id", "type_of_cancer", "name", "short_name", "description", "groups",
		"pmid", "citation", "reference_genome", "add_global_case_list", "status", "study_access"),
		sourceColumn{"import_time", "DateTime64(6)"}),
	"clinical_attribute_meta": append(strCols("study_id", "attr_id", "display_name", "description", "datatype", "priority"),
		sourceColumn{"patient_attribute", "UInt8"}),
	"genetic_profile": strCols("molecular_profile_id", "study_id", "profile_stable_id", "alteration_type", "datatype",
		"name", "description", "show_in_analysis", "generic_assay_type"),
	"sample_list":            strCols("study_id", "list_id", "category", "name", "description", "sample_id"),
	"import_order":           append(strCols("study_id", "kind", "name"), sourceColumn{"seq", "UInt32"}),
	"clinical_sample":        strCols("study_id", "sample_id", "patient_id"),
	"clinical_patient":       strCols("study_id", "patient_id"),
	"gene_panel":             strCols("study_id", "gene_panel_id", "description", "hugo_symbol"),
	"mutation_extended":      mafColumns,
	"mutation_uncalled":      mafColumns,
	"structural_variant":     strCols("study_id", "profile_stable_id", "sample_id"),
	"cna_matrix":             strCols("study_id", "profile_stable_id", "datatype", "sample_id", "hugo_symbol", "entrez_gene_id", "value"),
	"cna_discrete_long":      strCols("study_id", "profile_stable_id", "sample_id", "hugo_symbol", "entrez_gene_id", "value"),
	"methylation_matrix":     strCols("study_id", "profile_stable_id", "sample_id", "hugo_symbol", "entrez_gene_id", "value"),
	"mrna_expression_matrix": strCols("study_id", "profile_stable_id", "sample_id", "hugo_symbol", "entrez_gene_id", "value"),
	"protein_level_matrix": strCols("study_id", "profile_stable_id", "sample_id", "hugo_symbol", "entrez_gene_id",
		"composite_element_ref", "value"),
	"generic_assay_matrix": strCols("study_id", "profile_stable_id", "sample_id", "entity_stable_id", "value"),
	"cna_seg":              strCols("study_id", "id", "chrom", "loc_start", "loc_end", "num_mark", "seg_mean"),
	"timeline": strCols("study_id", "patient_id", "sample_id", "event_type", "start_date", "stop_date",
		"surgery", "status", "event_type_detailed", "treatment_type", "subtype", "agent"),
}

// positionedSources are the staging tables whose rows the transform reads in
// file order (fileOrderSQL): their stand-ins carry the part name and offset,
// and file_num and row_num (0) where the table lacks them.
var positionedSources = map[string]bool{
	"cancer_study": true, "clinical_sample": true, "clinical_patient": true, "cna_seg": true,
}

// client is the ClickHouse client the transform runs its SQL through: every
// reference to a staging table listed in stagingSources that is absent from
// the raw database becomes an empty, correctly-typed subquery, and one to a
// table missing some of those columns becomes a subquery adding them as
// empty strings. Views built over a stand-in hold no rows until a later
// transform sees the real table. Metadata lookups (TableColumns, TableExists)
// still describe the raw database as it is.
type client struct {
	*ch.Client
	subst []sourceSubst
	stage *staging      // nil: portal objects are written in place
	part  *partialBuild // set in a build of only some studies
	// batches read one batch of studies each, in a full build of many;
	// batchIDs are those studies.
	batches  []*ch.Client
	batchIDs [][]string
	// lanes fill the batches of a table at once, each on its own
	// replica (replicas.go).
	lanes []*lane
	// resume records a full build's finished steps (resume.go).
	resume *resumeState
	// hashes identify the build's objects, to keep unchanged tables
	// (reuse.go).
	hashes *objectHashes
	// rawTables are the columns of each table of the raw database, read
	// once: a transform does not change the raw database. nil reads them
	// from ClickHouse each time.
	rawTables map[string]map[string]bool
}

// readRawTables reads the columns of every table of the raw database.
func readRawTables(c *ch.Client) (map[string]map[string]bool, error) {
	text, err := c.Execute(fmt.Sprintf(
		"SELECT table, name FROM system.columns WHERE database = '%s' FORMAT TabSeparated", ch.SQLLit(c.Database())))
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]bool{}
	for line := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		table, col, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if out[table] == nil {
			out[table] = map[string]bool{}
		}
		out[table][col] = true
	}
	return out, nil
}

// TableColumns returns the columns of a table of the raw database.
func (c *client) TableColumns(table string) (map[string]bool, error) {
	if c.rawTables == nil {
		return c.Client.TableColumns(table)
	}
	cols := maps.Clone(c.rawTables[table])
	if cols == nil {
		cols = map[string]bool{}
	}
	return cols, nil
}

// TableExists reports whether the raw database has the table.
func (c *client) TableExists(table string) (bool, error) {
	if c.rawTables == nil {
		return c.Client.TableExists(table)
	}
	_, ok := c.rawTables[table]
	return ok, nil
}

type sourceSubst struct {
	ref  *regexp.Regexp
	with string
}

// newClient inspects the raw staging tables and prepares the stand-ins.
func newClient(c *ch.Client, rawDB string) *client {
	out := &client{Client: c}
	if c.Database() == rawDB {
		out.rawTables, _ = readRawTables(c)
	}
	for table, cols := range stagingSources {
		have, _ := out.TableColumns(table)
		var with string
		if len(have) == 0 {
			sel := make([]string, len(cols))
			for i, col := range cols {
				sel[i] = fmt.Sprintf("CAST(defaultValueOfTypeName('%s') AS %s) AS `%s`", col.typ, col.typ, col.name)
			}
			if positionedSources[table] {
				sel = append(sel, "'' AS _part", "toUInt64(0) AS _part_offset", "toUInt32(0) AS file_num", "toUInt64(0) AS row_num")
			}
			with = "(SELECT " + strings.Join(sel, ", ") + " WHERE 0)"
		} else {
			var add []string
			for _, col := range cols {
				if !have[col.name] {
					add = append(add, fmt.Sprintf("CAST(defaultValueOfTypeName('%s') AS %s) AS `%s`", col.typ, col.typ, col.name))
				}
			}
			if positionedSources[table] {
				if !have["file_num"] {
					add = append(add, "toUInt32(0) AS file_num")
				}
				if !have["row_num"] {
					add = append(add, "toUInt64(0) AS row_num")
				}
			}
			// A MergeTree table has the storage position as virtual
			// columns, which SELECT * leaves out; a view without them
			// (a record table stored as rows) gets constants.
			if positionedSources[table] && !have["_part"] {
				engine, _ := c.TableEngine(table)
				if strings.HasSuffix(engine, "MergeTree") {
					if len(add) > 0 {
						add = append([]string{"_part", "_part_offset"}, add...)
					}
				} else {
					add = append(add, "'' AS _part", "toUInt64(0) AS _part_offset")
				}
			}
			if len(add) == 0 {
				continue
			}
			with = fmt.Sprintf("(SELECT *, %s FROM `%s`.`%s`)", strings.Join(add, ", "), rawDB, table)
		}
		out.subst = append(out.subst, sourceSubst{ref: tableRef(rawDB, table), with: with})
	}
	return out
}

// tableRef matches a reference to db.table in SQL text, with either name
// back-quoted or bare.
func tableRef(db, table string) *regexp.Regexp {
	d, t := regexp.QuoteMeta(db), regexp.QuoteMeta(table)
	return regexp.MustCompile("(?:`" + d + "`|\\b" + d + "\\b)\\.(?:`" + t + "`|" + t + "\\b)")
}

// Execute runs sql with staging-table stand-ins substituted and, while a
// transform stages its build, portal objects under their staged names.
func (c *client) Execute(sql string) (string, error) {
	if c.stage != nil {
		if sub := c.stage.createRef.FindStringSubmatch(sql); sub != nil {
			c.objectHash(c.stage.db, sub[1]+sub[2], "view", sql)
		}
		c.stage.record(sql)
		sql = c.stage.rewrite(sql)
	}
	return c.executeUnstaged(sql)
}

// executeUnstaged runs sql with staging-table stand-ins substituted.
func (c *client) executeUnstaged(sql string) (string, error) {
	for _, s := range c.subst {
		sql = s.ref.ReplaceAllLiteralString(sql, s.with)
	}
	return c.Client.Execute(sql)
}

// mafColumns are the MAF columns the transform reads from the mutation
// staging tables (MUTATION_EXTENDED and MUTATION_UNCALLED profiles).
var mafColumns = append(strCols("study_id", "profile_stable_id", "tumor_sample_barcode", "hugo_symbol", "entrez_gene_id",
	"chromosome", "start_position", "end_position", "reference_allele", "tumor_seq_allele1", "tumor_seq_allele2",
	"variant_classification", "variant_type", "mutation_status", "validation_status", "t_alt_count", "t_ref_count",
	"hgvsp_short", "cbp_driver", "cbp_driver_annotation", "cbp_driver_tiers", "cbp_driver_tiers_annotation"),
	sourceColumn{"file_num", "UInt32"}, sourceColumn{"row_num", "UInt64"})
