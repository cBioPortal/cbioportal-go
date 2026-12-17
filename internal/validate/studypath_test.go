package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStudyPathStaysInStudy(t *testing.T) {
	root := t.TempDir()
	study := filepath.Join(root, "study")
	if err := os.MkdirAll(study, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := studyPath(study, "data.txt"); got != filepath.Join(study, "data.txt") {
		t.Errorf("studyPath(data.txt) = %q", got)
	}
	for _, name := range []string{"../secret.txt", filepath.Join(root, "secret.txt")} {
		got := studyPath(study, name)
		if _, err := os.Open(got); err == nil {
			t.Errorf("studyPath(%q) = %q opens", name, got)
		}
		if !strings.HasPrefix(got, study) {
			t.Errorf("studyPath(%q) = %q leaves the study", name, got)
		}
	}
}
