package mirror

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

func TestDecide(t *testing.T) {
	cfg := Config{Prefix: "go"}
	idle := Source{Status: "complete", Snapshot: "green 2026-10-08 14:00:00"}
	tests := []struct {
		name      string
		active    string
		target    string
		src       Source
		builtFrom string
		build     bool
		db        string
	}{
		{"new import", "go_blue", "", idle, "blue 2026-10-07 14:00:00", true, "go_green"},
		{"new import, green served", "go_green", "", idle, "", true, "go_blue"},
		{"already built", "go_blue", "", idle, idle.Snapshot, false, "go_blue"},
		{"import running", "go_green", "", Source{Status: "running", Snapshot: "x"}, "", false, "go_green"},
		{"bootstrap", "", "", Source{Status: "running"}, "", true, "go_blue"},
		{"other database served", "something_else", "", idle, idle.Snapshot, true, "go_blue"},
		{"fixed target", "go_blue", "pr42", Source{Status: "running"}, "", true, "pr42"},
	}
	for _, tt := range tests {
		c := cfg
		c.ActiveDB, c.TargetDB = tt.active, tt.target
		p := Decide(c, tt.src, tt.builtFrom)
		if p.Build != tt.build || p.DB != tt.db || p.RawDB != tt.db+"_raw" || p.RefDB != tt.db+"_ref" {
			t.Errorf("%s: %+v, want build=%v into %s", tt.name, p, tt.build, tt.db)
		}
	}
}

// TestLiveSource pins that the mirror copies the color www serves: an
// import that finished but was not swapped in is not copied.
func TestLiveSource(t *testing.T) {
	notSwapped := liveSource("p_", "green", "complete", "2026-11-24 08:32:30", "blue", "2026-11-20 10:00:00")
	if notSwapped.DB != "p_blue" || notSwapped.Status != "complete" {
		t.Fatalf("import not swapped in: %+v, want p_blue", notSwapped)
	}
	cfg := Config{Prefix: "go", ActiveDB: "go_green"}
	tests := []struct {
		name      string
		src       Source
		builtFrom string
		build     bool
		db        string
	}{
		{"served copy is of the live color", notSwapped, "blue 2026-11-20 10:00:00 (live)", false, "go_green"},
		{"served copy is of an earlier build of the live color", notSwapped, "blue 2026-11-18 12:00:00", true, "go_blue"},
		{"served copy is of an earlier build of the live color, import running", liveSource("p_", "green", "running", "2026-11-24 08:32:30", "blue", "2026-11-20 10:00:00"), "blue 2026-11-01 08:00:00 (live)", true, "go_blue"},
		{"served copy is of the unswapped import", notSwapped, "green 2026-11-24 08:32:30", true, "go_blue"},
		{"import into the other color running", liveSource("p_", "green", "running", "2026-11-24 08:32:30", "blue", "2026-11-20 10:00:00"), "blue 2026-11-20 10:00:00 (live)", false, "go_green"},
		{"swapped in", liveSource("p_", "green", "complete", "2026-11-24 08:32:30", "green", "2026-11-20 10:00:00"), "blue 2026-11-18 12:00:00", true, "go_blue"},
		{"swapped in, already built", liveSource("p_", "green", "complete", "2026-11-24 08:32:30", "green", "2026-11-20 10:00:00"), "green 2026-11-24 08:32:30", false, "go_green"},
		{"no live color", liveSource("p_", "green", "complete", "2026-11-24 08:32:30", "", ""), "blue 2026-11-18 12:00:00", true, "go_blue"},
	}
	for _, tt := range tests {
		p := Decide(cfg, tt.src, tt.builtFrom)
		if p.Build != tt.build || p.DB != tt.db {
			t.Errorf("%s: %+v, want build=%v into %s", tt.name, p, tt.build, tt.db)
		}
	}
}

