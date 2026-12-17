package comparison

import (
	"reflect"
	"testing"
)

// A patient-level profile keeps one case per patient and names it by the
// patient id, the profile's matrix column. Samples of no patient are dropped.
func TestPatientColumnCases(t *testing.T) {
	cases := []caseIdentifier{
		{CaseID: "s1", MolecularProfileID: "p"},
		{CaseID: "s2", MolecularProfileID: "p"},
		{CaseID: "s3", MolecularProfileID: "p"},
		{CaseID: "zz", MolecularProfileID: "p"},
	}
	patientOf := map[string]string{"s1": "A", "s2": "A", "s3": "B"}
	want := []caseIdentifier{{CaseID: "A", MolecularProfileID: "p"}, {CaseID: "B", MolecularProfileID: "p"}}
	if got := patientColumnCases(cases, patientOf); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
