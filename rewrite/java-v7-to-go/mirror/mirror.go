// Package mirror rebuilds go's databases from a zero-copy clone of a Java
// cBioPortal production database, so go serves production's data while the
// migration from Java runs (go.cbioportal.org, and the `prod` data of PR
// previews).
//
// A run, by default:
//
//  1. reads the production color www serves (LIVE_COLOR, from the
//     cbioportal-db-status ConfigMap the color swap writes) and the last
//     import from <MGMT_DB>.update_status; it stops without changes while
//     an import into the live color is running, or when the served color
//     was built from that import already (so it can run hourly and follow
//     each production switch). An import that finished but was not swapped
//     in is not copied. Without LIVE_COLOR, the color comes from
//     update_status;
//  2. picks the go color that is not being served (ACTIVE_DB is the served
//     database; anything else bootstraps into blue);
//  3. empties that color's databases and CLONEs every production table but
//     the auth and credential tables into <PREFIX>_<color>_ref;
//  4. builds the portal database <PREFIX>_<color> from the clone with the
//     from-prod transform;
//  5. compares the new build with the served one (see Shrinkage) and
//     refuses it, leaving the served databases in place, when it lost more
//     studies or rows than Config.Limits allow;
//  6. records the production snapshot it was built from in
//     <PREFIX>_<color>_ref._go_mirror_source and writes <WORKDIR>/state.env
//     (CBIOPORTAL_DB, CBIOPORTAL_RAW_DB, CBIOPORTAL_REF_DB, SOURCE_SNAPSHOT)
//     for the step that switches the API over. When nothing is rebuilt,
//     state.env names the served databases and the snapshot they were built
//     from, so that step changes nothing.
//
// Before step 3 it checks that production's database exists and that the
// tables the build reads hold rows. A refused build is recorded in
// <PREFIX>_<color>_ref._go_mirror_refused, so later runs refuse the same
// production snapshot again without rebuilding it.
//
// SRC_DB clones that database instead of the live production color (no
// update_status is read); TARGET_DB builds into TARGET_DB, its _raw and its
// _ref unconditionally, instead of the inactive color.
package mirror

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cbioportal/cbioportal-go/internal/cli"
	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
	"github.com/cbioportal/cbioportal-go/internal/transform"
)

// Config is a mirror run's settings.
type Config struct {
	URL            string
	Prefix         string // the blue/green databases: <Prefix>_blue, <Prefix>_green
	ActiveDB       string // the database served now
	SrcDB          string // fixed source, instead of the live production color
	TargetDB       string // fixed target, instead of the inactive color
	Workdir        string // state.env goes here
	MgmtDB         string // holds update_status
	SrcPrefix      string // production's color databases: <SrcPrefix>blue, <SrcPrefix>green
	PortalDatabase string // the update_status row
	LiveColor      string // the production color www serves; "" reads it from update_status
	JobName        string // the Kubernetes Job this run is a pod of; its retries keep its lock
	Limits         Limits
	AllowShrink    bool // serve a build that shrank beyond Limits
}

// productionPrefix starts the names of production's databases; a run never
// writes into one.
const productionPrefix = "cbioportal_public_"

// checkTarget refuses a fixed TARGET_DB that a run would empty and rebuild
// but must not: a database that is served, production's, the source, or a
// system database. The target's _raw and _ref databases are checked too.
func (c Config) checkTarget() error {
	if c.TargetDB == "" {
		return nil
	}
	protected := map[string]string{}
	for _, d := range []string{c.ActiveDB, c.SrcDB, c.MgmtDB} {
		if d != "" {
			protected[d] = "a database in use"
		}
	}
	if c.ActiveDB != "" {
		protected[c.ActiveDB+"_raw"], protected[c.ActiveDB+"_ref"] = "the served raw database", "the served reference database"
	}
	for _, db := range []string{c.TargetDB, c.TargetDB + "_raw", c.TargetDB + "_ref"} {
		lower := strings.ToLower(db)
		switch {
		case protected[db] != "":
			return fmt.Errorf("refusing TARGET_DB %s: %s is %s", c.TargetDB, db, protected[db])
		case strings.HasPrefix(lower, productionPrefix) || (c.SrcPrefix != "" && strings.HasPrefix(lower, strings.ToLower(c.SrcPrefix))):
			return fmt.Errorf("refusing TARGET_DB %s: %s is a production database", c.TargetDB, db)
		case lower == "default" || strings.HasPrefix(lower, "system") || strings.HasPrefix(lower, "information_schema"):
			return fmt.Errorf("refusing TARGET_DB %s: %s is a system database", c.TargetDB, db)
		}
	}
	return nil
}

