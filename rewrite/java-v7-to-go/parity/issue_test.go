package parity

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH puts a gh on PATH that logs its arguments and answers
// "issue view" with the given state. It returns the log's path.
func fakeGH(t *testing.T, state string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\n" +
		"case \"$1 $2\" in\n" +
		"  \"issue view\") echo " + state + " ;;\n" +
		"  \"issue comment\") echo https://github.com/o/r/issues/9#issuecomment-1 ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func runTrackIssue(t *testing.T, state string, streak int) string {
	t.Helper()
	log := fakeGH(t, state)
	o := runOptions{issueRepo: "o/r", issue: "9", state: t.TempDir(), stdout: io.Discard, stderr: io.Discard}
	run := t.TempDir()
	if err := trackIssue(o, run, "report", "2026-10-08", Counts{}, nil, streak); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(log)
	return string(calls)
}

// An issue given with --issue is reopened when a night breaks the streak,
// and closed again at the goal, like the issue found by its label.
func TestExplicitIssueReopensAndCloses(t *testing.T) {
	if calls := runTrackIssue(t, "CLOSED", 0); !strings.Contains(calls, "issue reopen 9 -R o/r") {
		t.Errorf("a closed issue is not reopened on an unclean night:\n%s", calls)
	}
	if calls := runTrackIssue(t, "OPEN", goal); !strings.Contains(calls, "issue close 9 -R o/r") {
		t.Errorf("an open issue is not closed at the goal:\n%s", calls)
	}
	calls := runTrackIssue(t, "CLOSED", goal)
	if strings.Contains(calls, "issue close") || strings.Contains(calls, "issue reopen") {
		t.Errorf("a closed issue at the goal is changed again:\n%s", calls)
	}
}
