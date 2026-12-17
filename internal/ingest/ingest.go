// Package ingest streams a study's data files into ClickHouse staging tables.
// Record files stream directly; wide gene×sample matrices are unpivoted to long
// form. Every row is tagged with provenance constants so otherwise-identical
// tables (e.g. DISCRETE vs LOG2 CNA in cna_matrix) stay distinguishable.
package ingest

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
	"github.com/cbioportal/cbioportal-go/internal/parser"
	"golang.org/x/sync/errgroup"
)

var provColumns = [5]string{"study_id", "source_file", "alteration_type", "datatype", "profile_stable_id"}

// Every staged data row records where it came from: file_num is its file's
// position among the study's data files in ingest order (1-based) and
// row_num its position among the rows the file yields (1-based, in file
// order). Together they order a study's rows as its files list them,
// independently of how ClickHouse stores them.
const (
	fileNumColumn = "file_num"
	rowNumColumn  = "row_num"
)

// orderColumnDefs declare the order columns. A file's rows keep their order
// within its part (the sort key, study and file, ties within a file), so
// row_num ascends by 1 and delta-encodes to almost nothing.
var orderColumnDefs = [2]string{"`" + fileNumColumn + "` UInt32", "`" + rowNumColumn + "` UInt64 CODEC(Delta, LZ4)"}

type FileStat struct {
	Table        string
	SourceFile   string
	RowsLoaded   uint64
	RowsExpected uint64
	Bytes        int64
	Secs         float64
	Skipped      string
}

func (s FileStat) MBPerS() float64 {
	if s.Secs > 0 {
		return (float64(s.Bytes) / 1048576.0) / s.Secs
	}
	return 0
}
func (s FileStat) RowsPerS() float64 {
	if s.Secs > 0 {
		return float64(s.RowsLoaded) / s.Secs
	}
	return 0
}

func fileName(path string) string {
	i := strings.LastIndexByte(path, '/')
	return path[i+1:]
}

func provenance(studyID string, f *parser.DataFile) [5]string {
	return [5]string{studyID, fileName(f.DataPath), f.AlterationType, f.Datatype, f.StableID}
}

func backtick(cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = "`" + c + "`"
	}
	return strings.Join(q, ", ")
}

// stagingSortKey is a staging table's sort key: the study and file, which
// deletes name, then the gene or entity column a matrix has, which the API's
// reads of one profile's genes or entities filter on.
func stagingSortKey(dataColumns []string) string {
	for _, col := range []string{"hugo_symbol", "entity_stable_id"} {
		if slices.Contains(dataColumns, col) {
			return "(study_id, source_file, `" + col + "`)"
		}
	}
	return "(study_id, source_file)"
}

// schemaLocks holds a mutex per database and table (lockSchema).
var schemaLocks sync.Map

