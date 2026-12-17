package javaschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
	"github.com/cbioportal/cbioportal-go/internal/javaorder"
)

// Config names the databases of one go import and the database to write.
type Config struct {
	URL    string
	DB     string // go's portal database (the normalized model and *_derived)
	RawDB  string // go's staging database
	RefDB  string // go's reference database
	JavaDB string // the database in Java's schema, created if missing
	// Batch is the most studies one pass writes (0: all at once). Each
	// pass is a complete write of its studies, in go's import order, so
	// a datahub-sized first write never holds all studies' rows at once.
	Batch int
	Logf  func(format string, a ...any)
}

// productionPrefix starts the names of production's databases; the Java
// database is never one of them.
const productionPrefix = "cbioportal_public_"

// check refuses a Java database that must not be written to: one of go's
// own databases, a production database, or a system database.
func (cfg Config) check() error {
	lower := strings.ToLower(cfg.JavaDB)
	switch {
	case cfg.JavaDB == cfg.DB || cfg.JavaDB == cfg.RawDB || cfg.JavaDB == cfg.RefDB:
		return fmt.Errorf("refusing --java-db %s: it is one of go's own databases (--db, --raw-db, --ref-db)", cfg.JavaDB)
	case strings.HasPrefix(lower, productionPrefix):
		return fmt.Errorf("refusing --java-db %s: it is a production database", cfg.JavaDB)
	case lower == "default" || strings.HasPrefix(lower, "system") || strings.HasPrefix(lower, "information_schema"):
		return fmt.Errorf("refusing --java-db %s: it is a system database", cfg.JavaDB)
	}
	return nil
}

// Write brings cfg.JavaDB up to date with go's import. A new database gets
// Java's tables and go's reference data. Then each study go imported since
// it was last written (or that go no longer has) is deleted, and the
// changed studies are written again: their rows in the tables
// cbioportal-core fills, numbered on from the ids already used, and their
// rows of the *_derived tables.
func Write(cfg Config) error {
	if err := cfg.check(); err != nil {
		return err
	}
	for {
		var more bool
		if err := writePass(cfg, &more); err != nil || !more {
			return err
		}
	}
}