// TestPlanSnapshot pins the snapshot state.env reports: the source's for a
// build, the served databases' own when they stay served.
func TestPlanSnapshot(t *testing.T) {
	cfg := Config{Prefix: "go", ActiveDB: "go_green"}
	served := "green 2026-11-18 12:00:00"
	tests := []struct {
		name      string
		cfg       Config
		src       Source
		builtFrom string
		want      string
	}{
		{"new import", cfg, Source{Status: "complete", Snapshot: "blue 2026-11-24 08:32:30"}, served, "blue 2026-11-24 08:32:30"},
		{"already built", cfg, Source{Status: "complete", Snapshot: served}, served, served},
		{"import running", cfg, Source{Status: "running", Snapshot: "blue 2026-11-24 08:32:30"}, served, served},
		{"import running, nothing recorded", cfg, Source{Status: "running"}, "", ""},
		{"live color, import not swapped in", cfg, liveSource("p_", "blue", "complete", "2026-11-24 08:32:30", "green", "2026-11-20 10:00:00"), "green 2026-11-20 10:00:00 (live)", "green 2026-11-20 10:00:00 (live)"},
		{"swap the mirror has not followed", cfg, liveSource("p_", "blue", "complete", "2026-11-24 08:32:30", "blue", "2026-11-20 10:00:00"), served, "blue 2026-11-24 08:32:30"},
		{"bootstrap", Config{Prefix: "go"}, Source{Status: "complete", Snapshot: served}, "", served},
		{"fixed source", cfg, Source{Status: "complete", Snapshot: "some_db"}, served, "some_db"},
		{"fixed target", Config{Prefix: "go", TargetDB: "pr42"}, Source{Status: "complete", Snapshot: served}, "", served},
	}
	for _, tt := range tests {
		if p := Decide(tt.cfg, tt.src, tt.builtFrom); p.Snapshot != tt.want {
			t.Errorf("%s: snapshot %q, want %q", tt.name, p.Snapshot, tt.want)
		}
	}
	r := &Runner{Cfg: cfg}
	if k := r.keep(served); k.Snapshot != served || k.DB != "go_green" {
		t.Errorf("keep: %+v", k)
	}
}

// TestStateEnv pins state.env's format: sourced by sh, its snapshot
// pasted into a JSON string.
func TestStateEnv(t *testing.T) {
	p := Plan{DB: "go_blue", RawDB: "go_blue_raw", RefDB: "go_blue_ref", Snapshot: "green 2026-11-20 10:00:00 (live)"}
	want := "CBIOPORTAL_DB=go_blue\nCBIOPORTAL_RAW_DB=go_blue_raw\nCBIOPORTAL_REF_DB=go_blue_ref\n" +
		"SOURCE_SNAPSHOT='green 2026-11-20 10:00:00 (live)'\n"
	if got := stateEnv(p); got != want {
		t.Errorf("state.env:\n%s\nwant:\n%s", got, want)
	}
	p.Snapshot = "a'b\"c\\d\ne"
	if got := stateEnv(p); !strings.HasSuffix(got, "SOURCE_SNAPSHOT='a_b_c_d_e'\n") {
		t.Errorf("unsafe characters: %s", got)
	}
	p.Snapshot = ""
	if got := stateEnv(p); !strings.HasSuffix(got, "SOURCE_SNAPSHOT=''\n") {
		t.Errorf("unknown snapshot: %s", got)
	}
}

func TestCloned(t *testing.T) {
	for table, want := range map[string]bool{
		"mutation": true, "sample_derived": true, "cancer_study": true,
		"users": false, "authorities": false, "data_access_tokens": false,
		"mutation_backup": false, "OAuth_clients": false, "user_sessions": false, "login_audit": false,
		"password_reset": false, "credentials": false, "secret_stuff": false, "api_token_x": false,
	} {
		if got := Cloned(table); got != want {
			t.Errorf("%s: cloned=%v, want %v", table, got, want)
		}
	}
}