// Limits is how much smaller than the served build a new build may be.
type Limits struct {
	MaxStudyDrop float64 // percent of the served studies that may be missing
	MaxRowDrop   float64 // percent fewer rows a compared table may have
}

// ConfigFromEnv reads the Config from the environment the CronJob sets.
func ConfigFromEnv() (Config, error) {
	cfg := Config{
		URL:            os.Getenv("CLICKHOUSE_URL"),
		Prefix:         cli.EnvOr("PREFIX", "dev_cbioportal_public_go"),
		ActiveDB:       os.Getenv("ACTIVE_DB"),
		SrcDB:          os.Getenv("SRC_DB"),
		TargetDB:       os.Getenv("TARGET_DB"),
		Workdir:        cli.EnvOr("WORKDIR", "/work"),
		MgmtDB:         cli.EnvOr("MGMT_DB", "publicdb_update_management_database"),
		SrcPrefix:      cli.EnvOr("SRC_PREFIX", "cbioportal_public_"),
		PortalDatabase: cli.EnvOr("PORTAL_DATABASE", "public"),
		LiveColor:      os.Getenv("LIVE_COLOR"),
		JobName:        os.Getenv("JOB_NAME"),
		AllowShrink:    os.Getenv("MIRROR_ALLOW_SHRINK") == "1",
	}
	var err error
	if cfg.Limits.MaxStudyDrop, err = envPercent("MIRROR_MAX_STUDY_DROP", 5); err != nil {
		return cfg, err
	}
	cfg.Limits.MaxRowDrop, err = envPercent("MIRROR_MAX_ROW_DROP", 10)
	return cfg, err
}

func envPercent(name string, def float64) (float64, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 || f > 100 {
		return 0, fmt.Errorf("%s is %q, want a percentage from 0 to 100", name, v)
	}
	return f, nil
}

// sourceTables are production tables the build reads that must hold rows
// before a run clones them.
var sourceTables = []string{
	"cancer_study", "patient", "sample", "genetic_profile", "gene",
	"clinical_sample", "clinical_patient", "mutation_derived", "sample_derived",
	"clinical_data_derived", "genomic_event_derived", "genetic_alteration_derived",
}

// comparedTables are the tables whose row counts a new build is compared
// on: production's tables in the clone (_ref), and two the build makes in
// the portal database, which are labelled "portal.<table>".
var comparedTables = []struct {
	table  string
	portal bool
}{
	{"patient", false}, {"sample", false}, {"sample_derived", false},
	{"clinical_data_derived", false}, {"mutation_derived", false},
	{"genomic_event_derived", false}, {"genetic_alteration_derived", false},
	{"sample", true}, {"mutation", true},
}

// Counts is what a build is compared on.
type Counts struct {
	Studies []string          // study identifiers
	Rows    map[string]uint64 // rows per compared table
}

// Shrinkage lists how next is smaller than served beyond lim: studies of
// served that next lacks, and compared tables with fewer rows. Growth is
// fine, and a table served has no rows in (or does not have) is not
// compared. Empty means next may be served.
func Shrinkage(served, next Counts, lim Limits) []string {
	var out []string
	if len(served.Studies) > 0 {
		var missing []string
		for _, s := range served.Studies {
			if !slices.Contains(next.Studies, s) {
				missing = append(missing, s)
			}
		}
		if pct := 100 * float64(len(missing)) / float64(len(served.Studies)); pct > lim.MaxStudyDrop {
			shown := missing
			if len(shown) > 20 {
				shown = append(slices.Clip(shown[:20]), "…")
			}
			out = append(out, fmt.Sprintf("%d of %d studies missing (%.1f%%, limit %g%%): %s",
				len(missing), len(served.Studies), pct, lim.MaxStudyDrop, strings.Join(shown, ", ")))
		}
	}
	names := make([]string, 0, len(served.Rows))
	for name := range served.Rows {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		was, now := served.Rows[name], next.Rows[name]
		if was == 0 || now >= was {
			continue
		}
		if pct := 100 * float64(was-now) / float64(was); pct > lim.MaxRowDrop {
			out = append(out, fmt.Sprintf("%s: %d rows, down from %d (-%.1f%%, limit %g%%)", name, now, was, pct, lim.MaxRowDrop))
		}
	}
	return out
}

