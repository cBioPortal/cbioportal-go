package hub

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cbioportal/cbioportal-go/internal/cli"
	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
	"github.com/cbioportal/cbioportal-go/internal/datahub"
	"github.com/cbioportal/cbioportal-go/internal/ingest"
	"github.com/cbioportal/cbioportal-go/internal/studyimport"
	"github.com/cbioportal/cbioportal-go/ops/cbioportal.org/internal/job"
	"github.com/cbioportal/cbioportal-go/ops/cbioportal.org/internal/preview"
)

// syncTable records each master sync of the hub, in its raw database.
const syncTable = "_hub_master_sync"

// MasterSettings are the settings of a master sync, from the environment.
type MasterSettings struct {
	Hub        preview.Databases
	Branch     string // DATAHUB_BRANCH, default master
	DatahubGit string
	Workdir    string
	// RetryAfter is how long a sync waits before it tries a commit whose
	// import failed again (RETRY_AFTER).
	RetryAfter time.Duration
	LockWait   time.Duration
	LockStale  time.Duration
	LockPoll   time.Duration
	// All imports every study at master's head, also when the hub is up to
	// date, for example after the importer starts keeping more of each
	// study.
	All bool
}

// MasterSettingsFromEnv reads the MasterSettings.
func MasterSettingsFromEnv() (*MasterSettings, error) {
	s := &MasterSettings{
		Hub:        HubDatabases(),
		Branch:     cli.EnvOr("DATAHUB_BRANCH", "master"),
		DatahubGit: cli.EnvOr("DATAHUB_GIT", datahub.DefaultGit),
		Workdir:    cli.EnvOr("WORKDIR", "/tmp/hub-sync"),
	}
	var err error
	if s.RetryAfter, err = job.EnvSeconds("RETRY_AFTER", 30*time.Minute); err != nil {
		return nil, err
	}
	if s.LockWait, err = job.EnvSeconds("LOCK_WAIT", 2*time.Hour); err != nil {
		return nil, err
	}
	if s.LockStale, err = job.EnvSeconds("LOCK_STALE", 10*time.Minute); err != nil {
		return nil, err
	}
	if s.LockPoll, err = job.EnvSeconds("LOCK_POLL", 30*time.Second); err != nil {
		return nil, err
	}
	return s, nil
}

// SyncState is what the hub's sync table says about earlier syncs.
type SyncState struct {
	Imported string    // the last commit imported ("": none yet)
	Last     string    // the commit of the last sync
	Failed   bool      // the last sync failed
	At       time.Time // when the last sync ended
	// FailedStudies are the study directories whose import failed in the
	// last sync of Imported, imported again by the next sync.
	FailedStudies []string
	// Unbuilt is set when the last sync staged the studies of Last but
	// building the hub failed for lack of resources (conclusion
	// "unbuilt"): the raw database holds Last, the hub serves Imported.
	Unbuilt bool
}

// base is the commit the raw database holds: the next sync imports the
// changes since it.
func (st SyncState) base() string {
	if st.Unbuilt {
		return st.Last
	}
	return st.Imported
}

// SyncDecision is what a sync does about master's head commit.
type SyncDecision struct {
	Run    bool
	Reason string
	// BuildOnly builds the hub from the studies staged by the last sync,
	// which failed to build it, without staging any.
	BuildOnly bool
}