// writePass writes at most cfg.Batch of the studies to write and sets more
// when studies are left for another pass.
func writePass(cfg Config, more *bool) error {
	logf := cfg.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if _, err := ch.New(cfg.URL, "default").ExecuteServerwide("CREATE DATABASE IF NOT EXISTS `" + cfg.JavaDB + "`"); err != nil {
		return err
	}
	// Every query is capped, since the ClickHouse server may serve others.
	// Matrix lines are wide, so inserts are cut into small blocks.
	j := ch.New(cfg.URL, cfg.JavaDB).WithSettings(map[string]string{
		"max_memory_usage":            "6000000000",
		"max_threads":                 "8",
		"max_block_size":              "8192",
		"max_insert_block_size":       "8192",
		"min_insert_block_size_rows":  "8192",
		"min_insert_block_size_bytes": "67108864",
	})
	w := &writer{cfg: cfg, j: j, studyCols: map[string]string{}}
	step := func(name string, fn func() error) error {
		start := time.Now()
		if err := fn(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		logf("%s (%s)", name, time.Since(start).Round(time.Millisecond))
		return nil
	}
	if err := step("drop work tables", w.dropWorkTables); err != nil {
		return err
	}
	fresh, err := w.exists(cfg.JavaDB, "cancer_study")
	if err != nil {
		return err
	}
	if !fresh {
		if err := step("schema", w.createSchema); err != nil {
			return err
		}
		if err := step("reference data", w.reference); err != nil {
			return err
		}
	}
	removed, added, left, err := w.plan()
	if err != nil {
		return err
	}
	*more = left > 0
	logf("studies to delete: %d, to write: %d, left for the next pass: %d", len(removed), len(added), left)
	if len(removed) > 0 {
		if err := step("delete studies", func() error { return w.deleteStudies(removed) }); err != nil {
			return err
		}
	}
	if err := w.runSteps(panelSteps, step, logf); err != nil {
		return err
	}
	if len(added) == 0 {
		return step("drop work tables", w.dropWorkTables)
	}
	for _, s := range []struct {
		name string
		fn   func() error
	}{{"id maps", w.idMaps}, {"cancer_study", w.cancerStudies}, {"_go_bucket", w.buckets}} {
		if err := step(s.name, s.fn); err != nil {
			return err
		}
	}
	if err := w.runSteps(studySteps, step, logf); err != nil {
		return err
	}
	for _, s := range []struct {
		name string
		fn   func() error
	}{{"namespace layouts", w.namespaceLayouts}, {"mutations", w.mutations}, {"copy number events", w.cnaEvents},
		{"structural variants", w.structuralVariants}, {"derived tables", w.derived}, {"id counters", w.saveSequences},
		{"import dates", w.importDates}} {
		if err := step(s.name, s.fn); err != nil {
			return err
		}
	}
	return step("drop work tables", w.dropWorkTables)
}

type writer struct {
	cfg Config
	j   *ch.Client
	// studyCols caches the study column of go's tables ("" when none).
	studyCols map[string]string
	// importTimes are go's import times of the studies being written.
	importTimes map[string]string
}

// idColumns are the internal id columns of go's tables that are numbered
// anew in the Java database, with the map (a _go_map_ table) that gives
// their new ids.
var idColumns = map[string]map[string]string{
	"cancer_study":     {"internal_id": "_go_map_study"},
	"patient":          {"internal_id": "_go_map_patient"},
	"sample":           {"internal_id": "_go_map_sample"},
	"clinical_patient": {"internal_id": "_go_map_patient"},
	"clinical_sample":  {"internal_id": "_go_map_sample"},
	"sample_list":      {"list_internal_id": "_go_map_list", "internal_id": "_go_map_sample"},
	"seg":              {"seg_id": "_go_map_seg"},
}

var (
	goTableRef = regexp.MustCompile("\\{([gr])\\}\\.`?([A-Za-z0-9_]+)`?")
	baseRef    = regexp.MustCompile(`\{base ([a-z_]+) ([a-z_]+)\.([a-z_]+)\}`)
	rawColRef  = regexp.MustCompile(`\{rcol ([a-z_]+)\.([a-z_]+) ([a-z]+)\}`)
)

// sql fills in a step's names. {f}.t is a table of go's reference
// database. {g}.t and {r}.t are tables of go's portal and staging
// databases, limited to the studies being written (_go_scope) and with
// their internal ids replaced by the Java database's (idColumns).
// {rall}.t is a staging table with all its rows, for data shared by all
// studies.
// {base seq table.column} is the last id used of a sequence: the larger of
// cbioportal_sequence_state's value and the column's largest value.
// {rcol table.column alias} is alias.column where the staging table has
// that column, which it has only when some study's file had it, and else
// an empty string.
func (w *writer) sql(s string) (string, error) {
	var err error
	s = rawColRef.ReplaceAllStringFunc(s, func(m string) string {
		p := rawColRef.FindStringSubmatch(m)
		cols, e := w.columns(w.cfg.RawDB, p[1])
		if e != nil {
			err = e
		}
		if slices.Contains(cols, p[2]) {
			return p[3] + "." + p[2]
		}
		return "''"
	})
	s = baseRef.ReplaceAllStringFunc(s, func(m string) string {
		p := baseRef.FindStringSubmatch(m)
		n, e := w.base(p[1], p[2], p[3])
		if e != nil {
			err = e
		}
		return strconv.FormatInt(n, 10)
	})
	s = goTableRef.ReplaceAllStringFunc(s, func(m string) string {
		p := goTableRef.FindStringSubmatch(m)
		db := w.cfg.DB
		if p[1] == "r" {
			db = w.cfg.RawDB
		}
		v, e := w.scoped(db, p[2], p[1] == "g")
		if e != nil {
			err = e
		}
		return v
	})
	s = strings.ReplaceAll(s, "{rall}", "`"+w.cfg.RawDB+"`")
	s = strings.ReplaceAll(s, "{f}", "`"+w.cfg.RefDB+"`")
	return s, err
}

var eachFile = regexp.MustCompile(`^EACH FILE (_go_[a-z_]+) `)

// run runs a step. "EACH FILE <table> <sql>" runs the SQL once for each row
// of a _go_ table of files, with {profile}, {study}, {file}, {stage},
// {columns} (the file's column count) and {counts} (how often each column
// is kept) filled in from the file's keep list.
func (w *writer) run(step string) error {
	m := eachFile.FindStringSubmatch(step)
	if m == nil {
		_, err := w.exec(step)
		return err
	}
	cols, err := w.columns(w.j.Database(), m[1])
	if err != nil {
		return err
	}
	stage := "''"
	if slices.Contains(cols, "stage_table") {
		stage = "stage_table"
	}
	var files [][]string
	if err := w.eachTSV(fmt.Sprintf("SELECT genetic_profile_id, study_id, source_file, %s, toString(keep) FROM %s", stage, m[1]), 5,
		func(f []string) error { files = append(files, f); return nil }); err != nil {
		return err
	}
	tmpl := step[len(m[0]):]
	for _, f := range files {
		counts, err := columnCounts(f[4])
		if err != nil {
			return fmt.Errorf("%s: %w", f[2], err)
		}
		parts := make([]string, len(counts))
		for i, c := range counts {
			parts[i] = strconv.Itoa(c)
		}
		countsSQL := "[" + strings.Join(parts, ",") + "]"
		q := strings.NewReplacer("{profile}", f[0], "{study}", "'"+sqlString(f[1])+"'", "{file}", "'"+sqlString(f[2])+"'",
			"{stage}", "'"+sqlString(f[3])+"'", "{columns}", strconv.Itoa(len(counts)), "{counts}", countsSQL).Replace(tmpl)
		if _, err := w.exec(q); err != nil {
			return fmt.Errorf("%s: %w", f[2], err)
		}
	}
	return nil
}

// pickColumns is a matrix line's stored values: the values of the file's
// kept columns, in file order, each as often as it is kept (a patient-level
// column stands for each of the patient's samples) and followed by a comma.
// It walks the line beside {counts} rather than indexing it with a lambda,
// which would copy the whole line once per kept column.
func pickColumns(values string) string {
	return "arrayStringConcat(arrayFlatten(arrayMap((v, c) -> arrayWithConstant(c, concat(trimBoth(v), ',')), " +
		"arrayResize(" + values + ", {columns}, ''), {counts})))"
}

// columnCounts reads a file's keep list, its kept 1-based column numbers in
// ascending order, as a count for each column up to the last kept one.
func columnCounts(keep string) ([]int, error) {
	var cols []int
	if err := json.Unmarshal([]byte(keep), &cols); err != nil {
		return nil, err
	}
	var counts []int
	for i, c := range cols {
		if c < 1 || (i > 0 && c < cols[i-1]) {
			return nil, fmt.Errorf("keep list not ascending at %d", c)
		}
		for len(counts) < c {
			counts = append(counts, 0)
		}
		counts[c-1]++
	}
	return counts, nil
}

// smallBlocks ends a per-file matrix query: the {counts} constant is
// copied for every line of a block, so blocks of a few hundred lines keep a
// file with thousands of samples small.
const smallBlocks = " SETTINGS max_block_size = 256"

// lookup maps x through a table's key and value columns (0 when the key
// is missing). Both arrays come from one sorted list of pairs, so they
// line up.
func lookup(x, key, value, table string) string {
	pairs := fmt.Sprintf("(SELECT arraySort(groupArray((%s, toInt64(%s)))) FROM %s)", key, value, table)
	return fmt.Sprintf("transform(%s, arrayMap(p -> p.1, %s), arrayMap(p -> p.2, %s), toInt64(0))", x, pairs, pairs)
}

// exec runs a step's SQL (see sql).
func (w *writer) exec(s string) (string, error) {
	q, err := w.sql(s)
	if err != nil {
		return "", err
	}
	return w.j.Execute(q)
}

// scoped is a go table limited to the studies being written, with its
// internal ids replaced.
func (w *writer) scoped(db, table string, portal bool) (string, error) {
	key := db + "." + table
	col, ok := w.studyCols[key]
	if !ok {
		text, err := w.j.Execute(fmt.Sprintf("SELECT name FROM system.columns WHERE database = '%s' AND table = '%s' "+
			"AND name IN ('study_id', 'cancer_study_identifier') ORDER BY name DESC LIMIT 1 FORMAT TabSeparatedRaw", sqlString(db), sqlString(table)))
		if err != nil {
			return "", err
		}
		col = strings.TrimSpace(text)
		w.studyCols[key] = col
	}
	full := "`" + db + "`.`" + table + "`"
	if col == "" {
		return full, nil
	}
	var repl []string
	if portal {
		for c, m := range idColumns[table] {
			repl = append(repl, lookup(c, "old", "new", m)+" AS "+c)
		}
	}
	sel := "*"
	if len(repl) > 0 {
		sort.Strings(repl)
		sel = "* REPLACE (" + strings.Join(repl, ", ") + ")"
	}
	return fmt.Sprintf("(SELECT %s FROM %s WHERE %s IN (SELECT study_id FROM _go_scope))", sel, full, col), nil
}

// sequences are cbioportal-core's id counters and the column each numbers.
var sequences = [][3]string{
	{"seq_cancer_study", "cancer_study", "cancer_study_id"}, {"seq_patient", "patient", "internal_id"},
	{"seq_sample", "sample", "internal_id"}, {"seq_sample_list", "sample_list", "list_id"},
	{"seq_clinical_event", "clinical_event", "clinical_event_id"}, {"seq_resource", "resource", "internal_id"},
	{"seq_genetic_profile", "genetic_profile", "genetic_profile_id"}, {"seq_genetic_entity", "genetic_entity", "id"},
	{"seq_geneset", "geneset", "id"}, {"seq_generic_entity_properties", "generic_entity_properties", "id"},
	{"seq_gene_panel", "gene_panel", "internal_id"}, {"seq_gistic", "gistic", "gistic_roi_id"},
	{"seq_cna_event", "cna_event", "cna_event_id"}, {"seq_copy_number_seg_file", "copy_number_seg_file", "seg_file_id"},
	{"seq_copy_number_seg", "copy_number_seg", "seg_id"}, {"seq_mutation_event", "mutation_event", "mutation_event_id"},
	{"seq_structural_variant", "structural_variant", "internal_id"},
}

// base is the last id a sequence has given out.
func (w *writer) base(seq, table, col string) (int64, error) {
	text, err := w.j.Execute(fmt.Sprintf("SELECT greatest(ifNull((SELECT max(last_value) FROM cbioportal_sequence_state FINAL "+
		"WHERE sequence_name = '%s'), 0), ifNull((SELECT toUInt64(max(`%s`)) FROM `%s`), 0)) FORMAT TabSeparatedRaw", seq, col, table))
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(text), 10, 64)
}

// saveSequences records each sequence's last id, as cbioportal-core does,
// so ids of deleted studies are not given out again.
func (w *writer) saveSequences() error {
	var rows []string
	for _, s := range sequences {
		n, err := w.base(s[0], s[1], s[2])
		if err != nil {
			return err
		}
		rows = append(rows, fmt.Sprintf("('%s', %d)", s[0], n))
	}
	_, err := w.j.Execute("INSERT INTO cbioportal_sequence_state (sequence_name, last_value) VALUES " + strings.Join(rows, ", "))
	return err
}

// createSchema creates Java's tables (schema.sql).
func (w *writer) createSchema() error {
	stmts, err := statements(strings.NewReader(schemaSQL))
	if err != nil {
		return err
	}
	for _, s := range stmts {
		if _, err := w.j.Execute(s); err != nil {
			return fmt.Errorf("%.60s: %w", s, err)
		}
	}
	return nil
}

