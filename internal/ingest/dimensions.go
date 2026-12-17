package ingest

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
	"github.com/cbioportal/cbioportal-go/internal/javaorder"
	"github.com/cbioportal/cbioportal-go/internal/parser"
	"golang.org/x/sync/errgroup"
)

var studyMetaFields = []string{
	"type_of_cancer", "name", "short_name", "description", "groups",
	"pmid", "citation", "reference_genome", "add_global_case_list", "study_access",
}

func ingestStudyMeta(c *ch.Client, s *parser.Study, imported time.Time) error {
	if len(s.Meta) == 0 {
		return nil
	}
	table := "cancer_study"
	cols := append([]string{"study_id"}, studyMetaFields...)
	if err := func() error {
		defer lockSchema(c, table)()
		existing, err := c.TableColumns(table)
		if err != nil {
			return err
		}
		if len(existing) == 0 {
			defs := make([]string, len(cols))
			for i, col := range cols {
				defs[i] = fmt.Sprintf("`%s` String", col)
			}
			if err := c.EnsureTable(table, fmt.Sprintf(
				"CREATE TABLE IF NOT EXISTS `%s`.`%s` (%s) ENGINE = MergeTree ORDER BY study_id",
				c.Database(), table, strings.Join(defs, ", "))); err != nil {
				return err
			}
		}
		// A table staged by an older build lacks the columns added since.
		var missing []string
		for _, col := range studyMetaFields {
			if len(existing) > 0 && !existing[col] {
				missing = append(missing, fmt.Sprintf("`%s` String", col))
			}
		}
		if err := addColumns(c, table, missing); err != nil {
			return err
		}
		// import_time orders the studies as cbioportal-core numbers them: by
		// import, a re-imported study last.
		if !existing["import_time"] {
			if _, err := c.Execute(fmt.Sprintf(
				"ALTER TABLE `%s`.`%s` ADD COLUMN IF NOT EXISTS import_time DateTime64(6)", c.Database(), table)); err != nil {
				return err
			}
		}
		return nil
	}(); err != nil {
		return err
	}
	if err := c.DeleteWhere(table, fmt.Sprintf("study_id = '%s'", ch.SQLLit(s.StudyID))); err != nil {
		return err
	}

	values := []string{s.StudyID}
	for _, f := range studyMetaFields {
		v := s.Meta[f]
		if f == "groups" {
			v = javaorder.StudyGroups(v)
		}
		values = append(values, v)
	}
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = "'" + ch.SQLLit(v) + "'"
	}
	_, err := c.Execute(fmt.Sprintf("INSERT INTO `%s`.`%s` (%s, import_time) SELECT %s, fromUnixTimestamp64Micro(%d)",
		c.Database(), table, backtick(cols), strings.Join(quoted, ", "), imported.UnixMicro()))
	return err
}