// DecideSync says whether a sync imports head: not when it is the commit
// imported last, nor while a failed import of it waits RetryAfter. The
// studies that failed in the import of head are tried again after
// RetryAfter.
func DecideSync(st SyncState, head string, now time.Time, retryAfter time.Duration) SyncDecision {
	switch {
	case st.Unbuilt && head == st.Last && now.Sub(st.At) < retryAfter:
		return SyncDecision{Reason: fmt.Sprintf("building the hub at %s failed at %s; its studies are staged, built again after %s",
			short(head), st.At.Format(time.DateTime), st.At.Add(retryAfter).Format(time.DateTime))}
	case st.Unbuilt && head == st.Last:
		return SyncDecision{Run: true, BuildOnly: true, Reason: fmt.Sprintf("building the hub at %s again from its staged studies", short(head))}
	case st.Unbuilt:
		return SyncDecision{Run: true, Reason: fmt.Sprintf("master moved from %s, staged but not built, to %s", short(st.Last), short(head))}
	case head == st.Imported && len(st.FailedStudies) > 0 && now.Sub(st.At) >= retryAfter:
		return SyncDecision{Run: true, Reason: fmt.Sprintf("trying the %d studies that failed at %s again", len(st.FailedStudies), short(head))}
	case head == st.Imported && len(st.FailedStudies) > 0:
		return SyncDecision{Reason: fmt.Sprintf("up to date at %s but for %d failed studies, tried again after %s",
			short(head), len(st.FailedStudies), st.At.Add(retryAfter).Format(time.DateTime))}
	case head == st.Imported:
		return SyncDecision{Reason: "up to date at " + short(head)}
	case head == st.Last && st.Failed && now.Sub(st.At) < retryAfter:
		return SyncDecision{Reason: fmt.Sprintf("importing %s failed at %s; trying again after %s",
			short(head), st.At.Format(time.DateTime), st.At.Add(retryAfter).Format(time.DateTime))}
	case st.Imported == "":
		return SyncDecision{Run: true, Reason: "first import of " + short(head)}
	}
	return SyncDecision{Run: true, Reason: fmt.Sprintf("master moved from %s to %s", short(st.Imported), short(head))}
}

// SyncPlan is what a sync changes on the hub.
type SyncPlan struct {
	Import []string // study directories to import
	Gone   []string // study directories deleted since the last import
	Panels bool     // reload the shared gene panels
}

// PlanSync plans a sync from the study directories at the new commit, the
// files that changed since the last imported one and the studies whose
// import failed last time. With no last import (first), every study is
// imported.
func PlanSync(headStudies, changed, failed []string, first bool) SyncPlan {
	if first {
		return SyncPlan{Import: headStudies, Panels: true}
	}
	var p SyncPlan
	for _, d := range datahub.StudyDirs(changed) {
		if slices.Contains(headStudies, d) {
			p.Import = append(p.Import, d)
		} else {
			p.Gone = append(p.Gone, d)
		}
	}
	for _, d := range failed {
		if slices.Contains(headStudies, d) && !slices.Contains(p.Import, d) {
			p.Import = append(p.Import, d)
		}
	}
	slices.Sort(p.Import)
	p.Panels = datahub.TouchesGenePanels(changed)
	return p
}