// plan compares the studies of go's import with those of the Java
// database by import time: it returns the studies to delete (changed or
// gone from go) and writes _go_scope, the studies to write (changed or
// new), in go's import order.
func (w *writer) plan() (removed, added []string, left int, err error) {
	q := func(sql string) (map[string]string, error) {
		text, err := w.j.Execute(sql)
		if err != nil {
			return nil, err
		}
		out := map[string]string{}
		for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
			if f := strings.Split(line, "\t"); len(f) == 2 {
				out[f[0]] = f[1]
			}
		}
		return out, nil
	}
	goStudies, err := q(fmt.Sprintf("SELECT c.study_id, toString(r.import_time) FROM `%s`.cancer_study c "+
		"INNER JOIN `%s`.cancer_study r USING study_id FORMAT TabSeparatedRaw", w.cfg.DB, w.cfg.RawDB))
	if err != nil {
		return nil, nil, 0, err
	}
	if len(goStudies) == 0 {
		return nil, nil, 0, fmt.Errorf("go's import %s has no studies; refusing to delete the studies of %s", w.cfg.DB, w.cfg.JavaDB)
	}
	javaStudies, err := q("SELECT cancer_study_identifier, toString(import_date) FROM cancer_study FORMAT TabSeparatedRaw")
	if err != nil {
		return nil, nil, 0, err
	}
	for id, t := range javaStudies {
		if goStudies[id] != t {
			removed = append(removed, id)
		}
	}
	for id, t := range goStudies {
		if javaStudies[id] != t {
			added = append(added, id)
		}
	}
	sort.Strings(removed)
	sort.Strings(added)
	if w.cfg.Batch > 0 && len(added) > w.cfg.Batch {
		// A pass writes the first studies in go's import order.
		order, err := w.j.Execute(fmt.Sprintf("SELECT study_id FROM `%s`.cancer_study ORDER BY internal_id FORMAT TabSeparatedRaw", w.cfg.DB))
		if err != nil {
			return nil, nil, 0, err
		}
		rank := map[string]int{}
		for i, id := range strings.Fields(order) {
			rank[id] = i
		}
		sort.SliceStable(added, func(a, b int) bool { return rank[added[a]] < rank[added[b]] })
		left = len(added) - w.cfg.Batch
		added = added[:w.cfg.Batch]
		sort.Strings(added)
	}
	w.importTimes = map[string]string{}
	for _, id := range added {
		w.importTimes[id] = goStudies[id]
	}
	if _, err := w.j.Execute("CREATE TABLE _go_scope (study_id String) ENGINE = MergeTree ORDER BY study_id"); err != nil {
		return nil, nil, 0, err
	}
	if len(added) > 0 {
		vals := make([]string, len(added))
		for i, s := range added {
			vals[i] = "('" + sqlString(s) + "')"
		}
		if _, err := w.j.Execute("INSERT INTO _go_scope VALUES " + strings.Join(vals, ", ")); err != nil {
			return nil, nil, 0, err
		}
	}
	return removed, added, left, nil
}

// idMaps numbers the written studies, their patients, samples, case lists
// and segments on from the last ids used, in go's order, which is
// cbioportal-core's import order.
func (w *writer) idMaps() error {
	for _, m := range []struct{ name, seq, table, col string }{
		{"_go_map_study", "{base seq_cancer_study cancer_study.cancer_study_id}", "cancer_study", "internal_id"},
		{"_go_map_patient", "{base seq_patient patient.internal_id}", "patient", "internal_id"},
		{"_go_map_sample", "{base seq_sample sample.internal_id}", "sample", "internal_id"},
		{"_go_map_list", "{base seq_sample_list sample_list.list_id}", "sample_list", "list_internal_id"},
		{"_go_map_seg", "{base seq_copy_number_seg copy_number_seg.seg_id}", "seg", "seg_id"},
	} {
		src := "SELECT toUInt64(0) AS old WHERE 0"
		if ok, err := w.exists(w.cfg.DB, m.table); err != nil {
			return err
		} else if ok {
			src = fmt.Sprintf("SELECT DISTINCT toUInt64(%s) AS old FROM `%s`.`%s` WHERE study_id IN (SELECT study_id FROM _go_scope)",
				m.col, w.cfg.DB, m.table)
		}
		if _, err := w.exec("CREATE TABLE " + m.name + " ENGINE = MergeTree ORDER BY old AS " +
			"SELECT old, toInt64(" + m.seq + " + row_number() OVER (ORDER BY old)) AS new FROM (" + src + ")"); err != nil {
			return err
		}
	}
	return nil
}

// publicStudySQL is the public flag of a staged study (r is its raw
// cancer_study row): 0 when its meta_study.txt says study_access: private
// (CancerStudyReader.publicStudy), else 1. A raw table staged without the
// column holds only public studies.
func publicStudySQL(rawColumns []string) string {
	if slices.Contains(rawColumns, "study_access") {
		return "toUInt8(trimBoth(r.study_access) != 'private')"
	}
	return "1"
}

// cancerStudies writes cancer_study. Its groups are joined in the order of
// the Java HashSet cbioportal-core keeps them in, so it is written here
// rather than in SQL.
func (w *writer) cancerStudies() error {
	rawCols, err := w.columns(w.cfg.RawDB, "cancer_study")
	if err != nil {
		return err
	}
	public := publicStudySQL(rawCols)
	text, err := w.exec("SELECT c.internal_id, c.study_id, r.type_of_cancer, c.name, c.description, " +
		"c.pmid, c.citation, upper(r.groups), toString(r.import_time), rg.reference_genome_id, c.status, " + public + " " +
		"FROM {g}.cancer_study c INNER JOIN {r}.cancer_study r USING study_id " +
		"LEFT JOIN reference_genome rg ON rg.name = if(c.reference_genome = '', 'hg19', c.reference_genome) " +
		"ORDER BY c.internal_id FORMAT TabSeparatedRaw")
	if err != nil {
		return err
	}
	var body bytes.Buffer
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 12 {
			return fmt.Errorf("unexpected study row %q", line)
		}
		// A study without groups has empty groups on www.cbioportal.org.
		groups := ""
		if f[7] != "" {
			groups = strings.Join(javaorder.HashSetOrder(strings.Split(f[7], ";")), ";")
		}
		// The import date stays empty until the study is written in full
		// (importDates), so a run that stops partway writes it again.
		row := []string{f[0], f[1], f[2], tsv(f[3]), tsv(f[4]), f[11], nullIfEmpty(f[5]), nullIfEmpty(f[6]), groups, f[10], `\N`, f[9]}
		body.WriteString(strings.Join(row, "\t"))
		body.WriteByte('\n')
	}
	return w.j.InsertStream("INSERT INTO cancer_study (cancer_study_id, cancer_study_identifier, type_of_cancer_id, name, "+
		"description, public, pmid, citation, groups, status, import_date, reference_genome_id) FORMAT TabSeparated", &body)
}

// importDates sets the written studies' import dates to go's import times,
// which marks them as written: the next run's plan writes again any study
// whose date differs from go's.
func (w *writer) importDates() error {
	ids := make([]string, 0, len(w.importTimes))
	for id := range w.importTimes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	keys, times := make([]string, len(ids)), make([]string, len(ids))
	for i, id := range ids {
		keys[i] = "'" + sqlString(id) + "'"
		times[i] = "'" + sqlString(w.importTimes[id]) + "'"
	}
	_, err := w.j.Execute(fmt.Sprintf("ALTER TABLE cancer_study UPDATE import_date = toDateTime64(transform(cancer_study_identifier, [%s], [%s], ''), 6) "+
		"WHERE cancer_study_identifier IN (SELECT study_id FROM _go_scope)", strings.Join(keys, ", "), strings.Join(times, ", ")))
	return err
}

// buckets writes _go_bucket: the bucket of each name whose place in a
// small Java HashMap (16 buckets) decides an order cbioportal-core stores,
// namely generic assay property names, the sample ids of patients in
// patient-level profiles and timeline attribute names.
func (w *writer) buckets() error {
	text, err := w.exec(("SELECT DISTINCT k FROM (SELECT arrayJoin(mapKeys(properties)) AS k FROM {r}.generic_assay_entity_meta " +
		"UNION ALL SELECT sample_id FROM {g}.sample UNION ALL SELECT header FROM {r}.source_header WHERE table_name = 'timeline') " +
		"FORMAT TabSeparatedRaw"))
	if err != nil {
		return err
	}
	if _, err := w.j.Execute("CREATE TABLE _go_bucket (name String, bucket UInt8) ENGINE = MergeTree ORDER BY name"); err != nil {
		return err
	}
	var body bytes.Buffer
	for _, name := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if name != "" {
			fmt.Fprintf(&body, "%s\t%d\n", tsv(name), javaorder.HashBucket(name, 16))
		}
	}
	return w.j.InsertStream("INSERT INTO _go_bucket FORMAT TabSeparated", &body)
}