func ingestProfiles(c *ch.Client, s *parser.Study) error {
	table := "genetic_profile"
	cols := []string{"molecular_profile_id", "study_id", "profile_stable_id",
		"alteration_type", "datatype", "name", "description", "show_in_analysis", "generic_assay_type", "namespaces",
		"gene_panel", "patient_level", "pivot_threshold", "sort_order", "variant_classification_filter",
		"source_stable_id", "import_seq"}
	if err := func() error {
		defer lockSchema(c, table)()
		existing, err := c.TableColumns(table)
		if err != nil {
			return err
		}
		if len(existing) == 0 {
			defs := make([]string, len(cols))
			for i, col := range cols {
				defs[i] = fmt.Sprintf("`%s` String", col)
			}
			if err := c.EnsureTable(table, fmt.Sprintf(
				"CREATE TABLE IF NOT EXISTS `%s`.`%s` (%s) ENGINE = MergeTree ORDER BY molecular_profile_id",
				c.Database(), table, strings.Join(defs, ", "))); err != nil {
				return err
			}
		} else {
			// Schema evolution: add columns absent from an older table.
			var defs []string
			for _, col := range cols {
				if !existing[col] {
					defs = append(defs, fmt.Sprintf("`%s` String", col))
				}
			}
			if err := addColumns(c, table, defs); err != nil {
				return err
			}
		}
		return nil
	}(); err != nil {
		return err
	}
	if err := c.DeleteWhere(table, fmt.Sprintf("study_id = '%s'", ch.SQLLit(s.StudyID))); err != nil {
		return err
	}

	// Several data files can load into one profile (a split MAF).
	seen := map[string]bool{}
	for i := range s.Files {
		f := &s.Files[i]
		if !f.IsMolecularProfile() || seen[f.StableID] {
			continue
		}
		seen[f.StableID] = true
		mpid := s.StudyID + "_" + f.StableID
		values := []string{mpid, s.StudyID, f.StableID, f.AlterationType, f.Datatype, f.ProfileName, f.ProfileDescription, f.ShowInAnalysis, f.GenericAssayType, f.Namespaces,
			f.GenePanel, f.PatientLevel, f.PivotThreshold, f.SortOrder, f.VariantClassificationFilter,
			f.SourceStableID, strconv.Itoa(f.ImportSeq)}
		quoted := make([]string, len(values))
		for j, v := range values {
			quoted[j] = "'" + ch.SQLLit(v) + "'"
		}
		if _, err := c.Execute(fmt.Sprintf("INSERT INTO `%s`.`%s` (%s) SELECT %s",
			c.Database(), table, backtick(cols), strings.Join(quoted, ", "))); err != nil {
			return err
		}
	}
	return nil
}

// ingestProfileSamples records, per molecular profile data file, the case ids
// the file declares independently of its data cells: every sample (or, for
// patient-level generic assay, patient) column of a matrix header, and the ids
// on a MAF's `#sequenced_samples:` header lines. The transform's sample_profile
// view unions these with the ids present in the record tables to reproduce
// cbioportal-core's sample_profile membership. kind is "header" or
// "sequenced_samples". file_num and row_num give each id's position: its
// file's among the study's data files and its own among the file's ids.
func ingestProfileSamples(c *ch.Client, s *parser.Study) error {
	table := "profile_sample"
	if err := c.EnsureTable(table, fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS `%s`.`%s` (study_id String, source_file String, profile_stable_id String, kind String, sample_id String, %s) ENGINE = MergeTree ORDER BY (study_id, profile_stable_id)",
		c.Database(), table, strings.Join(orderColumnDefs[:], ", "))); err != nil {
		return err
	}
	existing, err := c.TableColumns(table)
	if err != nil {
		return err
	}
	if err := addOrderColumns(c, table, existing); err != nil {
		return err
	}
	if err := c.DeleteWhere(table, fmt.Sprintf("study_id = '%s'", ch.SQLLit(s.StudyID))); err != nil {
		return err
	}

	var b strings.Builder
	for i := range s.Files {
		f := &s.Files[i]
		if !f.IsMolecularProfile() {
			continue
		}
		var kind string
		var ids []string
		switch {
		case f.Layout == parser.Matrix:
			h, err := parser.ReadHeader(f.DataPath)
			if err != nil {
				return err
			}
			kind, ids = "header", f.MatrixShape(h.Columns).SampleColumns
		case f.StageSlug == "mutation_extended" || f.StageSlug == "mutation_uncalled":
			seq, err := parser.ReadSequencedSamples(f.DataPath)
			if err != nil {
				return err
			}
			kind, ids = "sequenced_samples", seq
		default:
			continue
		}
		row := 0
		for _, id := range ids {
			if id == "" || strings.ContainsAny(id, "\t\n\r") {
				continue
			}
			if !f.IsPatientLevel() {
				id = parser.SampleID(id)
			}
			row++
			fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\t%d\t%d\n", s.StudyID, fileName(f.DataPath), f.StableID, kind, id, i+1, row)
		}
	}
	if b.Len() == 0 {
		return nil
	}
	return c.InsertStream(
		fmt.Sprintf("INSERT INTO `%s`.`%s` (study_id, source_file, profile_stable_id, kind, sample_id, %s, %s) FORMAT TabSeparatedRaw",
			c.Database(), table, fileNumColumn, rowNumColumn),
		strings.NewReader(b.String()))
}