// SyncMaster brings hub.cbioportal.org up to datahub's master branch. It
// runs every minute, so it first compares master's head commit with the
// last one imported, which takes a second, and stops when they are the
// same. Otherwise it imports, in one import at the head commit, every
// study that changed since the last imported commit, and removes the
// studies deleted from master. Several merges since the last sync are one
// import; the commits between are not imported one by one. The head is
// recorded as imported only when the import succeeded.
func SyncMaster(ctx context.Context, st *MasterSettings) error {
	head, err := datahub.HeadCommit(ctx, st.DatahubGit, st.Branch)
	if err != nil {
		return err
	}
	c := ch.New(job.ClickHouseURL(), "default")
	state, err := readSyncState(c, st.Hub.Raw)
	if err != nil {
		return err
	}
	d := DecideSync(state, head, time.Now().UTC(), st.RetryAfter)
	if st.All {
		d = SyncDecision{Run: true, Reason: "importing every study at " + short(head)}
	}
	job.Logf("%s", d.Reason)
	if !d.Run {
		return nil
	}
	if d.BuildOnly {
		return buildStaged(ctx, c, st, head, state.FailedStudies)
	}

	repo := filepath.Join(st.Workdir, "datahub")
	defer os.RemoveAll(repo)
	// Files the LFS store lacks are taken from GitHub's LFS of datahub.
	co := &datahub.Checkout{Dir: repo, Git: st.DatahubGit, FallbackLFSURL: strings.TrimSuffix(st.DatahubGit, "/") + "/info/lfs", Logf: job.Logf}
	head, err = co.Fetch(ctx, st.Branch, nil)
	if err != nil {
		return err
	}
	files, err := co.Files(ctx, head)
	if err != nil {
		return err
	}
	headStudies := datahub.StudyDirsWithMeta(files)
	if len(headStudies) == 0 {
		// A checkout without studies is broken, not an empty datahub:
		// syncing it would remove every study from the hub.
		return recordFailure(c, st.Hub.Raw, head, fmt.Errorf("%s at %s has no studies", st.Branch, short(head)))
	}
	base := state.base()
	if st.All {
		base = ""
	}
	var changed []string
	if base != "" && base != head {
		if err := co.FetchCommit(ctx, base); err != nil {
			return fmt.Errorf("fetching the last imported commit %s: %w", short(base), err)
		}
		if changed, err = co.ChangedFiles(ctx, base, head); err != nil {
			return err
		}
	}
	plan := PlanSync(headStudies, changed, state.FailedStudies, base == "")
	var goneIDs []string
	for _, dir := range plan.Gone {
		meta, err := co.Show(ctx, base, dir+"/meta_study.txt")
		if id := datahub.StudyIDFromMeta(meta); err == nil && id != "" {
			goneIDs = append(goneIDs, id)
		}
	}
	job.Logf("%d studies to import, %d to remove, gene panels changed: %v", len(plan.Import), len(goneIDs), plan.Panels)
	if len(plan.Import) == 0 && len(goneIDs) == 0 && !plan.Panels && !state.Unbuilt {
		return recordSync(c, st.Hub.Raw, head, "success", 0, 0, nil)
	}
	if err := co.SetPaths(ctx, plan.Import); err != nil {
		return err
	}
	if err := co.CheckoutFetched(ctx); err != nil {
		return err
	}

	release, err := lockHub(ctx, c, st, head)
	if err != nil {
		return err
	}
	defer release()

	dirs := make([]string, len(plan.Import))
	for i, s := range plan.Import {
		dirs[i] = filepath.Join(repo, s)
	}
	raw := ch.New(job.ClickHouseURL(), st.Hub.Raw)
	if base == "" {
		// The first import also removes the studies the hub holds that
		// master does not have.
		extra, err := studiesNotIn(raw, st.Hub.Raw, dirs)
		if err != nil {
			return err
		}
		goneIDs = append(goneIDs, extra...)
	}
	for _, id := range goneIDs {
		if _, err := ingest.RemoveStudy(raw, id); err != nil {
			return recordFailure(c, st.Hub.Raw, head, fmt.Errorf("removing %s: %w", id, err))
		}
		job.Logf("removed %s", id)
	}
	res, err := studyimport.Run(studyimport.Options{
		URL: job.ClickHouseURL(), DB: st.Hub.DB, RawDB: st.Hub.Raw, RefDB: st.Hub.Ref,
		Seed:       datahub.NewestSeed(repo),
		GenePanels: filepath.Join(repo, datahub.GenePanelsDir), ReloadPanels: plan.Panels,
		Prepare: func(dir string) error {
			_, err := co.PullLFS(ctx, rel(repo, dir))
			return err
		},
		Done:            func(dir string) { os.RemoveAll(dir) },
		KeepOnOverload:  true,
		ProductionRules: true,
		Logf:            job.Logf,
	}, dirs)
	return recordRun(c, st.Hub.Raw, head, res, err, len(goneIDs), failedStudies(repo, res))
}