// lockSchema locks a table's schema within this process and returns the
// unlock function. Whoever checks a table's columns and then extends it
// holds the lock, so studies and files loading at once see each other's
// columns and do not alter the table at the same time.
func lockSchema(c *ch.Client, table string) func() {
	mu, _ := schemaLocks.LoadOrStore(c.Database()+"."+table, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	return mu.(*sync.Mutex).Unlock
}

// ensureSchema creates the staging table (provenance, file_num, row_num and
// the data columns as String) or adds any missing columns to an existing one.
func ensureSchema(c *ch.Client, table string, dataColumns []string) error {
	// Files loading at once into one table check and extend its columns in
	// turn, so each sees the columns the other added.
	defer lockSchema(c, table)()
	existing, err := c.TableColumns(table)
	if err != nil {
		return err
	}
	all := append(append([]string{}, provColumns[:]...), dataColumns...)
	if len(existing) == 0 {
		defs := make([]string, 0, len(all)+len(orderColumnDefs))
		for _, col := range provColumns {
			defs = append(defs, fmt.Sprintf("`%s` String", col))
		}
		defs = append(defs, orderColumnDefs[:]...)
		for _, col := range dataColumns {
			defs = append(defs, fmt.Sprintf("`%s` String", col))
		}
		ddl := fmt.Sprintf("CREATE TABLE IF NOT EXISTS `%s`.`%s` (%s) ENGINE = MergeTree ORDER BY %s",
			c.Database(), table, strings.Join(defs, ", "), stagingSortKey(dataColumns))
		return c.EnsureTable(table, ddl)
	}
	var defs []string
	for i, col := range []string{fileNumColumn, rowNumColumn} {
		if !existing[col] {
			defs = append(defs, orderColumnDefs[i])
		}
	}
	for _, col := range all {
		if !existing[col] {
			defs = append(defs, fmt.Sprintf("`%s` String", col))
		}
	}
	return addColumns(c, table, defs)
}

// addOrderColumns adds file_num and row_num to a staging table created
// without them; its existing rows read 0 for both.
func addOrderColumns(c *ch.Client, table string, existing map[string]bool) error {
	var defs []string
	for i, col := range []string{fileNumColumn, rowNumColumn} {
		if !existing[col] {
			defs = append(defs, orderColumnDefs[i])
		}
	}
	return addColumns(c, table, defs)
}

// addColumns adds the given column definitions to a table in one ALTER: on a
// replicated service every ALTER waits for all replicas, so a file with many
// new columns costs one round trip instead of one per column.
func addColumns(c *ch.Client, table string, defs []string) error {
	if len(defs) == 0 {
		return nil
	}
	adds := make([]string, len(defs))
	for i, d := range defs {
		adds[i] = "ADD COLUMN IF NOT EXISTS " + d
	}
	_, err := c.Execute(fmt.Sprintf("ALTER TABLE `%s`.`%s` %s", c.Database(), table, strings.Join(adds, ", ")))
	return err
}

// sampleIDColumns names, per staging table of record files, the column whose
// ids cbioportal-core's importer reads through StableIdUtil.getSampleId.
var sampleIDColumns = map[string]string{
	"clinical_sample":   "sample_id",
	"mutation_extended": "tumor_sample_barcode", "mutation_uncalled": "tumor_sample_barcode",
	"cna_seg": "id", "cna_discrete_long": "sample_id", "gene_panel_matrix": "sample_id",
}

// insertSQL inserts a numbered body (row_num, then the data columns) with
// the provenance and file_num as constants, and the table's sample ids (see
// sampleIDColumns) as the importer stores them.
func insertSQL(c *ch.Client, table string, prov [5]string, fileNum int, dataColumns []string) string {
	colList := backtick(append(append(append([]string{}, provColumns[:]...), fileNumColumn, rowNumColumn), dataColumns...))
	consts := make([]string, len(prov), len(prov)+1)
	for i, v := range prov {
		consts[i] = "'" + ch.SQLLit(v) + "'"
	}
	consts = append(consts, fmt.Sprintf("toUInt32(%d)", fileNum))
	inputStruct := make([]string, 0, len(dataColumns)+1)
	inputStruct = append(inputStruct, "`"+rowNumColumn+"` UInt64")
	for _, col := range dataColumns {
		inputStruct = append(inputStruct, fmt.Sprintf("`%s` String", col))
	}
	star := "*"
	if col := sampleIDColumns[table]; col != "" && slices.Contains(dataColumns, col) {
		q := "`" + col + "`"
		star = fmt.Sprintf("* REPLACE (%s AS %s)", parser.SampleIDSQL(q), q)
	}
	return fmt.Sprintf(
		"INSERT INTO `%s`.`%s` (%s) SELECT %s, %s FROM input('%s') FORMAT TabSeparatedRaw",
		c.Database(), table, colList, strings.Join(consts, ", "), star, strings.Join(inputStruct, ", "))
}

// runInsert streams a numbered body (see insertSQL) into f's staging table.
func runInsert(c *ch.Client, f *parser.DataFile, studyID string, fileNum int, dataColumns []string, body io.Reader, emitted *uint64) (FileStat, error) {
	table := f.StageSlug
	source := fileName(f.DataPath)
	var size int64
	if fi, err := os.Stat(f.DataPath); err == nil {
		size = fi.Size()
	}
	rows, err := stagesRows(c, table)
	if err != nil {
		return FileStat{}, err
	}
	var sql string
	if rows {
		if err := ensureRowsSchema(c, table, dataColumns); err != nil {
			return FileStat{}, err
		}
		sql = rowsInsertSQL(c, table, provenance(studyID, f), fileNum, dataColumns)
	} else {
		if err := ensureSchema(c, table, dataColumns); err != nil {
			return FileStat{}, err
		}
		sql = insertSQL(c, table, provenance(studyID, f), fileNum, dataColumns)
	}
	start := time.Now()
	if err := c.InsertStream(sql, body); err != nil {
		return FileStat{}, fmt.Errorf("streaming %s: %w", f.DataPath, err)
	}
	secs := time.Since(start).Seconds()
	loaded, err := countCells(c, table, studyID, source)
	if err != nil {
		return FileStat{}, err
	}
	return FileStat{Table: table, SourceFile: source, RowsLoaded: loaded, RowsExpected: *emitted, Bytes: size, Secs: secs}, nil
}

func ingestRecord(c *ch.Client, studyID string, fileNum int, f *parser.DataFile) (FileStat, error) {
	h, err := parser.ReadHeader(f.DataPath)
	if err != nil {
		return FileStat{}, err
	}
	cols := parser.SanitizeColumns(h.Columns)
	var keep []int
	if f.ClinicalLevel != "" {
		if keep, err = parser.MixedLevelColumns(f.DataPath, f.ClinicalLevel == "PATIENT"); err != nil {
			return FileStat{}, err
		}
		levelCols := make([]string, len(keep))
		for n, i := range keep {
			levelCols[n] = cols[i]
		}
		cols = levelCols
	}
	if headerTables[f.StageSlug] {
		if err := recordHeader(c, studyID, f.StageSlug, fileName(f.DataPath), cols, h.Raw); err != nil {
			return FileStat{}, err
		}
	}
	var emitted uint64
	body, err := parser.OpenBody(f.DataPath, true, &emitted)
	if err != nil {
		return FileStat{}, err
	}
	if f.StageSlug == "cna_discrete_long" {
		if i := slices.Index(cols, "value"); i >= 0 {
			body.Edit = parser.DiscreteCNAColumn(i)
		}
	}
	if keep != nil {
		body.Edit = parser.SelectColumns(keep)
	}
	return runInsert(c, f, studyID, fileNum, cols, body, &emitted)
}

func ingestHeaderless(c *ch.Client, studyID string, fileNum int, f *parser.DataFile) (FileStat, error) {
	var cols []string
	switch f.StageSlug {
	case "type_of_cancer":
		cols = []string{"type_of_cancer", "name", "dedicated_color", "parent"}
	default:
		h, err := parser.ReadHeader(f.DataPath)
		if err != nil {
			return FileStat{}, err
		}
		cols = parser.SanitizeColumns(h.Columns)
	}
	var emitted uint64
	body, err := parser.OpenBody(f.DataPath, false, &emitted)
	if err != nil {
		return FileStat{}, err
	}
	return runInsert(c, f, studyID, fileNum, cols, body, &emitted)
}

func ingestMatrix(c *ch.Client, studyID string, fileNum int, f *parser.DataFile) (FileStat, error) {
	h, err := parser.ReadHeader(f.DataPath)
	if err != nil {
		return FileStat{}, err
	}
	shape := f.MatrixShape(h.Columns)
	if !f.IsPatientLevel() {
		for i, id := range shape.SampleColumns {
			shape.SampleColumns[i] = parser.SampleID(id)
		}
	}
	lines, err := stagesLines(c, f.StageSlug)
	if err != nil {
		return FileStat{}, err
	}
	if lines {
		return ingestMatrixLines(c, studyID, fileNum, f, shape)
	}
	cols := append(append([]string{}, shape.IDColumns...), "sample_id", "value")
	var emitted uint64
	body, err := parser.OpenMatrix(f.DataPath, shape, &emitted)
	if err != nil {
		return FileStat{}, err
	}
	body.DiscreteCNA = f.IsDiscreteCNAMatrix()
	return runInsert(c, f, studyID, fileNum, cols, body, &emitted)
}

// pruneRemovedFiles deletes the study's staged rows whose source file is no
// longer in the study directory (removed or renamed since its last ingest),
// in every staging table that records source files, so a re-ingested study
// holds only its current files' rows. It runs before anything is loaded.
func pruneRemovedFiles(c *ch.Client, s *parser.Study, current map[string]bool) error {
	type tableRow struct {
		Table string `json:"table"`
	}
	tables, err := ch.QueryP[tableRow](c,
		"SELECT c.table AS table FROM system.columns c JOIN system.tables t ON t.database = c.database AND t.name = c.table "+
			"WHERE c.database = {db:String} AND c.name IN ('study_id', 'source_file') AND t.engine LIKE '%MergeTree' "+
			"GROUP BY c.table HAVING count() = 2 ORDER BY c.table", ch.Params{"db": c.Database()})
	if err != nil {
		return err
	}
	type fileRow struct {
		File string `json:"file"`
	}
	for _, t := range tables {
		files, err := ch.QueryP[fileRow](c, fmt.Sprintf(
			"SELECT DISTINCT source_file AS file FROM `%s`.`%s` WHERE study_id = {study:String}", c.Database(), t.Table),
			ch.Params{"study": s.StudyID})
		if err != nil {
			return err
		}
		for _, f := range files {
			if f.File != "" && !current[f.File] {
				if err := c.DeleteWhere(t.Table, fmt.Sprintf("study_id = '%s' AND source_file = '%s'",
					ch.SQLLit(s.StudyID), ch.SQLLit(f.File))); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func deleteExisting(c *ch.Client, f *parser.DataFile, studyID string) error {
	return deleteFileRows(c, f.StageSlug, studyID, fileName(f.DataPath))
}

// studyFileNames returns the names of the files in a study directory.
func studyFileNames(dir string) (map[string]bool, error) {
	current := map[string]bool{}
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			current[d.Name()] = true
		}
		return err
	})
	return current, err
}

// fileStager stages a study's data files, skipping a file whose staged rows
// are still current (see stagedFilesTable).
type fileStager struct {
	c      *ch.Client
	study  string
	listed map[string]stagedFile
	// genericAssay is set when a generic assay file is staged or removed,
	// so the study's generic assay entities are rebuilt.
	genericAssay atomic.Bool
}

// fileWorkers is how many data files load at once, across all the studies
// this process is loading. A large matrix insert uses up to about 4.5 GiB of
// ClickHouse memory.
const fileWorkers = 3

// fileSlots holds a token per data file loading.
var fileSlots = make(chan struct{}, fileWorkers)

func (st *fileStager) stage(fileNum int, f *parser.DataFile, load func() (FileStat, error)) (FileStat, error) {
	source := fileName(f.DataPath)
	fp, err := fingerprint(st.study, fileNum, f)
	if err != nil {
		return FileStat{}, err
	}
	same, err := unchanged(st.c, st.study, st.listed, f.StageSlug, source, fp)
	if err != nil {
		return FileStat{}, err
	}
	if same {
		n := st.listed[stagedKey(f.StageSlug, source)].Rows
		return FileStat{Table: f.StageSlug, SourceFile: source, RowsLoaded: n, RowsExpected: n, Skipped: "unchanged"}, nil
	}
	if err := deleteExisting(st.c, f, st.study); err != nil {
		return FileStat{}, err
	}
	stat, err := load()
	if err != nil {
		return FileStat{}, err
	}
	if f.StageSlug == "generic_assay_matrix" {
		st.genericAssay.Store(true)
	}
	// A file whose rows did not all arrive stays unlisted, so it is staged
	// again next time.
	if stat.RowsLoaded == stat.RowsExpected {
		err = recordStagedFile(st.c, st.study, stagedFile{SourceFile: source, StageTable: f.StageSlug, Fingerprint: fp, Rows: stat.RowsLoaded})
	} else {
		err = forgetStagedFile(st.c, st.study, stagedFile{SourceFile: source, StageTable: f.StageSlug})
	}
	return stat, err
}

// IngestStudy ingests every data file in a study plus the study/profile/panel/
// clinical-attribute dimensions. Idempotent: a study's prior rows are deleted
// before loading. A data file whose staged rows are still current (same
// content, position and meta file) is not loaded again.
func IngestStudy(c *ch.Client, s *parser.Study) ([]FileStat, error) {
	return IngestStudyAt(c, s, time.Now())
}

// IngestStudyAt is IngestStudy with the study's import time given. The
// transform numbers studies in the order of their import times, so an
// importer staging several studies at once gives them times in the order
// it was given the studies.
func IngestStudyAt(c *ch.Client, s *parser.Study, imported time.Time) ([]FileStat, error) {
	if err := c.CreateDatabase(); err != nil {
		return nil, err
	}
	if err := ensureStagedFiles(c); err != nil {
		return nil, err
	}
	listed, err := readStagedFiles(c, s.StudyID)
	if err != nil {
		return nil, err
	}
	current, err := studyFileNames(s.Dir)
	if err != nil {
		return nil, err
	}
	st := &fileStager{c: c, study: s.StudyID, listed: listed}
	if len(listed) == 0 {
		// Staged before files were listed, or never staged: find removed
		// files by their rows, and stage every file.
		st.genericAssay.Store(true)
		if err := pruneRemovedFiles(c, s, current); err != nil {
			return nil, err
		}
	} else if removedGA, err := pruneListedFiles(c, s.StudyID, listed, current); err != nil {
		return nil, err
	} else if removedGA {
		st.genericAssay.Store(true)
	}
	// The study's metadata steps each replace its rows in tables of their
	// own, so they run at once: replacing rows waits for every replica to
	// apply the DELETE, about a second on ClickHouse Cloud.
	var meta errgroup.Group
	meta.Go(func() error { return ingestStudyMeta(c, s, imported) })
	meta.Go(func() error { return ingestProfiles(c, s) })
	meta.Go(func() error { return ingestSegFiles(c, s) })
	meta.Go(func() error { return ingestProfileSamples(c, s) })
	meta.Go(func() error { return ingestGenePanels(c, s) })
	meta.Go(func() error { return ingestClinicalMeta(c, s) })
	meta.Go(func() error { return ingestCaseLists(c, s) })
	meta.Go(func() error { return ingestStudyTags(c, s) })
	if s.ProductionRules {
		meta.Go(func() error { return recordProductionRules(c) })
	}
	meta.Go(func() error {
		seq := map[string]int{}
		for _, f := range s.Files {
			seq[fileName(f.DataPath)] = f.ImportSeq
		}
		return recordImportOrder(c, s.StudyID, "data", seq)
	})
	if err := meta.Wait(); err != nil {
		return nil, err
	}

	// Data files load fileWorkers at a time: each insert waits mostly on
	// ClickHouse, which parses one file's rows on a few cores.
	loaded := make([]*FileStat, len(s.Files))
	var g errgroup.Group
	for i := range s.Files {
		f := &s.Files[i]
		var fn func(*ch.Client, string, int, *parser.DataFile) (FileStat, error)
		switch f.Layout {
		case parser.Record:
			fn = ingestRecord
		case parser.Headerless:
			fn = ingestHeaderless
		case parser.Matrix:
			fn = ingestMatrix
		default:
			continue
		}
		g.Go(func() error {
			fileSlots <- struct{}{}
			defer func() { <-fileSlots }()
			stat, err := st.stage(i+1, f, func() (FileStat, error) { return fn(c, s.StudyID, i+1, f) })
			if err != nil {
				return err
			}
			loaded[i] = &stat
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	var stats []FileStat
	for _, st := range loaded {
		if st != nil {
			stats = append(stats, *st)
		}
	}
	mutsig, err := ingestMutSig(st, s)
	if err != nil {
		return nil, err
	}
	if st.genericAssay.Load() {
		if err := ingestGenericAssayEntities(c, s); err != nil {
			return nil, err
		}
	}
	return append(stats, mutsig...), nil
}