// rawField makes a value safe as one field of a TabSeparatedRaw row: tabs and
// line ends, which would shift the columns, become spaces.
var rawField = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ")

func ensureGenePanelTable(c *ch.Client) error {
	err := c.EnsureTable("gene_panel", fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS `%s`.gene_panel (study_id String, gene_panel_id String, description String, hugo_symbol String) ENGINE = MergeTree ORDER BY (study_id, gene_panel_id)",
		c.Database()))
	return err
}

// ingestPanelFile parses one gene-panel definition (stable_id / description /
// whitespace-delimited gene_list) and inserts one row per gene under studyID.
func ingestPanelFile(c *ch.Client, studyID, path string) (int, error) {
	meta, err := parser.ReadMeta(path)
	if err != nil {
		return 0, err
	}
	panelID := rawField.Replace(meta.Get("stable_id"))
	if panelID == "" {
		return 0, nil
	}
	desc := rawField.Replace(meta.Get("description"))
	genes := strings.Fields(meta.Get("gene_list"))
	if len(genes) == 0 {
		return 0, nil
	}
	var b strings.Builder
	for _, g := range genes {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\n", studyID, panelID, desc, g)
	}
	if err := c.InsertStream(
		fmt.Sprintf("INSERT INTO `%s`.gene_panel FORMAT TabSeparatedRaw", c.Database()),
		strings.NewReader(b.String())); err != nil {
		return 0, err
	}
	return len(genes), nil
}

func ingestGenePanels(c *ch.Client, s *parser.Study) error {
	if err := ensureGenePanelTable(c); err != nil {
		return err
	}
	if err := c.DeleteWhere("gene_panel", fmt.Sprintf("study_id = '%s'", ch.SQLLit(s.StudyID))); err != nil {
		return err
	}
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "data_gene_panel_") && strings.HasSuffix(n, ".txt") && !strings.Contains(n, "_matrix") {
			if _, err := ingestPanelFile(c, s.StudyID, s.Dir+"/"+n); err != nil {
				return err
			}
		}
	}
	return nil
}

// LoadGenePanelsDir loads a directory of global gene-panel definitions under a
// blank study id. Returns (panels, genes).
func LoadGenePanelsDir(c *ch.Client, dir string) (int, int, error) {
	if err := c.CreateDatabase(); err != nil {
		return 0, 0, err
	}
	if err := ensureGenePanelTable(c); err != nil {
		return 0, 0, err
	}
	if err := c.DeleteWhere("gene_panel", "study_id = ''"); err != nil {
		return 0, 0, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0, err
	}
	panels, genes := 0, 0
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "data_gene_panel_") && strings.HasSuffix(n, ".txt") && !strings.Contains(n, "_matrix") {
			ng, err := ingestPanelFile(c, "", dir+"/"+n)
			if err != nil {
				return 0, 0, err
			}
			if ng > 0 {
				panels++
				genes += ng
			}
		}
	}
	return panels, genes, nil
}

// IngestCaseLists replaces a study's staged case lists only, leaving its
// data files' staging rows untouched.
func IngestCaseLists(c *ch.Client, s *parser.Study) error {
	if err := c.CreateDatabase(); err != nil {
		return err
	}
	return ingestCaseLists(c, s)
}