// recordRun records the outcome of an import run at head: a failure, an
// unbuilt hub, or a success, which is partial while failed studies remain.
// res may be nil when err is set.
func recordRun(c *ch.Client, rawDB, head string, res *studyimport.Result, err error, removed int, failed []string) error {
	switch {
	case err != nil:
		return recordFailure(c, rawDB, head, err)
	case res.BuildPending:
		return recordUnbuilt(c, rawDB, head, res, removed, failed)
	case res.TransformErr != nil:
		return recordFailure(c, rawDB, head, fmt.Errorf("building the hub: %w", res.TransformErr))
	case res.PanelsErr != nil:
		return recordFailure(c, rawDB, head, fmt.Errorf("loading the gene panels: %w", res.PanelsErr))
	}
	job.Logf("hub at %s: %d studies imported, %d removed, %d failed", short(head), res.Count(studyimport.Imported), removed, len(failed))
	conclusion := "success"
	if len(failed) > 0 {
		conclusion = "partial"
	}
	return recordSync(c, rawDB, head, conclusion, res.Count(studyimport.Imported), removed, failed)
}

// failedStudies lists the study directories whose import failed.
func failedStudies(repo string, res *studyimport.Result) []string {
	var failed []string
	if res == nil {
		return nil
	}
	for _, s := range res.Studies {
		if s.Status == studyimport.Failed {
			failed = append(failed, rel(repo, s.Dir))
			job.Logf("study %s failed to import and is not on the hub: %v", rel(repo, s.Dir), s.Err)
		}
	}
	return failed
}

// lockHub takes the hub's import lock and returns its release.
func lockHub(ctx context.Context, c *ch.Client, st *MasterSettings, head string) (func(), error) {
	lock := &studyimport.Lock{C: c, DB: st.Hub.Raw, Table: HubLockTable, Owner: owner("master-" + short(head)),
		Wait: st.LockWait, Stale: st.LockStale, Poll: st.LockPoll, Logf: job.Logf}
	if err := lock.Acquire(ctx); err != nil {
		return nil, err
	}
	return func() {
		if err := lock.Release(); err != nil {
			job.Logf("%v", err)
		}
	}, nil
}

// buildStaged builds the hub from the studies the last sync staged at
// head, after building it failed for lack of resources. failed are the
// studies that failed to stage in that sync; they stay recorded so they
// are retried.
func buildStaged(ctx context.Context, c *ch.Client, st *MasterSettings, head string, failed []string) error {
	release, err := lockHub(ctx, c, st, head)
	if err != nil {
		return err
	}
	defer release()
	res, err := studyimport.Run(studyimport.Options{
		URL: job.ClickHouseURL(), DB: st.Hub.DB, RawDB: st.Hub.Raw, RefDB: st.Hub.Ref,
		KeepOnOverload: true, Logf: job.Logf,
	}, nil)
	return recordRun(c, st.Hub.Raw, head, res, err, 0, failed)
}

// recordUnbuilt records a sync of sha that staged its studies but could
// not build the hub for lack of resources, so the next sync after
// RetryAfter builds it from them, and returns the build's error.
func recordUnbuilt(c *ch.Client, rawDB, sha string, res *studyimport.Result, removed int, failed []string) error {
	err := fmt.Errorf("building the hub: %w", res.TransformErr)
	if recErr := recordSync(c, rawDB, sha, "unbuilt", res.Count(studyimport.Imported), removed, failed, err.Error()); recErr != nil {
		job.Logf("WARN: could not record the unbuilt sync: %v", recErr)
	}
	return err
}

