package parser

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestYAMLSelfReferenceIsAnError(t *testing.T) {
	for _, src := range []string{
		"a: &a [*a]\n",
		"a: &a\n  b: *a\n",
		"- &x [*x]\n",
	} {
		if _, err := ParseYAML(src); err == nil {
			t.Errorf("ParseYAML(%q) succeeded, want an error", src)
		}
	}
}

func TestYAMLSharedAliasIsFine(t *testing.T) {
	got := yamlJSON(t, "base: &b {x: 1}\nuse1: *b\nuse2: *b\n")
	want := `{"base":{"x":1},"use1":{"x":1},"use2":{"x":1}}`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestYAMLExponentialAliasesAreAnError(t *testing.T) {
	var b strings.Builder
	b.WriteString("l0: &l0 [a, a, a, a, a, a, a, a, a, a]\n")
	prev := "l0"
	for i := 1; i <= 8; i++ {
		cur := "l" + string(rune('0'+i))
		b.WriteString(cur + ": &" + cur + " [")
		b.WriteString(strings.TrimSuffix(strings.Repeat("*"+prev+", ", 10), ", "))
		b.WriteString("]\n")
		prev = cur
	}
	if _, err := ParseYAML(b.String()); err == nil {
		t.Fatal("billion-laughs document parsed, want an error")
	}
}

func TestConfinedPath(t *testing.T) {
	root := t.TempDir()
	study := filepath.Join(root, "study")
	outside := filepath.Join(root, "outside")
	for _, d := range []string{study, outside, filepath.Join(study, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(study, "data.txt"), filepath.Join(study, "sub", "d.txt"), filepath.Join(outside, "secret.txt")} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(study, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(study, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(study, "data.txt"), filepath.Join(study, "inner.txt")); err != nil {
		t.Fatal(err)
	}

	ok := []string{"data.txt", "sub/d.txt", "./data.txt", "sub/../data.txt", "inner.txt", "missing.txt"}
	for _, name := range ok {
		if _, err := ConfinedPath(study, name); err != nil {
			t.Errorf("ConfinedPath(%q) = %v, want ok", name, err)
		}
	}
	bad := []string{"", "../outside/secret.txt", "sub/../../outside/secret.txt", filepath.Join(outside, "secret.txt"),
		"/etc/passwd", "link.txt", "linkdir/secret.txt", "..", `\windows`}
	for _, name := range bad {
		if p, err := ConfinedPath(study, name); err == nil {
			t.Errorf("ConfinedPath(%q) = %q, want an error", name, p)
		}
	}
}

func TestLoadStudySkipsDataFileOutsideStudy(t *testing.T) {
	root := t.TempDir()
	study := filepath.Join(root, "study")
	if err := os.MkdirAll(study, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("PATIENT_ID\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := "cancer_study_identifier: s\ngenetic_alteration_type: CLINICAL\ndatatype: PATIENT_ATTRIBUTES\ndata_filename: ../secret.txt\n"
	if err := os.WriteFile(filepath.Join(study, "meta_clinical_patient.txt"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	path, warning := studyDataFile(study, "meta_clinical_patient.txt", "../secret.txt")
	if path != "" || !strings.Contains(warning, "outside the study directory") {
		t.Errorf("got %q, %q; want no path and an outside-the-study warning", path, warning)
	}
}

func TestSanitizeColumnsDistinct(t *testing.T) {
	cases := []struct{ in, want []string }{
		{[]string{"a", "a", "a_2"}, []string{"a", "a_2", "a_2_2"}},
		{[]string{"BMI>25", "BMI<25"}, []string{"bmi_25", "bmi_25_2"}},
		{[]string{"x", "study_id", "SOURCE_FILE", "Row_Num"}, []string{"x", "study_id_2", "source_file_2", "row_num_2"}},
		{[]string{"a_2", "a", "a"}, []string{"a_2", "a", "a_3"}},
	}
	for _, c := range cases {
		if got := SanitizeColumns(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("SanitizeColumns(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseAttributeMetaColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clin.txt")
	text := "#d\td\td\td\n#d\td\td\td\n#STRING\tSTRING\tSTRING\tSTRING\n#1\t1\t1\t1\nPATIENT_ID\tBMI>25\tBMI<25\tSTUDY_ID\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	attrs, err := ParseAttributeMeta(path, true)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, a := range attrs {
		got[a.AttrID] = a.Column
	}
	want := map[string]string{"BMI>25": "bmi_25", "BMI<25": "bmi_25_2", "STUDY_ID": "study_id_2"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("columns = %v, want %v", got, want)
	}
	cols := SanitizeColumns([]string{"PATIENT_ID", "BMI>25", "BMI<25", "STUDY_ID"})
	if cols[1] != "bmi_25" || cols[2] != "bmi_25_2" || cols[3] != "study_id_2" {
		t.Errorf("ingest columns = %v, differ from the mapped ones", cols)
	}
}