// ingestCaseLists loads the study's case_lists/*.txt (sample lists) into a
// sample_list staging table: one row per (list, sample). The lists are read
// first; the study's rows are then replaced while their import order is
// recorded, as each waits for a DELETE.
func ingestCaseLists(c *ch.Client, s *parser.Study) error {
	table := "sample_list"
	if err := c.EnsureTable(table, fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS `%s`.`%s` (study_id String, list_id String, category String, name String, description String, sample_id String) ENGINE = MergeTree ORDER BY (study_id, list_id)",
		c.Database(), table)); err != nil {
		return err
	}

	dir := s.Dir + "/case_lists"
	listSeq := map[string]int{}
	var rows strings.Builder
	if entries, err := os.ReadDir(dir); err == nil { // no case_lists dir is fine
		seq := parser.DirOrder(dir)
		clean := rawField
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".txt") {
				continue
			}
			meta, err := parser.ReadMeta(dir + "/" + e.Name())
			if err != nil {
				return err
			}
			listID := clean.Replace(meta.Get("stable_id"))
			if listID == "" {
				continue
			}
			listSeq[listID] = seq[e.Name()]
			for _, s2 := range strings.FieldsFunc(meta.Get("case_list_ids"), func(r rune) bool { return r == '\t' }) {
				s2 = clean.Replace(parser.SampleID(strings.TrimSpace(s2)))
				if s2 == "" {
					continue
				}
				fmt.Fprintf(&rows, "%s\t%s\t%s\t%s\t%s\t%s\n",
					s.StudyID, listID, clean.Replace(meta.Get("case_list_category")),
					clean.Replace(meta.Get("case_list_name")), clean.Replace(meta.Get("case_list_description")), s2)
			}
		}
	}

	var g errgroup.Group
	g.Go(func() error {
		if err := c.DeleteWhere(table, fmt.Sprintf("study_id = '%s'", ch.SQLLit(s.StudyID))); err != nil {
			return err
		}
		if rows.Len() == 0 {
			return nil
		}
		return c.InsertStream(fmt.Sprintf("INSERT INTO `%s`.`%s` FORMAT TabSeparatedRaw", c.Database(), table),
			strings.NewReader(rows.String()))
	})
	g.Go(func() error { return recordImportOrder(c, s.StudyID, "case_list", listSeq) })
	return g.Wait()
}

// recordImportOrder replaces a study's entries of one kind in import_order:
// the position at which cbioportal-core's importer takes each data file
// ("data", by file name) or case list ("case_list", by list id) among those
// of its kind, from which the transform numbers rows as the importer does.
func recordImportOrder(c *ch.Client, studyID, kind string, seq map[string]int) error {
	table := "import_order"
	if err := c.EnsureTable(table, fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS `%s`.`%s` (study_id String, kind String, name String, seq UInt32) ENGINE = MergeTree ORDER BY (study_id, kind, name)",
		c.Database(), table)); err != nil {
		return err
	}
	if err := c.DeleteWhere(table, fmt.Sprintf("study_id = '%s' AND kind = '%s'", ch.SQLLit(studyID), ch.SQLLit(kind))); err != nil {
		return err
	}
	if len(seq) == 0 {
		return nil
	}
	var b strings.Builder
	for name, i := range seq {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%d\n", studyID, kind, name, i)
	}
	return c.InsertStream(fmt.Sprintf("INSERT INTO `%s`.`%s` FORMAT TabSeparated", c.Database(), table),
		strings.NewReader(b.String()))
}