var tableRef = regexp.MustCompile("(\\{(?:[grf]|rall)\\})\\.`?([A-Za-z0-9_]+)|\\b(_go_[a-z_]+)\\b")

// missingTables names the first table a step reads that does not exist:
// staging tables exist only when some study has that kind of file, and the
// steps' own _go_ tables only when the step that builds them ran.
func (w *writer) missingTables(sql string) (string, error) {
	creates := ""
	if m := regexp.MustCompile(`^CREATE TABLE (_go_[a-z_]+)`).FindStringSubmatch(sql); m != nil {
		creates = m[1]
	}
	for _, m := range tableRef.FindAllStringSubmatch(sql, -1) {
		db, table := w.j.Database(), m[3]
		if m[1] != "" {
			db, table = map[string]string{"{g}": w.cfg.DB, "{r}": w.cfg.RawDB, "{rall}": w.cfg.RawDB, "{f}": w.cfg.RefDB}[m[1]], m[2]
		}
		if table == creates {
			continue
		}
		ok, err := w.exists(db, table)
		if err != nil {
			return "", err
		}
		if !ok {
			return db + "." + table, nil
		}
	}
	return "", nil
}

// dropWorkTables drops the _go_ tables the steps build on the way.
func (w *writer) dropWorkTables() error {
	text, err := w.j.Execute("SELECT name FROM system.tables WHERE database = currentDatabase() AND startsWith(name, '_go_') FORMAT TabSeparatedRaw")
	if err != nil {
		return err
	}
	for _, t := range strings.Fields(text) {
		if _, err := w.j.Execute("DROP TABLE `" + t + "`"); err != nil {
			return err
		}
	}
	return nil
}