// Source is the production snapshot a run would clone.
type Source struct {
	DB     string
	Status string // update_process_status; "complete" when idle
	// Snapshot identifies the import: "<color> <completed at>"; when
	// update_status describes an import into the other color, "<live color>
	// <last change of its tables> (live)"; or the fixed SrcDB.
	Snapshot string
}

// current reports whether a copy built from builtFrom holds src's data.
func (src Source) current(builtFrom string) bool { return builtFrom == src.Snapshot }

// liveSource is the snapshot to clone, from update_status's color, status
// and completion time and the color www serves (live, "" when unknown).
// When live is not update_status's color, update_status says nothing about
// the live color's own import, so liveBuilt, the last change of its
// tables, identifies it.
func liveSource(srcPrefix, color, status, completed, live, liveBuilt string) Source {
	if live == "" || live == color {
		return Source{DB: srcPrefix + color, Status: status, Snapshot: color + " " + completed}
	}
	return Source{DB: srcPrefix + live, Status: "complete", Snapshot: fmt.Sprintf("%s %s (live)", live, liveBuilt)}
}

// Plan is what a run does.
type Plan struct {
	Build            bool   // false: keep the served databases
	Reason           string // why
	DB, RawDB, RefDB string // the databases to build (or, when not building, those served)
	// Snapshot is the production snapshot DB holds once the run is done:
	// the source's for a build, the one recorded for kept databases ("" when
	// none was recorded).
	Snapshot string
}

