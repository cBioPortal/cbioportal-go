package hub

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cbioportal/cbioportal-go/internal/buildinfo"
	"github.com/cbioportal/cbioportal-go/internal/cli"
	"github.com/cbioportal/cbioportal-go/internal/datahub"
	"github.com/cbioportal/cbioportal-go/internal/validate"
	"github.com/cbioportal/cbioportal-go/ops/cbioportal.org/internal/github"
	"github.com/cbioportal/cbioportal-go/ops/cbioportal.org/internal/job"
)

// The weekly validation checks every study on datahub's master branch with
// the Go validator, with the same inputs as datahub's own pull request
// check: the study's files and .circleci/portalinfo. It keeps its checkout's
// LFS objects in a cache on a persistent volume, so each week downloads
// only the files that changed.

// WeeklyCheck is the name of the weekly validation's Check Run.
const WeeklyCheck = "Weekly study validation"

// PortalInfoDir is where datahub keeps the portal information its
// validations use.
const PortalInfoDir = ".circleci/portalinfo"

// WeeklySettings configures ValidateAll.
type WeeklySettings struct {
	// Workdir holds the checkout (datahub), the LFS object cache
	// (lfs-objects) and the reports (reports/<date>).
	Workdir     string
	Branch      string // datahub's branch to validate
	Git         string
	LFSURL      string
	Concurrency int // studies validated at the same time
	KeepReports int // report folders kept, newest first
	LogURL      string
}

// WeeklySettingsFromEnv reads the weekly validation's settings.
func WeeklySettingsFromEnv() (*WeeklySettings, error) {
	s := &WeeklySettings{
		Workdir: cli.EnvOr("WORKDIR", "/data"),
		Branch:  cli.EnvOr("DATAHUB_BRANCH", "master"),
		Git:     datahub.GitURL(),
		LFSURL:  datahub.LFSURL(),
		LogURL:  os.Getenv("LOG_URL"),
	}
	var err error
	if s.Concurrency, err = job.EnvInt("VALIDATE_CONCURRENCY", 2); err != nil {
		return nil, err
	}
	if s.KeepReports, err = job.EnvInt("KEEP_REPORTS", 4); err != nil {
		return nil, err
	}
	s.Concurrency = max(s.Concurrency, 1)
	s.KeepReports = max(s.KeepReports, 1)
	return s, nil
}

// StudyResult is one study's weekly validation.
type StudyResult struct {
	Study string // public/<study> or crdc/gdc/<study>
	Validation
}

