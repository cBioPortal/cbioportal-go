package validatorparity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/validate"
)

func TestCompare(t *testing.T) {
	py := strings.Join([]string{
		"INFO: meta_study.txt: Validation of meta file complete",
		"WARNING: data_cna.txt: line 3: Gene symbol not known; value encountered: 'X'",
		"ERROR: data_mutations.txt: line 5: Bad mutation",
		"ERROR: -: Clinical attribute is defined both as sample-level and as patient-level; values encountered: ['B', 'A']",
		"ERROR: data_cna.txt: line 9: Only Python",
		"",
	}, "\n")
	gov := strings.Join([]string{
		"WARNING: data_cna.txt: line 3: Gene symbol not known; value encountered: 'X'",
		"INFO: data_mutations.txt: Not checked: the Go validator does not check meta_mutations_extended files yet",
		"ERROR: -: Clinical attribute is defined both as sample-level and as patient-level; values encountered: ['A', 'B']",
		"WARNING: data_cna.txt: line 4: Only go",
		"",
	}, "\n")
	d := Compare(py, gov)
	if strings.Join(d.OnlyPython, "|") != "ERROR: data_cna.txt: line 9: Only Python" {
		t.Errorf("only Python: %q", d.OnlyPython)
	}
	if strings.Join(d.OnlyGo, "|") != "WARNING: data_cna.txt: line 4: Only go" {
		t.Errorf("only go: %q", d.OnlyGo)
	}
	if strings.Join(d.NotChecked, "|") != "data_mutations.txt" {
		t.Errorf("not checked: %q", d.NotChecked)
	}
}

func TestCheckRef(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "scripts", "importer", "validateData.py")
	if err := checkRef(script); err == nil {
		t.Error("no REF file: want an error")
	}
	ref := filepath.Join(dir, "REF")
	os.WriteFile(ref, []byte("0123456\n"), 0o644)
	if err := checkRef(script); err == nil || !strings.Contains(err.Error(), "0123456") {
		t.Errorf("other commit: %v", err)
	}
	os.WriteFile(ref, []byte(validate.CoreRef+"\n"), 0o644)
	if err := checkRef(script); err != nil {
		t.Errorf("same commit: %v", err)
	}
}

func TestNormalizeCutShortSetValues(t *testing.T) {
	a := normalize(" Missing clinical data for a patient associated with samples; values encountered: ['P1', 'P2', 'P3', '(2 more)']")
	b := normalize(" Missing clinical data for a patient associated with samples; values encountered: ['P5', 'P4', 'P1', '(2 more)']")
	if a != b || !strings.HasSuffix(a, "; 5 values") {
		t.Errorf("%q != %q", a, b)
	}
}
