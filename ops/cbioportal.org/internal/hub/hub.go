// Package hub keeps hub.cbioportal.org up to date with datahub's master
// branch (SyncMaster), and builds a preview of each cBioPortal/datahub pull
// request labelled `preview` in databases of its own (ImportPR), reporting
// the result on the pull request.
package hub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cbioportal/cbioportal-go/internal/cli"
	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
	"github.com/cbioportal/cbioportal-go/internal/datahub"
	"github.com/cbioportal/cbioportal-go/internal/studyimport"
	"github.com/cbioportal/cbioportal-go/internal/validate"
	"github.com/cbioportal/cbioportal-go/ops/cbioportal.org/internal/github"
	"github.com/cbioportal/cbioportal-go/ops/cbioportal.org/internal/job"
	"github.com/cbioportal/cbioportal-go/ops/cbioportal.org/internal/preview"
)

// DatahubRepo is the GitHub repository of datahub.
const DatahubRepo = "cBioPortal/datahub"

// DefaultPythonValidator is where the image keeps cbioportal-core's
// validateData.py.
const DefaultPythonValidator = "/opt/cbioportal-core/scripts/importer/validateData.py"

// GoValidatorSetting is the VALIDATOR value that selects the Go validator.
const GoValidatorSetting = "go"

// Default names of the pull request previews.
const (
	// DefaultPRPrefix starts the database names of a pull request's
	// preview: <prefix><N>, _raw and _ref.
	DefaultPRPrefix = "dev_cbioportal_go_prdatahub"
	// DefaultPRBase is a preview's address; <N> is the pull request.
	DefaultPRBase = "https://datahub-pr-<N>.gopreview.cbioportal.org"
)

// Settings of a pull request's import into its own preview, from the
// environment the Job manifest sets.
type Settings struct {
	PR           int
	HeadSHA      string // the commit this Job is for
	DB, Raw, Ref string // the preview's databases: HUB_PR_DB_PREFIX plus the PR number
	// Hub is hub.cbioportal.org's databases (HUB_DB, HUB_RAW_DB,
	// HUB_REF_DB), which `hub-preview: pr-studies-plus-hub` copies.
	Hub           preview.Databases
	HubLockTable  string
	Base          string // the preview's address (HUB_PR_BASE)
	Workdir       string
	LogURL        string
	LockWait      time.Duration
	LockStale     time.Duration
	LockPoll      time.Duration
	LockHeartbeat time.Duration
	Owner         string // the lock holder's name (default: pr-<N>-<sha>-<host>-<pid>)
	DatahubGit    string

	// Validation: Validator is "go" for the Go validator (the importer's
	// validate command, Importer), the path of a validateData.py, or ""
	// to skip validation. Python is validateData.py's interpreter, HubAPI
	// the API the portal information is read from.
	Validator       string
	Importer        string
	Python          string
	HubAPI          string
	ValidateTimeout time.Duration
	// Compare, with the Go validator, also runs PythonValidator on each
	// study, bounded by CompareTimeout, and logs whether it agrees. It
	// never changes the validation's result.
	Compare         bool
	PythonValidator string
	CompareTimeout  time.Duration
}