// TestLiveMirror clones a scratch "production" database into scratch
// blue/green databases: the source is recorded, an unchanged import is not
// rebuilt, a running import is waited for, and credential tables stay out.
func TestLiveMirror(t *testing.T) {
	base := os.Getenv("CLICKHOUSE_TEST_URL")
	if base == "" {
		t.Skip("CLICKHOUSE_TEST_URL not set")
	}
	p := fmt.Sprintf("rwtest_mirror_%d", os.Getpid())
	c := ch.New(base, "default")
	exec := func(q string) string {
		t.Helper()
		out, err := c.ExecuteServerwide(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return strings.TrimSpace(out)
	}
	dbs := []string{p + "_mgmt", p + "_prod_blue", p + "_prod_green"}
	for _, color := range []string{"blue", "green"} {
		for _, s := range []string{"", "_raw", "_ref"} {
			dbs = append(dbs, p+"_go_"+color+s)
		}
	}
	drop := func() {
		for _, d := range dbs {
			c.ExecuteServerwide("DROP DATABASE IF EXISTS `" + d + "` SYNC")
		}
	}
	drop()
	t.Cleanup(drop)
	for _, d := range dbs {
		exec("CREATE DATABASE `" + d + "`")
	}
	exec("CREATE TABLE `" + p + "_mgmt`.update_status (portal_database String, current_database_in_production String, update_process_status String, time_of_last_update_process_completion DateTime) ENGINE = MergeTree ORDER BY tuple()")
	exec("INSERT INTO `" + p + "_mgmt`.update_status VALUES ('public', 'green', 'complete', '2026-10-08 14:00:00')")
	for _, tbl := range append([]string{"users", "mutation_backup"}, sourceTables...) {
		exec("CREATE TABLE `" + p + "_prod_green`." + tbl + " (id UInt32, cancer_study_identifier String) ENGINE = MergeTree ORDER BY id")
		exec("INSERT INTO `" + p + "_prod_green`." + tbl + " VALUES (1, 's1'), (2, 's2')")
	}
	exec("CREATE VIEW `" + p + "_prod_green`.sample_view AS SELECT * FROM `" + p + "_prod_green`.sample")
	// Leftovers of an earlier build in the target color.
	exec("CREATE TABLE `" + p + "_go_green_ref`.old (x UInt8) ENGINE = Memory")
	exec("CREATE VIEW `" + p + "_go_green`.old_view AS SELECT 1")

	builds := 0
	workdir := t.TempDir()
	try := func(active string, allowShrink bool) (Plan, error) {
		r := &Runner{
			Cfg: Config{URL: base, Prefix: p + "_go", ActiveDB: active, Workdir: workdir,
				MgmtDB: p + "_mgmt", SrcPrefix: p + "_prod_", PortalDatabase: "public",
				Limits: Limits{MaxStudyDrop: 5, MaxRowDrop: 10}, AllowShrink: allowShrink},
			C: c,
			Build: func(db, rawDB, refDB string) error {
				builds++
				_, err := c.ExecuteServerwide(fmt.Sprintf("CREATE TABLE `%s`.sample_derived ENGINE = MergeTree ORDER BY tuple() AS SELECT * FROM `%s`.sample", db, refDB))
				return err
			},
			Logf: t.Logf,
		}
		return r.Run(context.Background())
	}
	run := func(active string) Plan {
		t.Helper()
		plan, err := try(active, false)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	state := func() string {
		b, _ := os.ReadFile(filepath.Join(workdir, "state.env"))
		return string(b)
	}

	plan := run(p + "_go_blue")
	if !plan.Build || plan.DB != p+"_go_green" || builds != 1 {
		t.Fatalf("first run: %+v, %d builds", plan, builds)
	}
	tables := exec("SELECT arrayStringConcat(groupArray(name), ',') FROM (SELECT name FROM system.tables WHERE database = '" + p + "_go_green_ref' ORDER BY name)")
	wantTables := append([]string{"_go_mirror_source"}, sourceTables...)
	slices.Sort(wantTables)
	if tables != strings.Join(wantTables, ",") {
		t.Errorf("cloned tables: %s", tables)
	}
	if n := exec("SELECT count() FROM system.tables WHERE database = '" + p + "_go_green'"); n != "1" {
		t.Errorf("%s objects in the portal database, want only the new sample_derived", n)
	}
	if s := exec("SELECT any(snapshot) FROM `" + p + "_go_green_ref`._go_mirror_source"); s != "green 2026-10-08 14:00:00" {
		t.Errorf("recorded snapshot %q", s)
	}
	if !strings.Contains(state(), "CBIOPORTAL_DB="+p+"_go_green\n") ||
		!strings.Contains(state(), "SOURCE_SNAPSHOT='green 2026-10-08 14:00:00'\n") {
		t.Errorf("state.env: %s", state())
	}

	// Green now serves the same import: nothing to do.
	plan = run(p + "_go_green")
	if plan.Build || builds != 1 || !strings.Contains(state(), "CBIOPORTAL_DB="+p+"_go_green\n") {
		t.Errorf("unchanged import: %+v, %d builds, state %s", plan, builds, state())
	}

	// A new import that is still running is waited for.
	exec("ALTER TABLE `" + p + "_mgmt`.update_status UPDATE update_process_status = 'running', time_of_last_update_process_completion = '2026-10-09 14:00:00' WHERE 1 SETTINGS mutations_sync = 2")
	if plan = run(p + "_go_green"); plan.Build || builds != 1 ||
		!strings.Contains(state(), "SOURCE_SNAPSHOT='green 2026-10-08 14:00:00'\n") {
		t.Errorf("running import: %+v, state %s", plan, state())
	}
	exec("ALTER TABLE `" + p + "_mgmt`.update_status UPDATE update_process_status = 'complete' WHERE 1 SETTINGS mutations_sync = 2")
	if plan = run(p + "_go_green"); !plan.Build || plan.DB != p+"_go_blue" || builds != 2 ||
		!strings.Contains(state(), "SOURCE_SNAPSHOT='green 2026-10-09 14:00:00'\n") {
		t.Errorf("completed import: %+v, state %s", plan, state())
	}
	if n := exec("SELECT count() FROM system.tables WHERE database = '" + p + "_go_blue_ref' AND name = '_go_mirror_lock'"); n != "0" {
		t.Errorf("the lock outlived the run")
	}

	// A run that starts before the pointer moves to blue finds blue built
	// from this import: it switches without building.
	if plan = run(p + "_go_green"); plan.Build || plan.DB != p+"_go_blue" || builds != 2 ||
		!strings.Contains(state(), "CBIOPORTAL_DB="+p+"_go_blue\n") ||
		!strings.Contains(state(), "SOURCE_SNAPSHOT='green 2026-10-09 14:00:00'\n") {
		t.Errorf("already built: %+v, %d builds, state %s", plan, builds, state())
	}

	// While another run holds the lock, a run keeps the served databases.
	exec("ALTER TABLE `" + p + "_mgmt`.update_status UPDATE time_of_last_update_process_completion = '2026-10-10 14:00:00' WHERE 1 SETTINGS mutations_sync = 2")
	exec("CREATE TABLE `" + p + "_go_green_ref`._go_mirror_lock (id String, started DateTime64(3) DEFAULT now64(3)) ENGINE = MergeTree ORDER BY tuple()")
	exec("INSERT INTO `" + p + "_go_green_ref`._go_mirror_lock (id) VALUES ('other')")
	if plan = run(p + "_go_blue"); plan.Build || plan.DB != p+"_go_blue" || builds != 2 ||
		!strings.Contains(state(), "SOURCE_SNAPSHOT='green 2026-10-09 14:00:00'\n") {
		t.Errorf("locked: %+v, %d builds, state %s", plan, builds, state())
	}
	// A lock older than a run's deadline belongs to a run that died.
	exec("ALTER TABLE `" + p + "_go_green_ref`._go_mirror_lock UPDATE started = now64(3) - INTERVAL 3 HOUR WHERE id = 'other' SETTINGS mutations_sync = 2")
	if plan = run(p + "_go_blue"); !plan.Build || plan.DB != p+"_go_green" || builds != 3 {
		t.Errorf("stale lock: %+v, %d builds", plan, builds)
	}

	// A new import that lost half of a table's rows is built, refused, and
	// green stays served.
	exec("ALTER TABLE `" + p + "_mgmt`.update_status UPDATE time_of_last_update_process_completion = '2026-10-11 14:00:00' WHERE 1 SETTINGS mutations_sync = 2")
	exec("ALTER TABLE `" + p + "_prod_green`.genetic_alteration_derived DELETE WHERE id = 2 SETTINGS mutations_sync = 2")
	if _, err := try(p+"_go_green", false); err == nil || !strings.Contains(err.Error(), "genetic_alteration_derived: 1 rows, down from 2") ||
		builds != 4 || !strings.Contains(state(), "CBIOPORTAL_DB="+p+"_go_green\n") ||
		!strings.Contains(state(), "SOURCE_SNAPSHOT='green 2026-10-10 14:00:00'\n") {
		t.Errorf("shrunk import: err %v, %d builds, state %s", err, builds, state())
	}
	if s := exec("SELECT count() FROM system.tables WHERE database = '" + p + "_go_blue_ref' AND name = '_go_mirror_source'"); s != "0" {
		t.Errorf("the refused build was recorded as built")
	}
	// The next run refuses that import again without building it.
	if _, err := try(p+"_go_green", false); err == nil || !strings.Contains(err.Error(), "refused earlier") || builds != 4 ||
		!strings.Contains(state(), "SOURCE_SNAPSHOT='green 2026-10-10 14:00:00'\n") {
		t.Errorf("refused import again: err %v, %d builds, state %s", err, builds, state())
	}
	// MIRROR_ALLOW_SHRINK serves it.
	if plan, err := try(p+"_go_green", true); err != nil || !plan.Build || plan.DB != p+"_go_blue" || builds != 5 ||
		!strings.Contains(state(), "CBIOPORTAL_DB="+p+"_go_blue\n") {
		t.Errorf("allowed shrink: %+v, %v, %d builds, state %s", plan, err, builds, state())
	}

	// An import with an empty table is not copied at all.
	exec("ALTER TABLE `" + p + "_mgmt`.update_status UPDATE time_of_last_update_process_completion = '2026-10-12 14:00:00' WHERE 1 SETTINGS mutations_sync = 2")
	exec("TRUNCATE TABLE `" + p + "_prod_green`.gene")
	if _, err := try(p+"_go_blue", false); err == nil || !strings.Contains(err.Error(), "gene (empty)") || builds != 5 {
		t.Errorf("empty source table: err %v, %d builds", err, builds)
	}
}

func TestShrinkage(t *testing.T) {
	lim := Limits{MaxStudyDrop: 5, MaxRowDrop: 10}
	studies := func(n int) []string {
		var s []string
		for i := range n {
			s = append(s, fmt.Sprintf("study_%03d", i))
		}
		return s
	}
	served := Counts{Studies: studies(100), Rows: map[string]uint64{"sample": 1000, "mutation_derived": 5000, "portal.mutation": 5000}}
	tests := []struct {
		name string
		next Counts
		want []string // substrings of the problems, in order; nil: none
	}{
		{"same", served, nil},
		{"growth", Counts{Studies: studies(120), Rows: map[string]uint64{"sample": 2000, "mutation_derived": 9000, "portal.mutation": 9000}}, nil},
		{"5 studies gone, at the limit", Counts{Studies: studies(100)[5:], Rows: served.Rows}, nil},
		{"6 studies gone", Counts{Studies: studies(100)[6:], Rows: served.Rows}, []string{"6 of 100 studies missing (6.0%, limit 5%): study_000, "}},
		{"studies replaced, same count", Counts{Studies: append(studies(100)[10:], studies(110)[100:]...), Rows: served.Rows}, []string{"10 of 100 studies missing"}},
		{"9% fewer samples", Counts{Studies: served.Studies, Rows: map[string]uint64{"sample": 910, "mutation_derived": 5000, "portal.mutation": 5000}}, nil},
		{"11% fewer samples", Counts{Studies: served.Studies, Rows: map[string]uint64{"sample": 890, "mutation_derived": 5000, "portal.mutation": 5000}},
			[]string{"sample: 890 rows, down from 1000 (-11.0%, limit 10%)"}},
		{"table missing in the new build", Counts{Studies: served.Studies, Rows: map[string]uint64{"sample": 1000, "mutation_derived": 5000}},
			[]string{"portal.mutation: 0 rows, down from 5000"}},
		{"empty build", Counts{}, []string{"100 of 100 studies missing", "mutation_derived: 0 rows", "portal.mutation: 0 rows", "sample: 0 rows"}},
	}
	for _, tt := range tests {
		got := Shrinkage(served, tt.next, lim)
		if len(got) != len(tt.want) {
			t.Errorf("%s: %q, want %d problems", tt.name, got, len(tt.want))
			continue
		}
		for i, w := range tt.want {
			if !strings.Contains(got[i], w) {
				t.Errorf("%s: problem %d is %q, want %q", tt.name, i, got[i], w)
			}
		}
	}
	// Nothing served yet (first run), or tables the served build lacks:
	// nothing to compare.
	if got := Shrinkage(Counts{}, Counts{}, lim); got != nil {
		t.Errorf("first run: %q", got)
	}
	if got := Shrinkage(Counts{Rows: map[string]uint64{"sample": 0}}, Counts{}, lim); got != nil {
		t.Errorf("empty served table: %q", got)
	}
	// A long list of missing studies is cut short.
	if got := Shrinkage(served, Counts{}, lim); !strings.HasSuffix(got[0], "study_019, …") {
		t.Errorf("long list: %q", got[0])
	}
}

func TestLimitsFromEnv(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil || cfg.Limits != (Limits{MaxStudyDrop: 5, MaxRowDrop: 10}) || cfg.AllowShrink {
		t.Fatalf("defaults: %+v, %v", cfg, err)
	}
	t.Setenv("MIRROR_MAX_STUDY_DROP", "2.5")
	t.Setenv("MIRROR_MAX_ROW_DROP", "20")
	t.Setenv("MIRROR_ALLOW_SHRINK", "1")
	if cfg, err = ConfigFromEnv(); err != nil || cfg.Limits != (Limits{MaxStudyDrop: 2.5, MaxRowDrop: 20}) || !cfg.AllowShrink {
		t.Fatalf("set: %+v, %v", cfg, err)
	}
	for _, bad := range []string{"ten", "-1", "101"} {
		t.Setenv("MIRROR_MAX_ROW_DROP", bad)
		if _, err := ConfigFromEnv(); err == nil {
			t.Errorf("MIRROR_MAX_ROW_DROP=%s accepted", bad)
		}
	}
}

// lockExec answers the lock's statements: holder is the id the SELECT of
// the earliest row returns, and deleted collects the ids taken out again.
type lockExec struct {
	holder  string
	deleted []string
}

func (e *lockExec) ExecuteServerwide(sql string) (string, error) {
	switch {
	case strings.HasPrefix(sql, "SELECT id FROM"):
		return e.holder + "\n", nil
	case strings.HasPrefix(sql, "ALTER TABLE"):
		e.deleted = append(e.deleted, sql)
	}
	return "", nil
}

func TestLockJobRetry(t *testing.T) {
	for _, tc := range []struct {
		name, job, holder string
		want              bool
	}{
		{"earlier pod of the same job", "cbioportal-go-mirror-29927527", "cbioportal-go-mirror-29927527/1-100", true},
		{"another job", "cbioportal-go-mirror-29927587", "cbioportal-go-mirror-29927527/1-100", false},
		{"job name that only shares a prefix", "cbioportal-go-mirror-2992752", "cbioportal-go-mirror-29927527/1-100", false},
		{"no job name", "", "/1-100", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &lockExec{holder: tc.holder}
			r := &Runner{Cfg: Config{JobName: tc.job}, C: e, Logf: func(string, ...any) {}}
			got, err := r.lock(retrying{c: e, tries: 1, logf: r.Logf}, "db_ref")
			if err != nil || got != tc.want {
				t.Fatalf("lock = %v, %v; want %v", got, err, tc.want)
			}
			if wantDeleted := !tc.want; (len(e.deleted) == 1) != wantDeleted {
				t.Errorf("deleted its own row: %v, want %v", e.deleted, wantDeleted)
			}
		})
	}
}
