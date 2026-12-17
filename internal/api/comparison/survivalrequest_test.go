package comparison

import (
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
)

// An empty attributeIdPrefix is valid in Java (the attributes are named
// _MONTHS and _STATUS), so it does not stop the computation.
func TestSurvivalRequestEmptyPrefix(t *testing.T) {
	req := survivalRequest{
		PatientIdentifiers:          []core.Identifier{{StudyID: "s", PatientID: "p"}},
		StartEventRequestIdentifier: &clinicalEventRequestIdentifier{Position: "FIRST"},
	}
	if req.nothingToCompute() {
		t.Fatal("an empty prefix must not stop the computation")
	}
	req.PatientIdentifiers = nil
	if !req.nothingToCompute() {
		t.Fatal("no patients must stop the computation")
	}
}