func tsv(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`).Replace(s)
}

func nullIfEmpty(s string) string {
	if s == "" {
		return `\N`
	}
	return tsv(s)
}

type studyStep struct{ name, sql string }

// runSteps runs steps in order through step. A step that reads a table
// that does not exist is skipped and logged.
func (w *writer) runSteps(steps []studyStep, step func(string, func() error) error, logf func(string, ...any)) error {
	for _, s := range steps {
		missing, err := w.missingTables(s.sql)
		if err != nil {
			return err
		}
		if missing != "" {
			logf("%s: skipped, no %s", s.name, missing)
			continue
		}
		if err := step(s.name, func() error { return w.run(s.sql) }); err != nil {
			return err
		}
	}
	return nil
}

// javaFloat is the value Java stores for a number it parses with
// Float.parseFloat and writes to a Float64 column: the nearest 32-bit float,
// widened. ClickHouse's own toFloat32 of some exponent forms is a step off,
// so the text is parsed as a double first.
func javaFloat(col string) string {
	return "toFloat64(toFloat32(toFloat64(" + col + ")))"
}

// fourDecimals writes a fraction between 0 and 1 with exactly four
// decimals, as Java's BigDecimal.setScale(4).toPlainString does.
func fourDecimals(col string) string {
	n := "toInt64(round(toFloat64(" + col + ") * 10000))"
	return "concat(toString(intDiv(" + n + ", 10000)), '.', leftPad(toString(" + n + " % 10000), 4, '0'))"
}

// optionalText is an optional text cell as cbioportal-core's
// getOptionalField reads it: trimmed, and NULL when empty or one of
// MissingValues.
func optionalText(v string) string {
	t := "trimBoth(" + v + ")"
	return "if(" + t + " = '' OR upper(replaceAll(replaceRegexpAll(" + t + ", '[\\\\[|\\\\]]', ''), ' ', '_')) IN " +
		"('NOT_APPLICABLE', 'NOT_AVAILABLE', 'PENDING', 'DISCREPANCY', 'COMPLETED', 'NULL', 'MISSING', 'NA'), " +
		"CAST(NULL AS Nullable(String)), CAST(" + t + " AS Nullable(String)))"
}

// panelSteps add the gene panels the Java database does not have yet.
var panelSteps = []studyStep{
	// Gene panels are shared by all studies, so every pass reads all of
	// them, also the reference panels that belong to no study. A gene is named by its Entrez
	// id, or by its symbol or else an alias. As in go's own gene_panel, a
	// gene that does not resolve is left out and a gene named twice is
	// listed once; a panel with no gene left is not written. The raw table
	// keeps each source's copy of a panel: the reference copy (no study) is
	// taken first, else the first study's copy.
	{"_go_panel_gene", "CREATE TABLE _go_panel_gene ENGINE = MergeTree ORDER BY gene_panel_id AS " +
		"SELECT t.gene_panel_id AS gene_panel_id, t.study_id AS study_id, any(t.description) AS description, " +
		"groupArray(t.entrez) AS genes FROM (SELECT DISTINCT p.study_id, p.gene_panel_id, p.description, p.hugo_symbol, " +
		"multiIf(match(p.hugo_symbol, '^[+-]?[0-9]+$'), e.entrez_gene_id, g.entrez_gene_id != 0, g.entrez_gene_id, a.entrez_gene_id) AS entrez " +
		"FROM {rall}.gene_panel p LEFT JOIN (SELECT entrez_gene_id FROM gene) e ON e.entrez_gene_id = toInt64OrZero(p.hugo_symbol) " +
		"LEFT JOIN (SELECT upper(hugo_gene_symbol) AS sym, any(entrez_gene_id) AS entrez_gene_id FROM gene GROUP BY sym) g ON g.sym = upper(p.hugo_symbol) " +
		"LEFT JOIN (SELECT upper(gene_alias) AS sym, min(entrez_gene_id) AS entrez_gene_id FROM gene_alias GROUP BY sym) a ON a.sym = upper(p.hugo_symbol)) t " +
		"GROUP BY t.gene_panel_id, t.study_id"},
	{"_go_new_panel", "CREATE TABLE _go_new_panel ENGINE = MergeTree ORDER BY internal_id AS " +
		"SELECT toInt64({base seq_gene_panel gene_panel.internal_id} + row_number() OVER (ORDER BY gene_panel_id)) AS internal_id, " +
		"gene_panel_id, description, genes FROM (SELECT gene_panel_id, description, genes FROM (SELECT gene_panel_id, study_id, description, " +
		"arrayFilter(g -> g != 0, arrayDistinct(genes)) AS genes FROM _go_panel_gene) " +
		"WHERE notEmpty(genes) AND gene_panel_id NOT IN (SELECT stable_id FROM gene_panel) " +
		"ORDER BY gene_panel_id, study_id != '', study_id LIMIT 1 BY gene_panel_id)"},
	{"gene_panel", "INSERT INTO gene_panel (internal_id, stable_id, description) SELECT internal_id, gene_panel_id, description FROM _go_new_panel"},
	{"gene_panel_list", "INSERT INTO gene_panel_list (internal_id, gene_id) SELECT internal_id, gene FROM _go_new_panel ARRAY JOIN genes AS gene"},
}

// studySteps fill the tables cbioportal-core writes for each study, from
// go's import of the studies being written. Ids continue from the last
// used ({base ...}), in cbioportal-core's import order.
var studySteps = []studyStep{
	// A study's own cancer types are added unless the id is taken; ids and
	// parents are stored in lower case, the short name as written.
	{"type_of_cancer", "INSERT INTO type_of_cancer (type_of_cancer_id, name, dedicated_color, short_name, parent) " +
		"SELECT lower(trimBoth(t.type_of_cancer)) AS id, argMin(trimBoth(t.name), (t.file_num, t.row_num)), " +
		"argMin(trimBoth(t.dedicated_color), (t.file_num, t.row_num)), argMin(trimBoth(t.type_of_cancer), (t.file_num, t.row_num)), " +
		"argMin(lower(trimBoth(t.parent)), (t.file_num, t.row_num)) FROM {r}.type_of_cancer t " +
		"WHERE id NOT IN (SELECT lower(type_of_cancer_id) FROM type_of_cancer) GROUP BY id"},
	{"cancer_study_tags", "INSERT INTO cancer_study_tags (cancer_study_id, tags) " +
		"SELECT toInt64(c.internal_id), t.tags FROM {g}.cancer_study_tags t INNER JOIN {g}.cancer_study c USING study_id"},
	{"clinical_attribute_meta", "INSERT INTO clinical_attribute_meta (attr_id, display_name, description, datatype, " +
		"patient_attribute, priority, cancer_study_id) " +
		"SELECT m.clinical_attribute_id, m.display_name, m.description, m.datatype, m.patient_attribute, m.priority, " +
		"toInt64(c.internal_id) FROM {g}.clinical_attribute_meta m INNER JOIN {g}.cancer_study c USING study_id"},
	{"patient", "INSERT INTO patient (internal_id, stable_id, cancer_study_id) " +
		"SELECT toInt64(p.internal_id), p.patient_id, toInt64(c.internal_id) FROM {g}.patient p INNER JOIN {g}.cancer_study c USING study_id"},
	{"sample", "INSERT INTO sample (internal_id, stable_id, sample_type, patient_id) " +
		"SELECT toInt64(s.internal_id), s.sample_id, d.sample_type, toInt64(p.internal_id) FROM {g}.sample s " +
		"INNER JOIN {g}.patient p ON p.study_id = s.study_id AND p.patient_id = s.patient_id " +
		"INNER JOIN {g}.sample_derived d ON d.cancer_study_identifier = s.study_id AND d.sample_stable_id = s.sample_id"},
	{"clinical_patient", "INSERT INTO clinical_patient (internal_id, attr_id, attr_value) " +
		"SELECT toInt64(internal_id), attr_id, attr_value FROM {g}.clinical_patient"},
	// cbioportal-core writes the fraction of the genome altered it computes
	// with exactly four decimals.
	{"clinical_sample", "INSERT INTO clinical_sample (internal_id, attr_id, attr_value) " +
		"SELECT toInt64(c.internal_id), c.attr_id, if(k.attr_id != '', " + fourDecimals("c.attr_value") + ", c.attr_value) " +
		"FROM {g}.clinical_sample c LEFT JOIN (SELECT study_id, sample_id, attr_id FROM {g}.clinical_sample_computed " +
		"WHERE attr_id = 'FRACTION_GENOME_ALTERED') k ON k.study_id = c.study_id AND k.sample_id = c.sample_id AND k.attr_id = c.attr_id"},

	// Timeline events are numbered in import order; each column besides
	// the four fixed ones with a value is stored under its header as
	// written.
	{"_go_timeline", "CREATE TABLE _go_timeline ENGINE = MergeTree ORDER BY clinical_event_id AS " +
		"SELECT toInt64({base seq_clinical_event clinical_event.clinical_event_id} + row_number() OVER (ORDER BY c.internal_id, o.seq, t.file_num, t.row_num)) AS clinical_event_id, " +
		"toInt64(p.internal_id) AS patient_id, t.study_id AS study_id, t.source_file AS source_file, t.__values AS v " +
		"FROM {r}.timeline_rows t INNER JOIN {g}.patient p ON p.study_id = t.study_id AND p.patient_id = t.__values['patient_id'] " +
		"INNER JOIN {g}.cancer_study c ON c.study_id = t.study_id " +
		"LEFT JOIN (SELECT study_id, name, min(seq) AS seq FROM {r}.import_order WHERE kind = 'data' GROUP BY ALL) o " +
		"ON o.study_id = t.study_id AND o.name = t.source_file"},
	{"clinical_event", "INSERT INTO clinical_event (clinical_event_id, patient_id, start_date, stop_date, event_type) " +
		"SELECT clinical_event_id, patient_id, toInt64(v['start_date']), if(v['stop_date'] = '', NULL, toInt64(v['stop_date'])), " +
		"v['event_type'] FROM _go_timeline"},
	{"clinical_event_data", "INSERT INTO clinical_event_data (clinical_event_id, key, value) " +
		"SELECT t.clinical_event_id, h.header, kv.2 FROM _go_timeline t ARRAY JOIN CAST(t.v AS Array(Tuple(String, String))) AS kv " +
		"INNER JOIN {r}.source_header h ON h.study_id = t.study_id AND h.source_file = t.source_file AND h.column_name = kv.1 " +
		"INNER JOIN _go_bucket b ON b.name = h.header " +
		"WHERE kv.1 NOT IN ('patient_id', 'start_date', 'stop_date', 'event_type') AND kv.2 != '' " +
		// Java keeps an event's attributes in a HashMap and stores them in
		// its order; Java's API returns them in stored order.
		"ORDER BY t.clinical_event_id, b.bucket, h.position"},

	// Resources: definitions, then the sample file's rows and those of the
	// other files in import order.
	{"resource_definition", "INSERT INTO resource_definition (resource_id, display_name, description, resource_type, " +
		"open_by_default, priority, cancer_study_id, custom_metadata) SELECT upper(d.resource_id), d.display_name, d.description, d.resource_type, " +
		"toInt32(lower(d.open_by_default) = 'true'), if(d.priority = '', 1, toInt64(d.priority)), toInt64(c.internal_id), " +
		"nullIf({rcol resource_definition.custom_metadata d}, '') " +
		"FROM {r}.resource_definition d INNER JOIN {g}.cancer_study c USING study_id " +
		"ORDER BY c.internal_id, d.file_num, d.row_num LIMIT 1 BY c.internal_id, upper(d.resource_id)"},
	// A row's optional DISPLAY_NAME and METADATA columns are stored
	// trimmed, NULL when missing.
	{"resource", "INSERT INTO resource (internal_id, resource_id, cancer_study_id, resource_scope, patient_id, sample_id, url, " +
		"display_name, metadata) " +
		"SELECT toInt64({base seq_resource resource.internal_id} + row_number() OVER (ORDER BY c.internal_id, r.scope != 'SAMPLE', r.file_num, r.row_num)), r.resource_id, " +
		"toInt64(c.internal_id), r.scope, r.patient_id, r.sample_id, r.url, r.display_name, r.metadata FROM (" +
		"SELECT study_id, file_num, row_num, 'SAMPLE' AS scope, trimBoth(resource_id) AS resource_id, trimBoth(patient_id) AS patient_id, " +
		"CAST(trimBoth(sample_id) AS Nullable(String)) AS sample_id, trimBoth(url) AS url, " +
		optionalText("{rcol resource_sample.display_name s}") + " AS display_name, " + optionalText("{rcol resource_sample.metadata s}") + " AS metadata " +
		"FROM {r}.resource_sample s " +
		"UNION ALL SELECT study_id, file_num, row_num, 'PATIENT', trimBoth(resource_id), trimBoth(patient_id), NULL, trimBoth(url), " +
		optionalText("{rcol resource_patient.display_name s}") + ", " + optionalText("{rcol resource_patient.metadata s}") + " FROM {r}.resource_patient s " +
		"UNION ALL SELECT study_id, file_num, row_num, 'STUDY', trimBoth(resource_id), NULL, NULL, trimBoth(url), " +
		optionalText("{rcol resource_study.display_name s}") + ", " + optionalText("{rcol resource_study.metadata s}") + " FROM {r}.resource_study s) r " +
		"INNER JOIN {g}.cancer_study c USING study_id WHERE r.resource_id NOT IN ('', 'NA') AND r.url NOT IN ('', 'NA')"},

	// Segments, GISTIC regions and MutSig genes. Java reads q and p values
	// as 32-bit floats.
	{"copy_number_seg", "INSERT INTO copy_number_seg (seg_id, cancer_study_id, sample_id, chr, start, end, num_probes, segment_mean) " +
		"SELECT g.seg_id, toInt64(c.internal_id), toInt64(s.internal_id), g.chrom, toInt64(toFloat64(g.start)), " +
		"toInt64(toFloat64(g.end)), toInt64(toFloat64(g.num_probes)), toFloat64(g.segment_mean) FROM {g}.seg g " +
		"INNER JOIN {g}.cancer_study c USING study_id INNER JOIN {g}.sample s ON s.study_id = g.study_id AND s.sample_id = g.sample_id"},
	{"copy_number_seg_file", "INSERT INTO copy_number_seg_file (seg_file_id, cancer_study_id, reference_genome_id, description, filename) " +
		"SELECT toInt64({base seq_copy_number_seg_file copy_number_seg_file.seg_file_id} + row_number() OVER (ORDER BY c.internal_id, f.import_seq)), toInt64(c.internal_id), trimBoth(f.reference_genome_id), " +
		"trimBoth(f.description), f.source_file FROM {r}.seg_file f INNER JOIN {g}.cancer_study c USING study_id " +
		"WHERE (f.study_id, f.source_file) IN (SELECT study_id, source_file FROM {r}.cna_seg)"},
	// GISTIC regions are numbered in file order, the files in import order.
	{"_go_gistic", "CREATE TABLE _go_gistic ENGINE = MergeTree ORDER BY id AS " +
		"SELECT toInt64({base seq_gistic gistic.gistic_roi_id} + row_number() OVER (ORDER BY c.internal_id, ifNull(o.seq, 0), r.file_num, r.row_num)) AS id, " +
		"g.gistic_roi_id AS go_id, toInt64(c.internal_id) AS cancer_study_id, g.chromosome AS chromosome, g.cytoband AS cytoband, " +
		"g.wide_peak_start AS wide_peak_start, g.wide_peak_end AS wide_peak_end, " + javaFloat("g.q_value_text") + " AS q_value, g.amp AS amp " +
		"FROM {g}.gistic g INNER JOIN {g}.cancer_study c USING study_id " +
		"INNER JOIN (SELECT study_id, source_file, file_num, row_num, cytoband, toInt64OrZero(peak_start) AS s, toInt64OrZero(peak_end) AS e, " +
		"toUInt8(toInt32OrZero(amp) = 1) AS a FROM {r}.gistic) r ON r.study_id = g.study_id AND r.cytoband = g.cytoband " +
		"AND r.s = g.wide_peak_start AND r.e = g.wide_peak_end AND r.a = g.amp " +
		"LEFT JOIN (SELECT study_id, name, min(seq) AS seq FROM {r}.import_order WHERE kind = 'data' GROUP BY ALL) o " +
		"ON o.study_id = r.study_id AND o.name = r.source_file " +
		"ORDER BY r.file_num, r.row_num LIMIT 1 BY g.gistic_roi_id"},
	{"gistic", "INSERT INTO gistic (gistic_roi_id, cancer_study_id, chromosome, cytoband, wide_peak_start, wide_peak_end, q_value, amp) " +
		"SELECT id, cancer_study_id, chromosome, cytoband, wide_peak_start, wide_peak_end, q_value, amp FROM _go_gistic"},
	{"gistic_to_gene", "INSERT INTO gistic_to_gene (gistic_roi_id, entrez_gene_id) SELECT r.id, g.entrez_gene_id " +
		"FROM {g}.gistic_to_gene g INNER JOIN _go_gistic r ON r.go_id = g.gistic_roi_id"},
	{"mut_sig", "INSERT INTO mut_sig (cancer_study_id, entrez_gene_id, rank, NumBasesCovered, NumMutations, p_value, q_value) " +
		"SELECT toInt64(c.internal_id), m.entrez_gene_id, m.rank, m.num_bases_covered, m.num_mutations, " +
		"" + javaFloat("replaceAll(m.p_value_text, '<', '')") + ", " + javaFloat("replaceAll(m.q_value_text, '<', '')") + " " +
		"FROM {g}.mutsig m INNER JOIN {g}.cancer_study c USING study_id"},
	{"sample_list", "INSERT INTO sample_list (list_id, stable_id, category, cancer_study_id, name, description) " +
		"SELECT toInt64(l.list_internal_id), l.list_id, any(l.category), toInt64(any(c.internal_id)), any(l.name), any(l.description) " +
		"FROM {g}.sample_list l INNER JOIN {g}.cancer_study c USING study_id GROUP BY l.list_internal_id, l.list_id"},
	{"sample_list_list", "INSERT INTO sample_list_list (list_id, sample_id) " +
		"SELECT DISTINCT toInt64(list_internal_id), toInt64(internal_id) FROM {g}.sample_list WHERE sample_id != ''"},

	// Profiles are numbered in cbioportal-core's import order: a study's
	// other profiles in directory order of their meta files, then its
	// structural variants, long-format copy number, z-scores, gene set
	// scores and gene set p-values.
	{"_go_profile", "CREATE TABLE _go_profile ENGINE = MergeTree ORDER BY genetic_profile_id AS " +
		"SELECT toInt64({base seq_genetic_profile genetic_profile.genetic_profile_id} + row_number() OVER (ORDER BY c.internal_id, multiIf(p.alteration_type = 'STRUCTURAL_VARIANT', 1, " +
		"p.datatype = 'DISCRETE_LONG', 2, p.alteration_type = 'MRNA_EXPRESSION' AND p.datatype = 'Z-SCORE', 3, " +
		"p.alteration_type = 'GENESET_SCORE' AND p.datatype = 'GSVA-SCORE', 4, p.alteration_type = 'GENESET_SCORE', 5, 0), " +
		"toUInt32OrZero(p.import_seq), p.molecular_profile_id)) AS genetic_profile_id, " +
		"toInt64(c.internal_id) AS cancer_study_id, p.* FROM {r}.genetic_profile p INNER JOIN {g}.cancer_study c USING study_id"},
	{"genetic_profile", "INSERT INTO genetic_profile (genetic_profile_id, stable_id, cancer_study_id, genetic_alteration_type, " +
		"generic_assay_type, datatype, name, description, show_profile_in_analysis_tab, pivot_threshold, sort_order, patient_level) " +
		"SELECT genetic_profile_id, molecular_profile_id, cancer_study_id, alteration_type, " +
		"if(alteration_type = 'GENERIC_ASSAY', generic_assay_type, NULL), if(datatype = 'DISCRETE_LONG', 'DISCRETE', datatype), " +
		"if(name = '', alteration_type, name), replaceAll(if(description = '', alteration_type, description), '\t', ' '), " +
		"if(upper(show_in_analysis) = 'FALSE' OR (alteration_type = 'GENESET_SCORE' AND datatype = 'P-VALUE'), 0, 1), " +
		// Java parses the threshold as a 32-bit float.
		"if(alteration_type = 'GENERIC_ASSAY' AND pivot_threshold != '', " + javaFloat("pivot_threshold") + ", NULL), " +
		"if(alteration_type = 'GENERIC_ASSAY' AND sort_order != '', sort_order, NULL), toInt32(upper(patient_level) = 'TRUE') " +
		"FROM _go_profile"},
	{"genetic_profile_link", "INSERT INTO genetic_profile_link (referring_genetic_profile_id, referred_genetic_profile_id, reference_type) " +
		"SELECT p.genetic_profile_id, s.genetic_profile_id, multiIf(p.datatype IN ('P-VALUE', 'Z-SCORE'), 'STATISTIC', 'AGGREGATION') " +
		"FROM _go_profile p INNER JOIN _go_profile s ON s.study_id = p.study_id AND s.molecular_profile_id = " +
		"if(startsWith(p.source_stable_id, concat(p.study_id, '_')), p.source_stable_id, concat(p.study_id, '_', p.source_stable_id)) " +
		"WHERE p.source_stable_id != '' AND (p.alteration_type = 'GENESET_SCORE' OR (p.alteration_type = 'MRNA_EXPRESSION' AND p.datatype = 'Z-SCORE'))"},

	// The rows populate_derived_tables.sql adds for samples only in a
	// mutation case list are left to it.
	{"sample_profile", "INSERT INTO sample_profile (sample_id, genetic_profile_id, panel_id) " +
		"SELECT toInt64(s.internal_id), p.genetic_profile_id, if(sp.gene_panel_id IS NULL, NULL, gp.internal_id) " +
		"FROM {g}.sample_profile sp INNER JOIN {g}.sample s ON s.study_id = sp.study_id AND s.sample_id = sp.sample_id " +
		"INNER JOIN _go_profile p ON p.molecular_profile_id = sp.molecular_profile_id " +
		"LEFT JOIN gene_panel gp ON gp.stable_id = sp.gene_panel_id WHERE sp.case_list_only = 0"},

	// Gene matrices staged as lines: each file's samples that are stored,
	// in its column order, and each stored line's cells for those samples,
	// as text with a comma after each.
	{"_go_matrix_file", "CREATE TABLE _go_matrix_file ENGINE = MergeTree ORDER BY genetic_profile_id AS " +
		"SELECT p.genetic_profile_id AS genetic_profile_id, m.study_id AS study_id, m.source_file AS source_file, " +
		"m.stage_table AS stage_table, arrayMap(x -> x.1, arraySort(groupArray((m.pos, toInt64(s.internal_id))))) AS keep, " +
		"arrayMap(x -> x.2, arraySort(groupArray((m.pos, toInt64(s.internal_id))))) AS ids " +
		"FROM (SELECT study_id, source_file, stage_table, sid, pos FROM {r}.matrix_samples " +
		"ARRAY JOIN samples AS sid, arrayEnumerate(samples) AS pos) m " +
		"INNER JOIN {g}.sample s ON s.study_id = m.study_id AND s.sample_id = m.sid " +
		"INNER JOIN (SELECT DISTINCT cancer_study_identifier, source_file, stage_table, profile_type " +
		"FROM {g}.genetic_alteration_lines) l ON l.cancer_study_identifier = m.study_id AND l.source_file = m.source_file AND l.stage_table = m.stage_table " +
		"INNER JOIN _go_profile p ON p.study_id = m.study_id AND p.profile_stable_id = l.profile_type " +
		"GROUP BY p.genetic_profile_id, m.study_id, m.source_file, m.stage_table" +
		// Reading the lines in order keeps a buffer open per part, which a
		// datahub-sized table does not fit in the memory cap.
		" SETTINGS optimize_read_in_order = 0, optimize_distinct_in_order = 0, optimize_aggregation_in_order = 0"},
	{"genetic_profile_samples (matrices)", "INSERT INTO genetic_profile_samples (genetic_profile_id, ordered_sample_list) " +
		"SELECT genetic_profile_id, arrayStringConcat(arrayMap(i -> concat(toString(i), ','), ids)) FROM _go_matrix_file"},
	// Each stored line, with its place in the file, which orders the copy
	// number events cbioportal-core makes from it.
	{"_go_matrix_line", "CREATE TABLE _go_matrix_line (genetic_profile_id Int64, genetic_entity_id Int64, row_base UInt64, " +
		"values String) ENGINE = MergeTree ORDER BY (genetic_profile_id, row_base)"},
	// One query per file, so the server never holds more than one file's
	// lines.
	{"_go_matrix_line rows", "EACH FILE _go_matrix_file INSERT INTO _go_matrix_line " +
		"SELECT {profile}, " + lookup("l.hugo_gene_symbol", "hugo_gene_symbol", "genetic_entity_id", "gene") + " AS entity, l.row_base, " +
		"" + pickColumns("l.values") + " " +
		"FROM {g}.genetic_alteration_lines l " +
		"WHERE l.cancer_study_identifier = {study} AND l.source_file = {file} AND l.stage_table = {stage} AND entity != 0" + smallBlocks},
	{"genetic_alteration (matrices)", "INSERT INTO genetic_alteration (genetic_profile_id, genetic_entity_id, values) " +
		"SELECT genetic_profile_id, genetic_entity_id, values FROM _go_matrix_line"},

	// Generic assays. A file's columns are samples, or for a patient-level
	// profile patients, each standing for all of the patient's samples.
	{"_go_ga_file", "CREATE TABLE _go_ga_file ENGINE = MergeTree ORDER BY genetic_profile_id AS " +
		"SELECT p.genetic_profile_id AS genetic_profile_id, m.study_id AS study_id, m.source_file AS source_file, " +
		"arrayMap(x -> x.1, arraySort(groupArray((m.pos, b.bucket, s.internal_id)))) AS keep, " +
		"arrayMap(x -> toInt64(x.3), arraySort(groupArray((m.pos, b.bucket, s.internal_id)))) AS ids " +
		"FROM (SELECT study_id, source_file, sid, pos FROM {r}.matrix_samples " +
		"ARRAY JOIN samples AS sid, arrayEnumerate(samples) AS pos WHERE stage_table = 'generic_assay_matrix') m " +
		"INNER JOIN (SELECT DISTINCT study_id, source_file, profile_stable_id FROM {r}.generic_assay_matrix_lines) l " +
		"ON l.study_id = m.study_id AND l.source_file = m.source_file " +
		"INNER JOIN _go_profile p ON p.study_id = m.study_id AND p.profile_stable_id = l.profile_stable_id " +
		"INNER JOIN {g}.sample s ON s.study_id = m.study_id AND " +
		"if(upper(p.patient_level) = 'TRUE', s.patient_id, s.sample_id) = m.sid " +
		// A patient's samples are in the order of a Java HashMap of them.
		"INNER JOIN _go_bucket b ON b.name = s.sample_id " +
		"GROUP BY p.genetic_profile_id, m.study_id, m.source_file"},
	// Each profile's first line for an entity.
	{"_go_ga_line", "CREATE TABLE _go_ga_line (genetic_profile_id Int64, study_id String, entity_stable_id String, " +
		"row_base UInt64, values String) ENGINE = MergeTree ORDER BY (genetic_profile_id, row_base)"},
	{"_go_ga_line rows", "EACH FILE _go_ga_file INSERT INTO _go_ga_line " +
		"SELECT {profile}, l.study_id, l.entity_stable_id, l.row_base, " +
		"" + pickColumns("l.values") + " FROM {r}.generic_assay_matrix_lines l " +
		"WHERE l.study_id = {study} AND l.source_file = {file} AND (l.entity_stable_id, l.row_base) IN " +
		// An entity's first line, found without sorting the lines' values,
		// which for a methylation file do not fit in memory.
		"(SELECT entity_stable_id, min(row_base) FROM {r}.generic_assay_matrix_lines " +
		"WHERE study_id = {study} AND source_file = {file} GROUP BY entity_stable_id)" + smallBlocks},
	// Entities are shared by all studies; a new one is numbered where it is
	// first imported and keeps the properties of that study's file. An
	// entity that exists without properties, as one left by a write that
	// stopped between the two steps, gets them here too (is_new = 0).
	{"_go_ga_entity", "CREATE TABLE _go_ga_entity ENGINE = MergeTree ORDER BY id AS " +
		"SELECT toInt64({base seq_genetic_entity genetic_entity.id} + row_number() OVER (ORDER BY first)) AS id, entity_stable_id, study_id, 1 AS is_new " +
		"FROM (SELECT entity_stable_id, min((genetic_profile_id, row_base)) AS first, argMin(study_id, (genetic_profile_id, row_base)) AS study_id " +
		"FROM _go_ga_line WHERE entity_stable_id NOT IN (SELECT stable_id FROM genetic_entity WHERE entity_type = 'GENERIC_ASSAY' AND stable_id IS NOT NULL) " +
		"GROUP BY entity_stable_id) " +
		"UNION ALL SELECT ge.id, ge.stable_id, l.study_id, 0 FROM genetic_entity ge INNER JOIN " +
		"(SELECT entity_stable_id, argMin(study_id, (genetic_profile_id, row_base)) AS study_id FROM _go_ga_line GROUP BY entity_stable_id) l " +
		"ON l.entity_stable_id = ge.stable_id WHERE ge.entity_type = 'GENERIC_ASSAY' " +
		"AND ge.id NOT IN (SELECT genetic_entity_id FROM generic_entity_properties)"},
	{"genetic_entity (generic assay)", "INSERT INTO genetic_entity (id, entity_type, stable_id) " +
		"SELECT id, 'GENERIC_ASSAY', entity_stable_id FROM _go_ga_entity WHERE is_new = 1"},
	{"generic_entity_properties", "INSERT INTO generic_entity_properties (id, genetic_entity_id, name, value) " +
		"SELECT toInt64({base seq_generic_entity_properties generic_entity_properties.id} + row_number() OVER (ORDER BY e.id, b.bucket, n)), e.id, kv.1, kv.2 " +
		// Only the new entities' rows are read, one per entity, so the
		// properties of all of datahub's entities are never held at once.
		"FROM _go_ga_entity e INNER JOIN (SELECT study_id, entity_stable_id, properties FROM {r}.generic_assay_entity_meta " +
		"WHERE (study_id, entity_stable_id) IN (SELECT study_id, entity_stable_id FROM _go_ga_entity) " +
		"LIMIT 1 BY study_id, entity_stable_id) m " +
		"ON m.study_id = e.study_id AND m.entity_stable_id = e.entity_stable_id " +
		"ARRAY JOIN CAST(m.properties AS Array(Tuple(String, String))) AS kv, arrayEnumerate(mapKeys(m.properties)) AS n " +
		"INNER JOIN _go_bucket b ON b.name = kv.1"},
	{"genetic_profile_samples (generic assay)", "INSERT INTO genetic_profile_samples (genetic_profile_id, ordered_sample_list) " +
		"SELECT genetic_profile_id, arrayStringConcat(arrayMap(i -> concat(toString(i), ','), ids)) FROM _go_ga_file"},
	{"genetic_alteration (generic assay)", "INSERT INTO genetic_alteration (genetic_profile_id, genetic_entity_id, values) " +
		"SELECT l.genetic_profile_id, e.id, l.values FROM _go_ga_line l " +
		"INNER JOIN (SELECT id, stable_id FROM genetic_entity WHERE entity_type = 'GENERIC_ASSAY') e ON e.stable_id = l.entity_stable_id"},

	// Gene set scores and p-values: matrices whose lines are gene sets.
	{"_go_gs_file", "CREATE TABLE _go_gs_file ENGINE = MergeTree ORDER BY genetic_profile_id AS " +
		"SELECT p.genetic_profile_id AS genetic_profile_id, m.study_id AS study_id, m.source_file AS source_file, " +
		"arrayMap(x -> x.1, arraySort(groupArray((m.pos, s.internal_id)))) AS keep, " +
		"arrayMap(x -> toInt64(x.2), arraySort(groupArray((m.pos, s.internal_id)))) AS ids " +
		"FROM (SELECT study_id, source_file, sid, pos FROM {r}.matrix_samples " +
		"ARRAY JOIN samples AS sid, arrayEnumerate(samples) AS pos WHERE stage_table = 'geneset_score_matrix') m " +
		"INNER JOIN (SELECT DISTINCT study_id, source_file, profile_stable_id FROM {r}.geneset_score_matrix_lines) l " +
		"ON l.study_id = m.study_id AND l.source_file = m.source_file " +
		"INNER JOIN _go_profile p ON p.study_id = m.study_id AND p.profile_stable_id = l.profile_stable_id " +
		"INNER JOIN {g}.sample s ON s.study_id = m.study_id AND s.sample_id = m.sid " +
		"GROUP BY p.genetic_profile_id, m.study_id, m.source_file"},
	{"genetic_profile_samples (gene sets)", "INSERT INTO genetic_profile_samples (genetic_profile_id, ordered_sample_list) " +
		"SELECT genetic_profile_id, arrayStringConcat(arrayMap(i -> concat(toString(i), ','), ids)) FROM _go_gs_file"},
	{"genetic_alteration (gene sets)", "EACH FILE _go_gs_file INSERT INTO genetic_alteration (genetic_profile_id, genetic_entity_id, values) " +
		"SELECT {profile}, " + lookup("l.geneset_id", "external_id", "genetic_entity_id", "geneset") + " AS entity, " +
		"" + pickColumns("l.values") + " FROM {r}.geneset_score_matrix_lines l " +
		"WHERE l.study_id = {study} AND l.source_file = {file} AND entity != 0 ORDER BY l.row_base LIMIT 1 BY entity" + smallBlocks},

	// Long-format discrete copy number. A gene is its numeric Entrez id if
	// that is known, or else its symbol (up to a "|") or an alias naming
	// one gene; the first row for a gene and sample counts, and -1.5 is
	// stored as -2.
	{"_go_cna_long", "CREATE TABLE _go_cna_long ENGINE = MergeTree ORDER BY (genetic_profile_id, row_num) AS " +
		"SELECT p.genetic_profile_id AS genetic_profile_id, l.study_id AS study_id, l.row_num AS row_num, " +
		"if(ge.entrez_gene_id != 0, ge.entrez_gene_id, if(gs.e != 0, gs.e, ga.e)) AS entrez, " +
		"toInt64(s.internal_id) AS sample, toString(toInt32(if(trimBoth(l.value) = '-1.5', '-2', trimBoth(l.value)))) AS value, " +
		"l.* EXCEPT (study_id, row_num, value) FROM {r}.cna_discrete_long l " +
		"INNER JOIN _go_profile p ON p.study_id = l.study_id AND p.profile_stable_id = l.profile_stable_id " +
		"INNER JOIN {g}.sample s ON s.study_id = l.study_id AND s.sample_id = l.sample_id " +
		"LEFT JOIN (SELECT entrez_gene_id FROM gene) ge ON ge.entrez_gene_id = if(match(l.entrez_gene_id, '^[0-9]+$'), toInt64(l.entrez_gene_id), -1) " +
		"LEFT JOIN (SELECT upper(hugo_gene_symbol) AS sym, any(entrez_gene_id) AS e FROM gene GROUP BY sym) gs " +
		"ON gs.sym = upper(splitByChar('|', l.hugo_symbol)[1]) " +
		"LEFT JOIN (SELECT upper(gene_alias) AS sym, any(entrez_gene_id) AS e FROM gene_alias GROUP BY sym " +
		"HAVING uniqExact(entrez_gene_id) = 1) ga ON ga.sym = upper(splitByChar('|', l.hugo_symbol)[1]) " +
		"WHERE entrez != 0 AND NOT (l.hugo_symbol LIKE '%///%' OR l.hugo_symbol LIKE '%---%') " +
		"ORDER BY l.row_num LIMIT 1 BY p.genetic_profile_id, entrez, s.internal_id"},
	// Samples in the order Java's table of genes by sample yields them:
	// genes in order of first row, each gene's samples in row order.
	{"_go_cna_long_file", "CREATE TABLE _go_cna_long_file ENGINE = MergeTree ORDER BY genetic_profile_id AS " +
		"SELECT genetic_profile_id, arrayMap(x -> x.2, arraySort(groupArray((k, sample)))) AS ids FROM (" +
		"SELECT l.genetic_profile_id AS genetic_profile_id, l.sample AS sample, min((g.first, l.row_num)) AS k FROM _go_cna_long l " +
		"INNER JOIN (SELECT genetic_profile_id, entrez, min(row_num) AS first FROM _go_cna_long GROUP BY genetic_profile_id, entrez) g " +
		"ON g.genetic_profile_id = l.genetic_profile_id AND g.entrez = l.entrez GROUP BY l.genetic_profile_id, l.sample) " +
		"GROUP BY genetic_profile_id"},
	{"genetic_profile_samples (long copy number)", "INSERT INTO genetic_profile_samples (genetic_profile_id, ordered_sample_list) " +
		"SELECT genetic_profile_id, arrayStringConcat(arrayMap(i -> concat(toString(i), ','), ids)) FROM _go_cna_long_file"},
	{"genetic_alteration (long copy number)", "INSERT INTO genetic_alteration (genetic_profile_id, genetic_entity_id, values) " +
		"SELECT l.genetic_profile_id, g.genetic_entity_id, arrayStringConcat(arrayMap(i -> concat(" +
		"if(indexOf(groupArray(l.sample), i) = 0, '', groupArray(l.value)[indexOf(groupArray(l.sample), i)]), ','), any(f.ids))) " +
		"FROM _go_cna_long l INNER JOIN _go_cna_long_file f ON f.genetic_profile_id = l.genetic_profile_id " +
		"INNER JOIN gene g ON g.entrez_gene_id = l.entrez GROUP BY l.genetic_profile_id, g.genetic_entity_id"},
}