// Decide plans a run from the source and the snapshot the served databases
// were built from (builtFrom, "" when unknown).
func Decide(cfg Config, src Source, builtFrom string) Plan {
	if cfg.TargetDB != "" {
		return Plan{Build: true, Reason: "building into " + cfg.TargetDB, DB: cfg.TargetDB, RawDB: cfg.TargetDB + "_raw", RefDB: cfg.TargetDB + "_ref", Snapshot: src.Snapshot}
	}
	blue, green := cfg.Prefix+"_blue", cfg.Prefix+"_green"
	color := blue
	switch cfg.ActiveDB {
	case blue, green:
		keep := Plan{DB: cfg.ActiveDB, RawDB: cfg.ActiveDB + "_raw", RefDB: cfg.ActiveDB + "_ref", Snapshot: builtFrom}
		if src.Status != "complete" {
			keep.Reason = fmt.Sprintf("production import in progress (status=%s)", src.Status)
			return keep
		}
		if src.current(builtFrom) {
			keep.Reason = "already built from " + builtFrom
			return keep
		}
		if cfg.ActiveDB == blue {
			color = green
		}
		p := Plan{Build: true, DB: color, RawDB: color + "_raw", RefDB: color + "_ref", Snapshot: src.Snapshot}
		p.Reason = fmt.Sprintf("served databases built from '%s'; rebuilding from %s into %s", orUnknown(builtFrom), src.Snapshot, color)
		return p
	}
	return Plan{Build: true, DB: color, RawDB: color + "_raw", RefDB: color + "_ref", Snapshot: src.Snapshot,
		Reason: fmt.Sprintf("active='%s': bootstrapping into %s", cfg.ActiveDB, color)}
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// The mirror is served publicly, so it carries no auth or credential data:
// an explicit list for today's schema plus substrings for future tables.
var (
	excludedTables     = []string{"authorities", "data_access_tokens", "users"}
	excludedSubstrings = []string{"_backup", "token", "oauth", "session", "login", "password", "credential", "secret"}
)

// Cloned reports whether a production table is cloned.
func Cloned(table string) bool {
	if slices.Contains(excludedTables, table) {
		return false
	}
	lower := strings.ToLower(table)
	for _, s := range excludedSubstrings {
		if strings.Contains(lower, s) {
			return false
		}
	}
	return true
}

// Execer runs a statement; *clickhouse.Client is one.
type Execer interface {
	ExecuteServerwide(sql string) (string, error)
}

// retrying runs statements again after transient failures (DNS,
// connections, timeouts); every statement of a run is safe to repeat.
type retrying struct {
	c     Execer
	tries int
	delay time.Duration
	logf  func(string, ...any)
}

func (r retrying) query(sql string) (string, error) {
	var err error
	for i := 0; i < r.tries; i++ {
		if i > 0 {
			r.logf("retrying after: %v", err)
			time.Sleep(r.delay)
		}
		var out string
		if out, err = r.c.ExecuteServerwide(sql); err == nil {
			return strings.TrimRight(out, "\n"), nil
		}
	}
	return "", err
}

// Runner is a mirror run.
type Runner struct {
	Cfg Config
	C   Execer
	// Build makes the portal database from the clone; nil runs the
	// from-prod transform.
	Build func(db, rawDB, refDB string) error
	Logf  func(format string, args ...any)
	// RetryDelay is the wait before repeating a failed statement.
	RetryDelay time.Duration
}

// Run performs one mirror run and returns its plan.
func (r *Runner) Run(ctx context.Context) (Plan, error) {
	if err := r.Cfg.checkTarget(); err != nil {
		return Plan{}, err
	}
	q := retrying{c: r.C, tries: 6, delay: r.RetryDelay, logf: r.Logf}

	// 1) Production color and the import it serves.
	var src Source
	if r.Cfg.SrcDB != "" {
		src = Source{DB: r.Cfg.SrcDB, Status: "complete", Snapshot: r.Cfg.SrcDB}
		r.Logf("source %s", r.Cfg.SrcDB)
	} else {
		out, err := q.query(fmt.Sprintf("SELECT current_database_in_production, update_process_status, toString(time_of_last_update_process_completion) FROM `%s`.update_status WHERE portal_database = '%s' FORMAT TSV",
			r.Cfg.MgmtDB, ch.SQLLit(r.Cfg.PortalDatabase)))
		if err != nil {
			return Plan{}, err
		}
		f := strings.Split(out, "\t")
		if len(f) != 3 || (f[0] != "blue" && f[0] != "green") {
			return Plan{}, fmt.Errorf("unexpected production status %q", out)
		}
		if live := r.Cfg.LiveColor; live != "" && live != "blue" && live != "green" {
			return Plan{}, fmt.Errorf("LIVE_COLOR is %q, want blue or green", live)
		}
		liveBuilt := ""
		if live := r.Cfg.LiveColor; live != "" && live != f[0] {
			if liveBuilt, err = q.query(fmt.Sprintf("SELECT toString(max(metadata_modification_time)) FROM system.tables WHERE database = '%s' AND engine LIKE '%%MergeTree' FORMAT TSV",
				ch.SQLLit(r.Cfg.SrcPrefix+live))); err != nil {
				return Plan{}, err
			}
			if liveBuilt == "" || strings.HasPrefix(liveBuilt, "1970-01-01") {
				return Plan{}, fmt.Errorf("cannot tell when the live color %s%s was built", r.Cfg.SrcPrefix, live)
			}
		}
		src = liveSource(r.Cfg.SrcPrefix, f[0], f[1], f[2], r.Cfg.LiveColor, liveBuilt)
		r.Logf("production color=%s, status=%s, last import completed %s; www serves %s", f[0], f[1], f[2], orUnknown(r.Cfg.LiveColor))
	}

	// The snapshot the served databases were built from decides whether
	// to rebuild, and is what state.env reports when they stay served.
	builtFrom := ""
	if r.Cfg.TargetDB == "" && (r.Cfg.ActiveDB == r.Cfg.Prefix+"_blue" || r.Cfg.ActiveDB == r.Cfg.Prefix+"_green") {
		var err error
		if builtFrom, err = r.builtFrom(q, r.Cfg.ActiveDB+"_ref"); err != nil {
			return Plan{}, err
		}
	}
	plan := Decide(r.Cfg, src, builtFrom)
	r.Logf("%s", plan.Reason)
	if !plan.Build {
		return plan, r.writeState(plan)
	}

	// 2) One run builds at a time: the hourly run and one started by
	//    production's color swap may overlap.
	if r.Cfg.TargetDB == "" {
		won, err := r.lock(q, plan.RefDB)
		if err != nil {
			return plan, err
		}
		if !won {
			keep := r.keep(builtFrom)
			keep.Reason = "another run is building " + plan.DB
			r.Logf("%s", keep.Reason)
			return keep, r.writeState(keep)
		}
		defer q.query(fmt.Sprintf("DROP TABLE IF EXISTS `%s`.%s", plan.RefDB, lockTable))
		// A run that finished just before this one may have built the
		// target from this import already: switch to it.
		if built, err := r.builtFrom(q, plan.RefDB); err != nil {
			return plan, err
		} else if src.current(built) {
			plan.Build, plan.Snapshot, plan.Reason = false, built, fmt.Sprintf("%s already built from %s; switching to it", plan.DB, src.Snapshot)
			r.Logf("%s", plan.Reason)
			return plan, r.writeState(plan)
		}
		// A build of this import that an earlier run refused is not
		// rebuilt: the served databases stay, and the run fails again.
		if refused, reason, err := r.refused(q, plan.RefDB); err != nil {
			return plan, err
		} else if src.current(refused) && !r.Cfg.AllowShrink {
			if err := r.writeState(r.keep(builtFrom)); err != nil {
				return plan, err
			}
			return plan, fmt.Errorf("a build of %s was refused earlier (%s); keeping %s. Set MIRROR_ALLOW_SHRINK=1 to serve it anyway",
				src.Snapshot, reason, r.Cfg.ActiveDB)
		}
	}

	if err := r.checkSource(q, src.DB); err != nil {
		return plan, err
	}

	// 3) Empty the target databases (tables and views; the databases stay,
	//    since the job's user may not create or drop databases), then clone.
	//    DROP without SYNC returns at once and frees the name; ClickHouse
	//    removes the data in the background, so emptying takes seconds and
	//    does not wait on a busy server.
	for _, d := range []string{plan.DB, plan.RawDB, plan.RefDB} {
		for _, kind := range []string{"VIEW", "TABLE"} {
			op := "="
			if kind == "TABLE" {
				op = "!="
			}
			names, err := q.query(fmt.Sprintf("SELECT name FROM system.tables WHERE database = '%s' AND engine %s 'View' FORMAT TSV", ch.SQLLit(d), op))
			if err != nil {
				return plan, err
			}
			for _, name := range lines(names) {
				if name == lockTable {
					continue
				}
				if _, err := q.query(fmt.Sprintf("DROP %s IF EXISTS `%s`.`%s`", kind, d, name)); err != nil {
					return plan, err
				}
			}
		}
	}
	names, err := q.query(fmt.Sprintf("SELECT name FROM system.tables WHERE database = '%s' AND engine LIKE '%%MergeTree' ORDER BY name FORMAT TSV", ch.SQLLit(src.DB)))
	if err != nil {
		return plan, err
	}
	var tables []string
	for _, t := range lines(names) {
		if Cloned(t) {
			tables = append(tables, t)
		}
	}
	r.Logf("cloning %d tables from %s into %s", len(tables), src.DB, plan.RefDB)
	for i, t := range tables {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		if err := r.clone(q, src.DB, plan.RefDB, t); err != nil {
			return plan, err
		}
		r.Logf("  [%d/%d] %s", i+1, len(tables), t)
	}

	// 4) Portal database from the production schema.
	r.Logf("building %s from %s", plan.DB, plan.RefDB)
	build := r.Build
	if build == nil {
		build = func(db, rawDB, refDB string) error {
			_, err := transform.ApplyFromProd(ch.New(r.Cfg.URL, refDB), refDB, rawDB, db)
			return err
		}
	}
	if err := build(plan.DB, plan.RawDB, plan.RefDB); err != nil {
		return plan, err
	}
	samples, err := q.query(fmt.Sprintf("SELECT count() FROM `%s`.sample_derived FORMAT TSV", plan.DB))
	if err != nil {
		return plan, err
	}
	if samples == "0" || samples == "" {
		return plan, fmt.Errorf("%s has no samples", plan.DB)
	}
	r.Logf("sanity check: %s samples in %s", samples, plan.DB)

	// 5) Compare with the served build, unless there is none (bootstrap,
	//    or a fixed TARGET_DB).
	if r.Cfg.TargetDB == "" && plan.DB != r.Cfg.ActiveDB && (r.Cfg.ActiveDB == r.Cfg.Prefix+"_blue" || r.Cfg.ActiveDB == r.Cfg.Prefix+"_green") {
		if err := r.compare(q, plan, src, builtFrom); err != nil {
			return plan, err
		}
	}

	// 6) Record the snapshot, then hand over to the step that switches the
	//    API to the new databases.
	if _, err := q.query(fmt.Sprintf("CREATE TABLE IF NOT EXISTS `%s`._go_mirror_source (snapshot String, built_at DateTime DEFAULT now()) ENGINE = MergeTree ORDER BY tuple()", plan.RefDB)); err != nil {
		return plan, err
	}
	if _, err := q.query(fmt.Sprintf("INSERT INTO `%s`._go_mirror_source (snapshot) VALUES ('%s')", plan.RefDB, ch.SQLLit(src.Snapshot))); err != nil {
		return plan, err
	}
	if err := r.writeState(plan); err != nil {
		return plan, err
	}
	r.Logf("done: CBIOPORTAL_DB=%s", plan.DB)
	return plan, nil
}

// lockTable, in the target color's _ref database, holds one row per run
// that wants to build that color. The earliest row of the last 2 hours (a
// run's deadline) holds the lock; older rows are runs that died. A row
// names the Job the run is a pod of (JOB_NAME), so when Kubernetes retries
// a pod that died, the new pod of the same Job takes the lock over instead
// of waiting for its own dead pod's row to expire.
const lockTable = "_go_mirror_lock"

// lock records this run in refDB's lock table and reports whether it holds
// the lock.
func (r *Runner) lock(q retrying, refDB string) (bool, error) {
	id := fmt.Sprintf("%s/%d-%d", r.Cfg.JobName, os.Getpid(), time.Now().UnixNano())
	if _, err := q.query(fmt.Sprintf("CREATE TABLE IF NOT EXISTS `%s`.%s (id String, started DateTime64(3) DEFAULT now64(3)) ENGINE = MergeTree ORDER BY tuple()", refDB, lockTable)); err != nil {
		return false, err
	}
	if _, err := q.query(fmt.Sprintf("INSERT INTO `%s`.%s (id) VALUES ('%s')", refDB, lockTable, id)); err != nil {
		return false, err
	}
	holder, err := q.query(fmt.Sprintf("SELECT id FROM `%s`.%s WHERE started > now64(3) - INTERVAL 2 HOUR ORDER BY started, id LIMIT 1 FORMAT TSV", refDB, lockTable))
	if err != nil || holder == id {
		return holder == id, err
	}
	if r.Cfg.JobName != "" && strings.HasPrefix(holder, r.Cfg.JobName+"/") {
		r.Logf("taking over the lock from an earlier pod of job %s", r.Cfg.JobName)
		return true, nil
	}
	// Not the holder: take the row out again, so it does not hold the lock
	// for the runs after the holder.
	_, err = q.query(fmt.Sprintf("ALTER TABLE `%s`.%s DELETE WHERE id = '%s' SETTINGS mutations_sync = 2", refDB, lockTable, id))
	return false, err
}

// builtFrom is the production snapshot refDB's color was last built from,
// "" when none was recorded.
func (r *Runner) builtFrom(q retrying, refDB string) (string, error) {
	n, err := q.query(fmt.Sprintf("SELECT count() FROM system.tables WHERE database = '%s' AND name = '_go_mirror_source' FORMAT TSV", ch.SQLLit(refDB)))
	if err != nil || n != "1" {
		return "", err
	}
	return q.query(fmt.Sprintf("SELECT argMax(snapshot, built_at) FROM `%s`._go_mirror_source FORMAT TSV", refDB))
}

// refusedTable, in a color's _ref database, records the production
// snapshots whose builds into that color were refused. Emptying the color
// for a new build drops it.
const refusedTable = "_go_mirror_refused"

// refused is the production snapshot whose build into refDB's color was
// last refused, and why; "" when none was.
func (r *Runner) refused(q retrying, refDB string) (snapshot, reason string, err error) {
	n, err := q.query(fmt.Sprintf("SELECT count() FROM system.tables WHERE database = '%s' AND name = '%s' FORMAT TSV", ch.SQLLit(refDB), refusedTable))
	if err != nil || n != "1" {
		return "", "", err
	}
	out, err := q.query(fmt.Sprintf("SELECT argMax(snapshot, refused_at), argMax(reason, refused_at) FROM `%s`.%s FORMAT TSV", refDB, refusedTable))
	if err != nil {
		return "", "", err
	}
	snapshot, reason, _ = strings.Cut(out, "\t")
	return snapshot, reason, nil
}

// keep is the plan that leaves the served databases, built from snapshot
// builtFrom, in place.
func (r *Runner) keep(builtFrom string) Plan {
	return Plan{DB: r.Cfg.ActiveDB, RawDB: r.Cfg.ActiveDB + "_raw", RefDB: r.Cfg.ActiveDB + "_ref", Snapshot: builtFrom}
}

// checkSource fails when production's database db is missing, or a table
// the build reads is missing or empty.
func (r *Runner) checkSource(q retrying, db string) error {
	n, err := q.query(fmt.Sprintf("SELECT count() FROM system.databases WHERE name = '%s' FORMAT TSV", ch.SQLLit(db)))
	if err != nil {
		return err
	}
	if n != "1" {
		return fmt.Errorf("production database %s does not exist; nothing was copied", db)
	}
	rows, err := r.rowCounts(q, db, sourceTables)
	if err != nil {
		return err
	}
	var bad []string
	for _, t := range sourceTables {
		if n, ok := rows[t]; !ok {
			bad = append(bad, t+" (missing)")
		} else if n == 0 {
			bad = append(bad, t+" (empty)")
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("production database %s is not ready to copy, nothing was copied: %s", db, strings.Join(bad, ", "))
	}
	r.Logf("source check: %s has rows in all %d tables the build reads", db, len(sourceTables))
	return nil
}

// rowCounts is the number of rows of each of db's tables in names that
// exists, from ClickHouse's table metadata (no scan).
func (r *Runner) rowCounts(q retrying, db string, names []string) (map[string]uint64, error) {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = "'" + ch.SQLLit(n) + "'"
	}
	out, err := q.query(fmt.Sprintf("SELECT name, ifNull(total_rows, 0) FROM system.tables WHERE database = '%s' AND name IN (%s) FORMAT TSV",
		ch.SQLLit(db), strings.Join(quoted, ", ")))
	if err != nil {
		return nil, err
	}
	rows := map[string]uint64{}
	for _, l := range lines(out) {
		name, n, _ := strings.Cut(l, "\t")
		if rows[name], err = strconv.ParseUint(n, 10, 64); err != nil {
			return nil, fmt.Errorf("rows of %s.%s: %q", db, name, n)
		}
	}
	return rows, nil
}

// counts is what the build in db (and its _ref clone) is compared on.
func (r *Runner) counts(q retrying, db string) (Counts, error) {
	var c Counts
	var ref, portal []string
	for _, t := range comparedTables {
		if t.portal {
			portal = append(portal, t.table)
		} else {
			ref = append(ref, t.table)
		}
	}
	refRows, err := r.rowCounts(q, db+"_ref", append(ref, "cancer_study"))
	if err != nil {
		return c, err
	}
	portalRows, err := r.rowCounts(q, db, portal)
	if err != nil {
		return c, err
	}
	c.Rows = map[string]uint64{}
	for _, t := range ref {
		if n, ok := refRows[t]; ok {
			c.Rows[t] = n
		}
	}
	for _, t := range portal {
		if n, ok := portalRows[t]; ok {
			c.Rows["portal."+t] = n
		}
	}
	if _, ok := refRows["cancer_study"]; ok {
		out, err := q.query(fmt.Sprintf("SELECT DISTINCT cancer_study_identifier FROM `%s_ref`.cancer_study FORMAT TSV", db))
		if err != nil {
			return c, err
		}
		c.Studies = lines(out)
	}
	return c, nil
}

// compare refuses plan's build when it shrank beyond the limits against
// the served build (built from snapshot builtFrom): it records the refusal,
// keeps the served databases and fails. With AllowShrink it only logs what
// shrank.
func (r *Runner) compare(q retrying, plan Plan, src Source, builtFrom string) error {
	served, err := r.counts(q, r.Cfg.ActiveDB)
	if err != nil {
		return err
	}
	next, err := r.counts(q, plan.DB)
	if err != nil {
		return err
	}
	shrank := Shrinkage(served, next, r.Cfg.Limits)
	if len(shrank) == 0 {
		r.Logf("compared with %s: within the limits (%d studies served, %d in the new build)",
			r.Cfg.ActiveDB, len(served.Studies), len(next.Studies))
		return nil
	}
	for _, s := range shrank {
		r.Logf("shrank against %s: %s", r.Cfg.ActiveDB, s)
	}
	if r.Cfg.AllowShrink {
		r.Logf("MIRROR_ALLOW_SHRINK=1: serving %s anyway", plan.DB)
		return nil
	}
	reason := strings.Join(shrank, "; ")
	if _, err := q.query(fmt.Sprintf("CREATE TABLE IF NOT EXISTS `%s`.%s (snapshot String, reason String, refused_at DateTime DEFAULT now()) ENGINE = MergeTree ORDER BY tuple()", plan.RefDB, refusedTable)); err != nil {
		return err
	}
	if _, err := q.query(fmt.Sprintf("INSERT INTO `%s`.%s (snapshot, reason) VALUES ('%s', '%s')", plan.RefDB, refusedTable, ch.SQLLit(src.Snapshot), ch.SQLLit(reason))); err != nil {
		return err
	}
	if err := r.writeState(r.keep(builtFrom)); err != nil {
		return err
	}
	return fmt.Errorf("refusing to serve %s, built from %s: it shrank against %s: %s. %s stays served; set MIRROR_ALLOW_SHRINK=1 to serve it anyway",
		plan.DB, src.Snapshot, r.Cfg.ActiveDB, reason, r.Cfg.ActiveDB)
}

// clone makes dst.table a zero-copy clone of src.table. CLONE AS creates
// the table and then attaches the source's parts, so a failed attempt can
// leave an empty table behind: each attempt starts by dropping it. The
// statement runs with the source as the session database, where some
// ClickHouse versions look for the parts whatever the qualifier says.
func (r *Runner) clone(q retrying, src, dst, table string) error {
	c := ch.New(r.Cfg.URL, src)
	var err error
	for i := 0; i < q.tries; i++ {
		if i > 0 {
			r.Logf("retrying after: %v", err)
			time.Sleep(q.delay)
		}
		if _, err = c.Execute(fmt.Sprintf("DROP TABLE IF EXISTS `%s`.`%s`", dst, table)); err != nil {
			continue
		}
		if _, err = c.Execute(fmt.Sprintf("CREATE TABLE `%s`.`%s` CLONE AS `%s`.`%s`", dst, table, src, table)); err == nil {
			return nil
		}
	}
	return err
}

func lines(s string) []string {
	var out []string
	for l := range strings.SplitSeq(s, "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// writeState writes <Workdir>/state.env with the databases to serve and
// the production snapshot they hold.
func (r *Runner) writeState(p Plan) error {
	if err := os.MkdirAll(r.Cfg.Workdir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.Cfg.Workdir, "state.env"), []byte(stateEnv(p)), 0o644)
}

// stateEnv is state.env's content, a file the next step sources with sh.
// SOURCE_SNAPSHOT is the plan's snapshot: "<color> <completed at>" (or
// "<color> <built at> (live)" when production's last import was not swapped in),
// so its first word is the production color go serves; after a run from a
// fixed SRC_DB it is that database's name, and "" when unknown. It is
// single-quoted, with quotes, backslashes and control characters replaced
// by "_", so it is also safe inside a JSON string.
func stateEnv(p Plan) string {
	snapshot := strings.Map(func(c rune) rune {
		if c == '\'' || c == '"' || c == '\\' || c < ' ' || c == 0x7f {
			return '_'
		}
		return c
	}, p.Snapshot)
	return fmt.Sprintf("CBIOPORTAL_DB=%s\nCBIOPORTAL_RAW_DB=%s\nCBIOPORTAL_REF_DB=%s\nSOURCE_SNAPSHOT='%s'\n", p.DB, p.RawDB, p.RefDB, snapshot)
}

// Command is `cbioportal-rewrite-test java-v7-to-go mirror`.
func Command() *cobra.Command {
	return &cobra.Command{
		Use:   "mirror",
		Short: "rebuild go's databases from a clone of production's",
		Long: `Mirror rebuilds go's databases from a zero-copy clone of Java cBioPortal's
production database (see docs/deployment.md, "Mirroring production").
Settings come from the environment:

  CLICKHOUSE_URL, CLICKHOUSE_USER, CLICKHOUSE_PASSWORD
  PREFIX           go's blue/green databases (dev_cbioportal_public_go)
  ACTIVE_DB        the database served now
  WORKDIR          state.env goes here (/work)
  MGMT_DB          holds update_status (publicdb_update_management_database)
  SRC_PREFIX       production's color databases (cbioportal_public_)
  PORTAL_DATABASE  the update_status row (public)
  SRC_DB           clone this database instead of the live production color
  TARGET_DB        build into TARGET_DB, its _raw and its _ref instead of
                   the inactive color

A new build is not served when, compared with the served one, more
studies are missing or a compared table lost more rows than allowed:

  MIRROR_MAX_STUDY_DROP  percent of the served studies that may be missing (5)
  MIRROR_MAX_ROW_DROP    percent of a table's rows that may be lost (10)
  MIRROR_ALLOW_SHRINK    1 serves the build anyway, for a deliberate removal`,
		Args: cli.ArgsBetween(0, 0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := ConfigFromEnv()
			if err != nil {
				return cli.Usagef("%v", err)
			}
			if cfg.URL == "" {
				return cli.Usagef("CLICKHOUSE_URL is not set")
			}
			stdout := cmd.OutOrStdout()
			logf := func(format string, a ...any) {
				fmt.Fprintf(stdout, "[mirror %s] %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, a...))
			}
			r := &Runner{Cfg: cfg, C: ch.New(cfg.URL, "default"), Logf: logf, RetryDelay: 10 * time.Second}
			if _, err := r.Run(context.Background()); err != nil {
				logf("FAIL: %v", err)
				return cli.ErrReported
			}
			return nil
		},
	}
}
