package hub

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestValidateStudy(t *testing.T) {
	testdata := filepath.Join("..", "..", "..", "..", "internal", "validate", "testdata")
	info := filepath.Join(testdata, "portal-info")
	reports := t.TempDir()

	res := ValidateStudy(filepath.Join(testdata, "valid_study"), info, filepath.Join(reports, "public", "valid_study"))
	if res.Err != nil || res.Failed() {
		t.Fatalf("valid_study: %+v", res)
	}
	out, err := os.ReadFile(filepath.Join(reports, "public", "valid_study.txt"))
	if err != nil || !strings.HasPrefix(string(out), ValidatorVersion()+"\n") {
		t.Errorf("text report: %v, starts %.80q", err, out)
	}
	if html, err := os.ReadFile(filepath.Join(reports, "public", "valid_study.html")); err != nil || !strings.Contains(string(html), "<html") {
		t.Errorf("HTML report: %v", err)
	}

	res = ValidateStudy(filepath.Join(testdata, "broken_meta"), info, filepath.Join(reports, "public", "broken_meta"))
	if res.Err != nil || !res.Failed() || len(res.Errors) == 0 || res.Exit != 1 {
		t.Errorf("broken_meta: exit %d, %d errors, %v", res.Exit, len(res.Errors), res.Err)
	}

	if res := ValidateStudy(filepath.Join(testdata, "no_such_study"), info, filepath.Join(reports, "x")); res.Err == nil {
		t.Error("a missing study was validated")
	}
}

func TestWeeklySummary(t *testing.T) {
	results := []StudyResult{
		{"public/a", Validation{}},
		{"public/b", Validation{Exit: 3, Warnings: []string{"WARNING: w"}}},
		{"public/c", Validation{Exit: 1, Errors: []string{"ERROR: x.txt: line 2: bad ```value```"}, Warnings: []string{"WARNING: w"}}},
		{"crdc/gdc/d", Validation{Err: errors.New("downloading its files: LFS objects not found: x\nmore")}},
		{}, // not reached: the job was stopped
	}
	conclusion, title, summary := WeeklySummary(results, "v1", "abc")
	if conclusion != "failure" || title != "1 of 4 studies with errors" {
		t.Errorf("%s %q", conclusion, title)
	}
	for _, want := range []string{
		"Validated 4 studies of datahub at abc with `v1`.",
		"- :white_check_mark: 2 valid, 1 of them with warnings only",
		"- :x: 1 with errors",
		"- :warning: 1 not validated",
		"- :x: `public/c`: 1 error, 1 warning",
		"- :warning: `crdc/gdc/d`: not validated (downloading its files: LFS objects not found: x)",
	} {
		if !strings.Contains(summary, want+"\n") {
			t.Errorf("summary lacks %q:\n%s", want, summary)
		}
	}
	text := WeeklyText(results, "/data/reports/x")
	if want := "### `public/c`: 1 error, 1 warning\n\n```\nERROR: x.txt: line 2: bad '''value'''\n```\n\n"; text != want {
		t.Errorf("text %q, want %q", text, want)
	}

	if c, title, _ := WeeklySummary(results[:2], "v1", "abc"); c != "success" || title != "2 studies valid" {
		t.Errorf("all valid: %s %q", c, title)
	}
	if c, title, _ := WeeklySummary(append(results[:2:2], results[3]), "v1", "abc"); c != "neutral" || title != "1 of 3 studies not validated" {
		t.Errorf("one not validated: %s %q", c, title)
	}
}

func TestPruneReports(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"2026-11-08", "2026-11-15", "2026-11-22", "2026-11-29"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	pruneReports(dir, 2)
	entries, _ := os.ReadDir(dir)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if want := []string{"2026-11-22", "2026-11-29"}; !slices.Equal(got, want) {
		t.Errorf("kept %q, want %q", got, want)
	}
}