func ingestClinicalMeta(c *ch.Client, s *parser.Study) error {
	table := "clinical_attribute_meta"
	if err := c.EnsureTable(table, fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS `%s`.`%s` (study_id String, attr_id String, display_name String, description String, datatype String, priority String, patient_attribute UInt8) ENGINE = MergeTree ORDER BY (study_id, attr_id)",
		c.Database(), table)); err != nil {
		return err
	}
	if err := c.DeleteWhere(table, fmt.Sprintf("study_id = '%s'", ch.SQLLit(s.StudyID))); err != nil {
		return err
	}
	if err := c.EnsureTable(clinicalColumnTable, fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS `%s`.`%s` (study_id String, table_name String, col String, attr_id String) ENGINE = MergeTree ORDER BY (study_id, table_name, col)",
		c.Database(), clinicalColumnTable)); err != nil {
		return err
	}
	if err := c.DeleteWhere(clinicalColumnTable, fmt.Sprintf("study_id = '%s'", ch.SQLLit(s.StudyID))); err != nil {
		return err
	}

	clean := rawField
	for i := range s.Files {
		f := &s.Files[i]
		var patientDefault bool
		switch f.StageSlug {
		case "clinical_patient":
			patientDefault = true
		case "clinical_sample":
			patientDefault = false
		default:
			continue
		}
		attrs, err := parser.ParseAttributeMeta(f.DataPath, patientDefault)
		if err != nil {
			return err
		}
		if f.ClinicalLevel != "" {
			attrs = slices.DeleteFunc(attrs, func(a parser.ClinicalAttrMeta) bool {
				return a.PatientAttribute != (f.ClinicalLevel == "PATIENT")
			})
		}
		if len(attrs) == 0 {
			continue
		}
		var b, cols strings.Builder
		for _, a := range attrs {
			fmt.Fprintf(&cols, "%s\t%s\t%s\t%s\n", clean.Replace(s.StudyID), f.StageSlug, a.Column, clean.Replace(a.AttrID))
			pa := 0
			if a.PatientAttribute {
				pa = 1
			}
			fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\t%s\t%d\n",
				s.StudyID, a.AttrID, clean.Replace(a.DisplayName), clean.Replace(a.Description),
				a.Datatype, a.Priority, pa)
		}
		if err := c.InsertStream(
			fmt.Sprintf("INSERT INTO `%s`.`%s` FORMAT TabSeparatedRaw", c.Database(), table),
			strings.NewReader(b.String())); err != nil {
			return err
		}
		if err := c.InsertStream(
			fmt.Sprintf("INSERT INTO `%s`.`%s` FORMAT TabSeparatedRaw", c.Database(), clinicalColumnTable),
			strings.NewReader(cols.String())); err != nil {
			return err
		}
	}
	return nil
}

// clinicalColumnTable maps each clinical attribute to the staging column of
// its clinical file's table that holds its values; the transform reads it to
// restore the attribute id, which the sanitized column name loses.
const clinicalColumnTable = "clinical_attribute_column"

// ingestSegFiles records each segment file's meta fields (seg_file), which
// cbioportal-core keeps in copy_number_seg_file.
func ingestSegFiles(c *ch.Client, s *parser.Study) error {
	table := "seg_file"
	if err := c.EnsureTable(table, fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS `%s`.`%s` (study_id String, source_file String, description String, "+
			"reference_genome_id String, import_seq UInt32) ENGINE = MergeTree ORDER BY (study_id, source_file)",
		c.Database(), table)); err != nil {
		return err
	}
	if err := c.DeleteWhere(table, fmt.Sprintf("study_id = '%s'", ch.SQLLit(s.StudyID))); err != nil {
		return err
	}
	var rows []string
	for i := range s.Files {
		f := &s.Files[i]
		if f.StageSlug != "cna_seg" {
			continue
		}
		rows = append(rows, fmt.Sprintf("('%s', '%s', '%s', '%s', %d)", ch.SQLLit(s.StudyID), ch.SQLLit(fileName(f.DataPath)),
			ch.SQLLit(f.Description), ch.SQLLit(f.ReferenceGenomeID), f.ImportSeq))
	}
	if len(rows) == 0 {
		return nil
	}
	_, err := c.Execute(fmt.Sprintf("INSERT INTO `%s`.`%s` VALUES %s", c.Database(), table, strings.Join(rows, ", ")))
	return err
}