// ValidateAll checks out datahub's branch, validates every study and reports
// the result as a Check Run on the commit. Studies with errors do not make
// it fail: the Check Run carries them. It fails only when it cannot do its
// job, such as when the checkout fails.
func ValidateAll(ctx context.Context, st *WeeklySettings, gh *github.Client) error {
	version := ValidatorVersion()
	job.Logf("%s", version)
	co := &datahub.Checkout{
		Dir: filepath.Join(st.Workdir, "datahub"), Git: st.Git, LFSURL: st.LFSURL,
		ObjectCache: filepath.Join(st.Workdir, "lfs-objects"), Logf: job.Logf,
	}
	sha, err := co.Fetch(ctx, st.Branch, []string{"public", "crdc/gdc", PortalInfoDir})
	if err != nil {
		return err
	}
	job.Logf("datahub %s at %s", st.Branch, sha)
	status := &github.Status{C: gh, Repo: DatahubRepo, SHA: sha, CheckName: WeeklyCheck, LogURL: st.LogURL, Logf: job.Logf}
	status.Start(ctx, "Validating every study...", fmt.Sprintf("`%s`", version), "")
	fail := func(err error) error {
		status.Finish(ctx, "failure", "The weekly validation could not run", fmt.Sprintf("`%s`\n\n%v\n", version, err), st.LogURL, "")
		return err
	}
	if err := co.CheckoutFetched(ctx); err != nil {
		return fail(err)
	}
	files, err := co.Files(ctx, "HEAD")
	if err != nil {
		return fail(err)
	}
	studies := datahub.StudyDirsWithMeta(files)
	job.Logf("%d studies", len(studies))

	reports := filepath.Join(st.Workdir, "reports", time.Now().UTC().Format("2006-01-02"))
	if err := os.MkdirAll(reports, 0o755); err != nil {
		return fail(err)
	}
	info := filepath.Join(co.Dir, PortalInfoDir)
	results := make([]StudyResult, len(studies))
	var wg sync.WaitGroup
	sem := make(chan struct{}, st.Concurrency)
	for i, study := range studies {
		if ctx.Err() != nil {
			break
		}
		// Downloads run one study at a time, ahead of the validations.
		if _, err := co.PullLFS(ctx, study); err != nil {
			results[i] = StudyResult{study, Validation{Err: fmt.Errorf("downloading its files: %w", err)}}
			job.Logf("%s: not validated: %v", study, results[i].Err)
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			res := ValidateStudy(filepath.Join(co.Dir, study), info, filepath.Join(reports, study))
			results[i] = StudyResult{study, res}
			LogStudy(study, res)
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if removed, freed, err := co.PruneObjectCache(); err != nil {
		job.Logf("WARN: pruning the LFS object cache: %v", err)
	} else if removed > 0 {
		job.Logf("removed %d LFS objects (%.1f GB) no longer in datahub", removed, float64(freed)/1e9)
	}
	pruneReports(filepath.Dir(reports), st.KeepReports)

	conclusion, title, summary := WeeklySummary(results, version, sha)
	job.Logf("result: %s: %s", conclusion, title)
	fmt.Fprint(os.Stderr, summary)
	status.Text = WeeklyText(results, reports)
	status.Finish(ctx, conclusion, title, summary, st.LogURL, "")
	return nil
}

// ValidatorVersion is the first line of every report: the build and the
// validateData.py commit the validator matches.
func ValidatorVersion() string {
	return buildinfo.String("cbioportal-ops") + "; validate " + validate.Matches()
}

// ValidateStudy validates one study directory against the portal
// information in info and writes its reports to report+".txt" and
// report+".html".
func ValidateStudy(dir, info, report string) (res Validation) {
	defer func() {
		if r := recover(); r != nil {
			res = Validation{Err: fmt.Errorf("the validator crashed: %v\n%s", r, debug.Stack())}
		}
	}()
	portal, err := validate.LoadPortalInfo(info)
	if err != nil {
		return Validation{Err: err}
	}
	if err := os.MkdirAll(filepath.Dir(report), 0o755); err != nil {
		return Validation{Err: err}
	}
	html, err := os.Create(report + ".html")
	if err != nil {
		return Validation{Err: err}
	}
	defer html.Close()
	var out bytes.Buffer
	fmt.Fprintf(&out, "%s\n", ValidatorVersion())
	exit, verr := validate.Study(validate.Options{StudyDir: dir, Portal: portal, HTML: html}, &out)
	if err := os.WriteFile(report+".txt", out.Bytes(), 0o644); err != nil && verr == nil {
		verr = err
	}
	res = ParseValidation(out.String())
	res.Exit = exit
	if verr != nil {
		res.Err = verr
	}
	return res
}

// LogStudy logs a study's result line and its errors and warnings.
func LogStudy(study string, res Validation) {
	if res.Err != nil {
		job.Logf("%s: not validated: %v", study, res.Err)
		return
	}
	if len(res.Errors)+len(res.Warnings) == 0 {
		job.Logf("%s: valid", study)
		return
	}
	job.Logf("%s: %s", study, counts(len(res.Errors), len(res.Warnings)))
	for _, l := range append(append([]string{}, res.Errors...), res.Warnings...) {
		job.Logf("  %s", l)
	}
}

// WeeklySummary is the Check Run's conclusion, title and summary: the
// counts, then one line per study with errors or not validated.
func WeeklySummary(results []StudyResult, version, sha string) (conclusion, title, summary string) {
	var valid, warned, invalid, notRun int
	var lines []string
	for _, r := range results {
		switch {
		case r.Study == "":
			continue
		case r.Err != nil:
			notRun++
			lines = append(lines, fmt.Sprintf("- :warning: `%s`: not validated (%s)", r.Study, firstLine(r.Err.Error())))
		case r.Failed():
			invalid++
			lines = append(lines, fmt.Sprintf("- :x: `%s`: %s", r.Study, counts(len(r.Errors), len(r.Warnings))))
		case len(r.Warnings) > 0:
			warned++
		default:
			valid++
		}
	}
	total := valid + warned + invalid + notRun
	var b strings.Builder
	fmt.Fprintf(&b, "Validated %d studies of datahub at %s with `%s`.\n\n", total, sha, version)
	fmt.Fprintf(&b, "- :white_check_mark: %d valid, %d of them with warnings only\n", valid+warned, warned)
	fmt.Fprintf(&b, "- :x: %d with errors\n", invalid)
	if notRun > 0 {
		fmt.Fprintf(&b, "- :warning: %d not validated\n", notRun)
	}
	if len(lines) > 0 {
		b.WriteString("\n")
		for _, l := range lines {
			b.WriteString(l + "\n")
		}
	}
	summary = b.String()
	if len(summary) > maxCheckText {
		summary = summary[:strings.LastIndexByte(summary[:maxCheckText], '\n')+1] + "… cut short; the job's log lists every study.\n"
	}
	switch {
	case invalid > 0:
		return "failure", fmt.Sprintf("%d of %d studies with errors", invalid, total), summary
	case notRun > 0:
		return "neutral", fmt.Sprintf("%d of %d studies not validated", notRun, total), summary
	}
	return "success", fmt.Sprintf("%d studies valid", total), summary
}

// WeeklyText is the Check Run's details: each study's errors, cut to fit.
func WeeklyText(results []StudyResult, reports string) string {
	var b strings.Builder
	for _, r := range results {
		if r.Err != nil || !r.Failed() {
			continue
		}
		fmt.Fprintf(&b, "### `%s`: %s\n\n```\n", r.Study, counts(len(r.Errors), len(r.Warnings)))
		for _, l := range r.Errors {
			b.WriteString(strings.ReplaceAll(l, "```", "'''") + "\n")
		}
		b.WriteString("```\n\n")
	}
	text := b.String()
	if len(text) <= maxCheckText {
		return text
	}
	cut := strings.LastIndexByte(text[:maxCheckText], '\n')
	return text[:cut+1] + fmt.Sprintf("```\n\n… cut short; the reports in %s on the job's volume, and the job's log, have every message.\n", reports)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// pruneReports keeps the newest keep report folders (named by date) in dir.
func pruneReports(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	for _, n := range names[:max(len(names)-keep, 0)] {
		if err := os.RemoveAll(filepath.Join(dir, n)); err != nil {
			job.Logf("WARN: removing old reports %s: %v", n, err)
		}
	}
}