// studiesNotIn lists the studies of the raw database whose ids are not
// those of the study directories dirs.
func studiesNotIn(raw *ch.Client, rawDB string, dirs []string) ([]string, error) {
	keep := map[string]bool{}
	for _, d := range dirs {
		if id, err := studyimport.StudyID(d); err == nil {
			keep[id] = true
		}
	}
	text, err := job.Query(raw, fmt.Sprintf("SELECT DISTINCT study_id FROM `%s`.cancer_study ORDER BY study_id FORMAT TSV", rawDB))
	if err != nil {
		if strings.Contains(err.Error(), "UNKNOWN_TABLE") {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for id := range strings.SplitSeq(text, "\n") {
		if id != "" && !keep[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func syncTableName(rawDB string) string { return fmt.Sprintf("`%s`.`%s`", rawDB, syncTable) }

// readSyncState reads the sync table, creating it the first time.
func readSyncState(c *ch.Client, rawDB string) (SyncState, error) {
	exists, err := job.Query(c, fmt.Sprintf("EXISTS TABLE %s FORMAT TSV", syncTableName(rawDB)))
	if err != nil {
		return SyncState{}, err
	}
	if exists != "1" {
		if err := c.EnsureDatabase(rawDB); err != nil {
			return SyncState{}, err
		}
		if _, err := c.ExecuteServerwide("CREATE TABLE IF NOT EXISTS " + syncTableName(rawDB) +
			" (sha String, conclusion String, imported UInt32, removed UInt32, failed UInt32, error String, finished DateTime," +
			" failed_studies Array(String)) ENGINE = MergeTree ORDER BY finished"); err != nil {
			return SyncState{}, err
		}
		return SyncState{}, nil
	}
	read := func() (string, error) {
		return job.Query(c, fmt.Sprintf("SELECT argMaxIf(sha, finished, conclusion IN ('success', 'partial')), argMax(sha, finished), "+
			"argMax(conclusion, finished), toUnixTimestamp(max(finished)), "+
			"arrayStringConcat(argMaxIf(failed_studies, finished, conclusion IN ('success', 'partial', 'unbuilt')), ' ') FROM %s FORMAT TSV", syncTableName(rawDB)))
	}
	text, err := read()
	if err != nil && strings.Contains(err.Error(), "failed_studies") {
		// A sync table from before failed studies were recorded.
		if _, err := c.ExecuteServerwide("ALTER TABLE " + syncTableName(rawDB) + " ADD COLUMN IF NOT EXISTS failed_studies Array(String)"); err != nil {
			return SyncState{}, err
		}
		text, err = read()
	}
	if err != nil {
		return SyncState{}, err
	}
	f := strings.Split(text, "\t")
	if len(f) != 5 {
		return SyncState{}, fmt.Errorf("reading %s: unexpected %q", syncTable, text)
	}
	at, _ := strconv.ParseInt(f[3], 10, 64)
	return SyncState{Imported: f[0], Last: f[1], Failed: f[2] == "failure", Unbuilt: f[2] == "unbuilt", At: time.Unix(at, 0).UTC(),
		FailedStudies: strings.Fields(f[4])}, nil
}

// recordSync records a sync of sha; failed lists the study directories
// whose import failed.
func recordSync(c *ch.Client, rawDB, sha, conclusion string, imported, removed int, failed []string, errText ...string) error {
	quoted := make([]string, len(failed))
	for i, d := range failed {
		quoted[i] = "'" + ch.SQLLit(d) + "'"
	}
	_, err := c.ExecuteServerwide(fmt.Sprintf("INSERT INTO %s (sha, conclusion, imported, removed, failed, error, finished, failed_studies) "+
		"SELECT '%s', '%s', %d, %d, %d, '%s', now(), [%s]",
		syncTableName(rawDB), ch.SQLLit(sha), conclusion, imported, removed, len(failed), ch.SQLLit(strings.Join(errText, "")), strings.Join(quoted, ", ")))
	return err
}

// recordFailure records a failed sync of sha, so the next syncs wait
// RetryAfter before trying it again, and returns err.
func recordFailure(c *ch.Client, rawDB, sha string, err error) error {
	if recErr := recordSync(c, rawDB, sha, "failure", 0, 0, nil, err.Error()); recErr != nil {
		job.Logf("WARN: could not record the failed sync: %v", recErr)
	}
	return err
}
