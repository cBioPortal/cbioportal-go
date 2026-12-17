package studyview

import (
	"strings"
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
)

// A conflicting attribute reads the patient value once per sample of the
// group, joined to the group's own samples and not to every sample of the
// study.
func TestGroupValuesConflictingUsesGroupSamples(t *testing.T) {
	args := core.NewArgs()
	got := groupValuesSQL(args, core.ByStudies([]string{"s1"}),
		func(c string) string { return c }, func(c string) string { return "1" },
		map[enrichmentLevel][]string{levelConflicting: {"A"}})
	patientPart := got[strings.LastIndex(got, "SELECT c.attr_id"):]
	if !strings.Contains(patientPart, "FROM group_samples g INNER JOIN") {
		t.Fatalf("patient values are not joined to group_samples: %s", patientPart)
	}
	if strings.Contains(patientPart, " s ON ") {
		t.Fatalf("patient values join the study's samples: %s", patientPart)
	}
	if strings.Contains(patientPart, "DISTINCT") {
		t.Fatalf("patients are deduplicated: %s", patientPart)
	}
}
