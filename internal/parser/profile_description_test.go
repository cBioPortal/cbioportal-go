package parser

import (
	"os"
	"path/filepath"
	"testing"
)

// TestScanProfileDescriptionTabsBecomeSpaces checks that a tab inside a
// profile description reads as a space, as in cbioportal-core's
// GeneticProfileReader, while other properties keep their tabs.
func TestScanProfileDescriptionTabsBecomeSpaces(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"meta_study.txt": "type_of_cancer: brca\ncancer_study_identifier: tab_study\nname: n\ndescription: d\n",
		"meta_cna.txt": "cancer_study_identifier: tab_study\ngenetic_alteration_type: COPY_NUMBER_ALTERATION\n" +
			"datatype: DISCRETE\nstable_id: gistic\nprofile_name: a\tb\n" +
			"profile_description: Whole exome sequencing of multiple\tcancers.\t\ndata_filename: data_cna.txt\n",
		"data_cna.txt": "Hugo_Symbol\tS1\nTP53\t0\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Files) != 1 {
		t.Fatalf("files %v, warnings %q", s.Files, s.Warnings)
	}
	f := s.Files[0]
	if want := "Whole exome sequencing of multiple cancers."; f.ProfileDescription != want {
		t.Errorf("description %q, want %q", f.ProfileDescription, want)
	}
	if f.ProfileName != "a\tb" {
		t.Errorf("profile name %q keeps its tab", f.ProfileName)
	}
}
