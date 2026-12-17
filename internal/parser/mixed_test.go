package parser

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const mixedClinical = "#Patient Identifier\tSample Identifier\tAge\tOncotree\n" +
	"#d\td\td\td\n#STRING\tSTRING\tNUMBER\tSTRING\n#1\t1\t1\t1\n" +
	"#PATIENT\tSAMPLE\tPATIENT\tSAMPLE\n" +
	"PATIENT_ID\tSAMPLE_ID\tAGE\tONCOTREE_CODE\n" +
	"P1\tS1\t50\tLUAD\n" +
	"P1\tS2\t50\tLUSC\n"

func TestMixedLevelColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data_clinical.txt")
	os.WriteFile(path, []byte(mixedClinical), 0o644)
	patient, err := MixedLevelColumns(path, true)
	if err != nil || !reflect.DeepEqual(patient, []int{0, 2}) {
		t.Errorf("patient columns = %v, %v", patient, err)
	}
	sample, err := MixedLevelColumns(path, false)
	if err != nil || !reflect.DeepEqual(sample, []int{0, 1, 3}) {
		t.Errorf("sample columns = %v, %v", sample, err)
	}
}

func TestSelectColumns(t *testing.T) {
	edit := SelectColumns([]int{0, 2})
	for in, want := range map[string]string{
		"a\tb\tc\n":   "a\tc\n",
		"a\tb\tc\r\n": "a\tc\r\n",
		"a\tb\n":      "a\t\n",
	} {
		if got := edit([]byte(in)); !bytes.Equal(got, []byte(want)) {
			t.Errorf("SelectColumns(%q) = %q, want %q", in, got, want)
		}
	}
}

// A MIXED_ATTRIBUTES file stands for a sample file and a patient file.
func TestSplitMixedClinical(t *testing.T) {
	files := splitMixedClinical([]DataFile{
		{StageSlug: "mutation_extended"},
		{StageSlug: "clinical_mixed", DataPath: "d.txt"},
	})
	var got [][2]string
	for _, f := range files {
		got = append(got, [2]string{f.StageSlug, f.ClinicalLevel})
	}
	want := [][2]string{{"mutation_extended", ""}, {"clinical_sample", "SAMPLE"}, {"clinical_patient", "PATIENT"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
}