// SettingsFromEnv reads the Settings.
func SettingsFromEnv() (*Settings, error) {
	v := os.Getenv("PR_NUMBER")
	pr, err := strconv.Atoi(v)
	if v == "" || err != nil || pr <= 0 || strings.TrimLeft(v, "0123456789") != "" {
		return nil, fmt.Errorf("PR_NUMBER must be a number, not %q", v)
	}
	pd := preview.DatabasesFor(cli.EnvOr("HUB_PR_DB_PREFIX", DefaultPRPrefix), pr)
	s := &Settings{
		PR:           pr,
		HeadSHA:      os.Getenv("HEAD_SHA"),
		DB:           pd.DB,
		Raw:          pd.Raw,
		Ref:          pd.Ref,
		Hub:          HubDatabases(),
		HubLockTable: HubLockTable,
		Base:         strings.ReplaceAll(cli.EnvOr("HUB_PR_BASE", DefaultPRBase), "<N>", strconv.Itoa(pr)),
		Workdir:      cli.EnvOr("WORKDIR", "/tmp/hub-import"),
		DatahubGit:   cli.EnvOr("DATAHUB_GIT", datahub.DefaultGit),
	}
	s.LogURL = cli.EnvOr("LOG_URL", s.Base)
	s.HubAPI = cli.EnvOr("HUB_API", cli.EnvOr("HUB_BASE", DefaultHubBase))
	s.Validator = cli.EnvOr("VALIDATOR", "off")
	if s.Validator == "off" {
		s.Validator = ""
	}
	s.Importer = cli.EnvOr("IMPORTER", "cbioportal-import")
	s.Python = cli.EnvOr("PYTHON", "python3")
	if s.ValidateTimeout, err = job.EnvSeconds("VALIDATE_TIMEOUT", time.Hour); err != nil {
		return nil, err
	}
	s.Compare = cli.EnvOr("VALIDATE_COMPARE", "false") == "true"
	s.PythonValidator = cli.EnvOr("PYTHON_VALIDATOR", DefaultPythonValidator)
	if s.CompareTimeout, err = job.EnvSeconds("VALIDATE_COMPARE_TIMEOUT", 15*time.Minute); err != nil {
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

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// ErrFailed is returned by ImportPR when the import failed (after
// reporting it).
var ErrFailed = errors.New("hub import failed")

type run struct {
	*Settings
	ctx       context.Context
	gh        *github.Client
	ch        *ch.Client
	status    *github.Status
	lock      *studyimport.Lock
	summary   job.Summary
	ok, fails int
	studies   int

	repo     string                    // the checkout
	failed   []studyimport.StudyResult // studies that failed to stage, in order
	complete bool                      // every study was imported
	// unlock records a complete import and releases the import lock; set
	// while the lock is held.
	unlock func()

	validator *Validator
	// compare is validateData.py, run next to the Go validator to compare
	// their output; nil when not comparing.
	compare *Validator
	// validatedBy names the validator in the validation check's summary.
	validatedBy string
	// vstatus is the validation's own Check Run, so the import's check
	// completes as soon as the preview is ready.
	vstatus     *github.Status
	validations map[string]Validation // by study directory, relative to the checkout
	order       []string              // validated study directories, in order
	running     []*runningValidation  // started, not yet collected
	comparing   []*runningValidation  // collected, comparison not yet logged
	// byDir holds the validations whose study is still importing. The
	// import starts and ends studies concurrently, so byDirMu guards it.
	byDir   map[string]*runningValidation
	byDirMu sync.Mutex
}

func (r *run) importLog() string { return fmt.Sprintf("`%s`.`_hub_import_log`", r.Raw) }

// ImportPR imports the studies a datahub pull request changes into the
// pull request's own preview (see the package README for the steps).
func ImportPR(ctx context.Context, st *Settings, gh *github.Client) error {
	r := &run{Settings: st, ctx: ctx, gh: gh, ch: ch.New(job.ClickHouseURL(), "default")}
	if err := os.MkdirAll(r.Workdir, 0o755); err != nil {
		return err
	}

	pr, err := gh.PR(ctx, DatahubRepo, r.PR)
	if err != nil {
		return fmt.Errorf("cannot read PR #%d: %w", r.PR, err)
	}
	if r.HeadSHA == "" {
		r.HeadSHA = pr.Head.SHA
	}
	job.Logf("PR #%d head %s, Job for %s", r.PR, pr.Head.SHA, r.HeadSHA)
	if r.Owner == "" {
		host, _ := os.Hostname()
		r.Owner = fmt.Sprintf("pr-%d-%s-%s-%d", r.PR, short(r.HeadSHA), host, os.Getpid())
	}

	files, err := gh.PRFiles(ctx, DatahubRepo, r.PR)
	if err != nil {
		return fmt.Errorf("cannot list the PR's files: %w", err)
	}
	settings, modeErr := ParsePreviewRequest(pr.Body)
	mode := settings.Mode
	job.Logf("hub-preview: %s %s", mode, strings.Join(settings.Only, " "))
	studies, unchanged, panelsChanged := Plan(files, settings.Only)
	for _, s := range unchanged {
		job.Logf("%s is listed under hub-preview but the PR does not change it", s)
	}
	r.studies = len(studies)
	if len(studies) == 0 && !panelsChanged {
		job.Logf("no studies to import")
		return nil
	}
	job.Logf("studies: %s", strings.Join(studies, " "))

	// Argo CD recreates a finished Job once its TTL removes it; a commit
	// that was imported already in the same mode is not imported again.
	if _, err := r.ensureDatabases(); err != nil {
		return err
	}
	doneAt, err := job.Query(r.ch, fmt.Sprintf("SELECT max(finished) FROM %s WHERE pr = %d AND sha = '%s' AND mode = '%s' HAVING count() > 0 FORMAT TSV",
		r.importLog(), r.PR, ch.SQLLit(r.HeadSHA), ch.SQLLit(mode)))
	if err != nil {
		return err
	}
	if doneAt != "" {
		job.Logf("commit %s was imported at %s; nothing to do", r.HeadSHA, doneAt)
		return nil
	}

	r.status = &github.Status{C: gh, Repo: DatahubRepo, SHA: r.HeadSHA, CheckName: "Hub preview import",
		Environment: PreviewEnvironment(r.PR), Description: "Preview of datahub#" + strconv.Itoa(r.PR), LogURL: r.LogURL, Logf: job.Logf}
	r.status.Start(ctx, "Importing studies...", fmt.Sprintf("[Logs](%s) · [preview](%s)", r.LogURL, r.Base), r.Base+"/")
	if modeErr != nil {
		r.summary.Add("- :x: %v", modeErr)
		return r.finish("failure", "Invalid hub-preview setting")
	}
	for _, s := range unchanged {
		r.summary.Add("- :information_source: `%s` is listed under `hub-preview:`, but this pull request does not change it, so it is not imported", s)
	}

	// The checkout; LFS files are downloaded per study, just before its
	// ingest, and the study is deleted after.
	repo := filepath.Join(r.Workdir, "datahub")
	fallback := pr.HeadCloneURL()
	if fallback == "" {
		fallback = r.DatahubGit
	}
	co := &datahub.Checkout{Dir: repo, Git: r.DatahubGit, FallbackLFSURL: fallback + "/info/lfs", Logf: job.Logf}
	fetched, err := co.Fetch(ctx, fmt.Sprintf("pull/%d/head", r.PR), studies)
	if err != nil {
		job.Logf("%v", err)
		r.summary.Add("- :x: could not fetch the PR head")
		return r.finish("failure", "Could not fetch the PR")
	}
	if fetched != r.HeadSHA {
		r.summary.Add("- superseded by %s", fetched)
		return r.finish("skipped", "Superseded by a newer commit")
	}
	if err := co.CheckoutFetched(ctx); err != nil {
		job.Logf("%v", err)
		return r.finish("failure", "Could not check out the PR")
	}
	defer os.RemoveAll(repo)
	r.repo = repo
	r.setupValidation(ctx, co, files)

	// One import of the preview at a time, across the Jobs of its commits.
	r.lock = &studyimport.Lock{C: r.ch, DB: r.Raw, Table: HubLockTable, Owner: r.Owner,
		Wait: r.LockWait, Stale: r.LockStale, Poll: r.LockPoll, Heartbeat: r.LockHeartbeat, Logf: job.Logf}
	if err := r.lock.Acquire(ctx); err != nil {
		job.Logf("%v", err)
		r.summary.Add("- :x: could not take the preview's import lock (see logs)")
		return r.finish("failure", "Could not take the import lock")
	}
	r.unlock = func() {
		// Only a complete import is recorded: a recreated Job retries a
		// partial one.
		if r.complete && r.lock.Held() {
			if _, err := r.ch.ExecuteServerwide(fmt.Sprintf("INSERT INTO %s SELECT %d, '%s', '%s', 'success', now()",
				r.importLog(), r.PR, ch.SQLLit(r.HeadSHA), ch.SQLLit(mode))); err != nil {
				job.Logf("WARN: could not record the import: %v", err)
			}
		}
		if err := r.lock.Release(); err != nil {
			job.Logf("%v", err)
		}
	}
	defer r.releaseLock()
	// With the lock held, no other Job is importing into the preview.
	lastMode, err := r.resetForMode(mode)
	if err != nil {
		job.Logf("%v", err)
		r.summary.Add("- :x: could not prepare the preview's databases (see logs)")
		return r.finish("failure", "Could not prepare the preview")
	}
	// A newer commit may have been pushed while this Job waited.
	if latest, err := gh.PR(ctx, DatahubRepo, r.PR); err == nil && latest.Head.SHA != "" && latest.Head.SHA != r.HeadSHA {
		r.summary.Add("- superseded by %s", latest.Head.SHA)
		return r.finish("skipped", "Superseded by a newer commit")
	}
	// The first import in pr-studies-plus-hub mode starts from a copy of the hub; later
	// commits import their studies on top of it.
	if mode == ModePRStudiesPlusHub && lastMode != ModePRStudiesPlusHub {
		r.status.Progress(ctx, "Copying hub.cbioportal.org's studies...", r.summary.String())
		if err := r.copyHub(ctx); err != nil {
			job.Logf("%v", err)
			r.summary.Add("- :x: could not copy hub.cbioportal.org's studies (see logs)")
			return r.finish("failure", "Could not copy the hub")
		}
	}

	dirs := make([]string, len(studies))
	for i, s := range studies {
		dirs[i] = filepath.Join(repo, s)
	}
	res, err := studyimport.Run(studyimport.Options{
		URL: job.ClickHouseURL(), DB: r.DB, RawDB: r.Raw, RefDB: r.Ref,
		ProductionRules: true,
		Seed:            datahub.NewestSeed(repo),
		GenePanels:      filepath.Join(repo, datahub.GenePanelsDir), ReloadPanels: panelsChanged,
		Prepare: func(dir string) error {
			if _, err := co.PullLFS(ctx, rel(repo, dir)); err != nil {
				return err
			}
			r.validate(ctx, rel(repo, dir), dir)
			return nil
		},
		// A study still being validated is deleted when its validation
		// ends.
		Done: r.studyDone,
		Progress: func(st studyimport.StudyResult) {
			if st.Status != studyimport.Failed {
				return
			}
			r.failed = append(r.failed, st)
			r.status.Progress(ctx, fmt.Sprintf("Importing... (%d of %d studies, %d failed)", len(r.failed), r.studies, len(r.failed)), r.progressSummary())
		},
		Logf: job.Logf,
	}, dirs)
	if err != nil {
		job.Logf("%v", err)
		r.summary.Add("- :x: loading the reference data failed")
		return r.finish("failure", "Loading the reference data failed")
	}
	return r.conclude(res, panelsChanged)
}

// conclude ends an import: it releases the import lock first, then waits
// for the validations still running and reports both.
func (r *run) conclude(res *studyimport.Result, panelsChanged bool) error {
	r.ok, r.fails = Tally(res, panelsChanged)
	conclusion, title := Conclusion(r.ok, r.fails)
	r.complete = conclusion == "success"
	r.status.DeploymentConclusion = conclusion
	r.releaseLock()
	r.addFailed()
	r.addResults(res, r.repo, panelsChanged)
	return r.finish(conclusion, title)
}

// releaseLock records a complete import and releases the import lock, if
// held.
func (r *run) releaseLock() {
	if r.unlock != nil {
		r.unlock()
		r.unlock = nil
	}
}

// progressSummary is the summary so far with the studies that failed.
func (r *run) progressSummary() string {
	var s job.Summary
	for _, st := range r.failed {
		s.Add("%s", r.importLine(r.repo, st))
	}
	return r.summary.String() + s.String()
}

// addFailed adds the summary lines of the studies that failed to stage.
func (r *run) addFailed() {
	for _, st := range r.failed {
		r.summary.Add("%s", r.importLine(r.repo, st))
	}
	r.failed = nil
}

// setupValidation writes the portal information the validator reads, from
// the hub's API and the gene panel files the pull request changes (files).
// Without them the studies are imported unvalidated.
func (r *run) setupValidation(ctx context.Context, co *datahub.Checkout, files []string) {
	if r.Validator == "" {
		return
	}
	useGo := r.Validator == GoValidatorSetting
	if useGo {
		if _, err := exec.LookPath(r.Importer); err != nil {
			job.Logf("not validating: %v", err)
			r.summary.Add("- :heavy_minus_sign: studies not validated: the Go validator (%s) is not installed", r.Importer)
			return
		}
	} else if _, err := os.Stat(r.Validator); err != nil {
		job.Logf("not validating: %v", err)
		r.summary.Add("- :heavy_minus_sign: studies not validated: validateData.py is not installed")
		return
	}
	info := filepath.Join(r.Workdir, "portal-info")
	var panels []string
	for _, f := range files {
		if strings.HasPrefix(f, datahub.GenePanelsDir+"/") {
			panels = append(panels, filepath.Join(co.Dir, f))
		}
	}
	if len(panels) > 0 {
		if _, err := co.PullLFS(ctx, datahub.GenePanelsDir); err != nil {
			job.Logf("not validating: %v", err)
			r.summary.Add("- :heavy_minus_sign: studies not validated: could not download the gene panels (see logs)")
			return
		}
	}
	job.Logf("reading the portal information for validation from %s", r.HubAPI)
	if err := WritePortalInfo(ctx, &http.Client{Timeout: 5 * time.Minute}, r.HubAPI, info, panels); err != nil {
		job.Logf("not validating: %v", err)
		r.summary.Add("- :heavy_minus_sign: studies not validated: could not read the hub's portal information (see logs)")
		return
	}
	r.setValidators(info)
	r.validations = map[string]Validation{}
	r.vstatus = &github.Status{C: r.gh, Repo: DatahubRepo, SHA: r.HeadSHA, CheckName: ValidationCheck, LogURL: r.LogURL, Logf: job.Logf}
	r.vstatus.Start(ctx, "Validating studies...", fmt.Sprintf("%s Each study is checked as it is imported. [Logs](%s)", r.validatedBy, r.LogURL), "")
}

// setValidators picks the validator, and with the Go validator the
// validateData.py to compare it with, for the portal information in info.
func (r *run) setValidators(info string) {
	if r.Validator != GoValidatorSetting {
		r.validator = PythonValidator(r.Python, r.Validator, info, r.ValidateTimeout, job.Logf)
		r.validatedBy = "Validated with cbioportal-core's validateData.py."
		return
	}
	r.validator = GoValidator(r.Importer, info, r.ValidateTimeout, job.Logf)
	r.validatedBy = fmt.Sprintf("Validated with the Go validator (%s).", validate.Matches())
	if !r.Compare {
		return
	}
	if _, err := os.Stat(r.PythonValidator); err != nil {
		job.Logf("not comparing with validateData.py: %v", err)
		return
	}
	r.compare = PythonValidator(r.Python, r.PythonValidator, info, r.CompareTimeout, job.Logf)
	r.compare.Quiet = true
}

// ValidationCheck is the name of the validation's Check Run.
const ValidationCheck = "Hub preview validation"

// runningValidation is a study's validation in the background, and its
// comparison run. Its directory is deleted once the validation, the
// comparison and the study's import are done with it.
type runningValidation struct {
	name, dir string
	done      chan Validation
	compared  chan Validation // nil without a comparison
	result    Validation      // the validation's, once collected
	users     atomic.Int32
}

func (v *runningValidation) release() {
	if v.users.Add(-1) == 0 {
		os.RemoveAll(v.dir)
	}
}

// validate starts validating a study as it is staged; waitValidations
// collects the results. Validation never holds up or stops the import.
// Prepare also runs for the gene panels, which are not a study.
func (r *run) validate(ctx context.Context, name, dir string) {
	if r.validator == nil {
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "meta_study.txt")); err != nil {
		return
	}
	v := &runningValidation{name: name, dir: dir, done: make(chan Validation, 1)}
	v.users.Store(2)
	if r.compare != nil {
		v.compared = make(chan Validation, 1)
		v.users.Add(1)
	}
	r.byDirMu.Lock()
	defer r.byDirMu.Unlock()
	if r.byDir == nil {
		r.byDir = map[string]*runningValidation{}
	}
	r.byDir[dir] = v
	r.running = append(r.running, v)
	go func() {
		res := r.validator.Validate(ctx, dir)
		v.release()
		v.done <- res
	}()
	if v.compared != nil {
		go func() {
			res := r.compare.Validate(ctx, dir)
			v.release()
			v.compared <- res
		}()
	}
}

// studyDone is the import's end with a study directory: it is deleted, or
// left to its validation to delete.
func (r *run) studyDone(dir string) {
	r.byDirMu.Lock()
	v, ok := r.byDir[dir]
	delete(r.byDir, dir)
	r.byDirMu.Unlock()
	if ok {
		v.release()
		return
	}
	os.RemoveAll(dir)
}

// waitValidations waits for the running validations (each bounded by
// ValidateTimeout) and collects their results.
func (r *run) waitValidations() {
	for _, v := range r.running {
		v.result = <-v.done
		r.validations[v.name] = v.result
		r.order = append(r.order, v.name)
		if v.compared != nil {
			r.comparing = append(r.comparing, v)
		}
	}
	r.running = nil
}

// logComparisons waits for the comparison runs (each bounded by
// CompareTimeout) and logs, per study, whether validateData.py agrees with
// the Go validator, with the lines only one of them printed.
func (r *run) logComparisons() {
	for _, v := range r.comparing {
		verdict, goOnly, pythonOnly := Compare(v.result, <-v.compared)
		job.Logf("compare %s: %s", v.name, verdict)
		logLines("  go only: ", goOnly)
		logLines("  python only: ", pythonOnly)
	}
	r.comparing = nil
}

// maxCompareLines caps the differing lines logged per study and side.
const maxCompareLines = 200

func logLines(prefix string, lines []string) {
	for i, l := range lines {
		if i == maxCompareLines {
			job.Logf("%s... %d more", prefix, len(lines)-i)
			return
		}
		job.Logf("%s%s", prefix, l)
	}
}

// finishValidation waits for the validations and completes their Check
// Run, if one was started. A study's files are deleted once its validation
// ends.
func (r *run) finishValidation() {
	if len(r.running) > 0 {
		job.Logf("waiting for %d validation(s)", len(r.running))
	}
	r.waitValidations()
	if r.vstatus != nil {
		conclusion, title, summary := ValidationResult(r.order, r.validations)
		r.vstatus.Text = ValidationText(r.order, r.validations, r.LogURL)
		r.vstatus.Finish(r.ctx, conclusion, title, fmt.Sprintf("%s\n\n%s\n[Import logs](%s)", r.validatedBy, summary, r.LogURL), r.LogURL, "")
	}
	r.logComparisons()
}

// ValidationResult is the validation Check Run's conclusion, title and
// summary for the validated study directories (studies, in order). The
// check fails when a study has validation errors, and is neutral when no
// study could be validated or a validation could not run.
func ValidationResult(studies []string, results map[string]Validation) (conclusion, title, summary string) {
	var s job.Summary
	invalid, notRun := 0, 0
	for _, name := range studies {
		v := results[name]
		switch {
		case v.Err != nil:
			notRun++
		case v.Failed():
			invalid++
		}
		s.Add("- `%s`: %s", name, v.Note())
	}
	switch {
	case len(studies) == 0:
		return "neutral", "No study validated", "No study was validated: the import stopped before any study was staged.\n"
	case invalid > 0:
		conclusion, title = "failure", fmt.Sprintf("%d of %d with validation errors", invalid, len(studies))
	case notRun > 0:
		conclusion, title = "neutral", fmt.Sprintf("%d of %d not validated", notRun, len(studies))
	default:
		conclusion, title = "success", fmt.Sprintf("%d of %d valid", len(studies), len(studies))
	}
	return conclusion, title, s.String()
}

// Plan returns the study directories of a pull request's changed files,
// narrowed to only when it is set, the studies of only the pull request
// does not change, and whether it changes the shared gene panels.
func Plan(files []string, only []string) (studies, unchanged []string, panels bool) {
	studies = datahub.StudyDirs(files)
	if len(only) > 0 {
		for _, s := range only {
			if !slices.Contains(studies, s) {
				unchanged = append(unchanged, s)
			}
		}
		studies = job.Intersect(studies, only)
	}
	return studies, unchanged, datahub.TouchesGenePanels(files)
}

// importLine is the import part of a study's summary line.
func (r *run) importLine(repo string, st studyimport.StudyResult) string {
	switch st.Status {
	case studyimport.Imported:
		return fmt.Sprintf("- :white_check_mark: [%[1]s](%[2]s/study/summary?id=%[1]s) (%[3]ds)", st.StudyID, r.Base, int(st.Duration/time.Second))
	case studyimport.Skipped:
		return fmt.Sprintf("- :heavy_minus_sign: `%s` — no meta_study.txt in the PR, skipped", rel(repo, st.Dir))
	case studyimport.Removed:
		return fmt.Sprintf("- :x: `%s` — building the preview failed (see logs); removed from the preview", st.StudyID)
	}
	return fmt.Sprintf("- :x: `%s` — import failed (see logs); removed from the preview", st.StudyID)
}

// addResults adds the summary lines after the transform: the gene panels,
// then the studies that were not reported as they failed.
func (r *run) addResults(res *studyimport.Result, repo string, panelsChanged bool) {
	if res.PanelsErr != nil {
		r.summary.Add("- :x: loading the reference gene panels failed")
	} else if panelsChanged && res.PanelsLoaded {
		r.summary.Add("- :white_check_mark: reference gene panels")
	}
	for _, st := range res.Studies {
		if st.Status == studyimport.Failed {
			continue // reported with addFailed
		}
		r.summary.Add("%s", r.importLine(repo, st))
	}
	if res.RebuildErr != nil {
		job.Logf("the rebuild failed too; the preview keeps serving its previous build")
	}
}

// Tally counts the imported and failed items of an import: the studies,
// and the gene panels when they were (re)loaded.
func Tally(res *studyimport.Result, panelsChanged bool) (ok, failed int) {
	if res.PanelsErr != nil {
		failed++
	} else if panelsChanged && res.PanelsLoaded {
		ok++
	}
	for _, st := range res.Studies {
		switch st.Status {
		case studyimport.Imported:
			ok++
		case studyimport.Failed, studyimport.Removed:
			failed++
		}
	}
	return ok, failed
}

// Conclusion is the Check Run conclusion and title for the counts of
// imported and failed items.
func Conclusion(ok, failed int) (string, string) {
	total := ok + failed
	switch {
	case failed == 0 && ok > 0:
		return "success", fmt.Sprintf("Imported %d of %d", ok, total)
	case ok > 0:
		return "neutral", fmt.Sprintf("Imported %d of %d", ok, total)
	case failed == 0:
		return "neutral", "Nothing imported"
	}
	return "failure", fmt.Sprintf("Imported 0 of %d", total)
}

// finish records a complete import, releases the lock, and posts the final
// Check Run and Deployment status. Then it waits for the validations and
// completes their Check Run.
func (r *run) finish(conclusion, title string) error {
	r.releaseLock()
	r.addFailed()
	firstOK := FirstStudyLink(r.summary.String())
	details := r.LogURL
	if conclusion == "success" && firstOK != "" {
		details = firstOK
	}
	if r.vstatus != nil {
		r.summary.Add("\nThe %s check shows each study's validation.", ValidationCheck)
	}
	r.summary.Add("\n[Import logs](%s)", r.LogURL)
	job.Logf("result: %s: %s", conclusion, title)
	fmt.Fprint(os.Stderr, r.summary.String())
	env := firstOK
	if env == "" {
		env = r.Base + "/"
	}
	r.status.Finish(r.ctx, conclusion, title, r.summary.String(), details, env)
	r.finishValidation()
	if conclusion == "failure" && !r.complete {
		return ErrFailed
	}
	return nil
}

// FirstStudyLink is the link of the first imported study in a summary.
func FirstStudyLink(summary string) string {
	for line := range strings.SplitSeq(summary, "\n") {
		if !strings.Contains(line, ":white_check_mark:") {
			continue
		}
		if i := strings.Index(line, "https://"); i >= 0 {
			link := line[i:]
			if j := strings.IndexByte(link, ')'); j >= 0 {
				link = link[:j]
			}
			return link
		}
		return ""
	}
	return ""
}

func rel(base, path string) string {
	if r, err := filepath.Rel(base, path); err == nil {
		return r
	}
	return path
}
