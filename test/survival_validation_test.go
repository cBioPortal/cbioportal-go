package contract

import (
	"net/http"
	"testing"
)

// SurvivalRequest and ClinicalEventAttributeRequest are validated before the
// controller runs: a patient list that is present must not be empty, and a
// survival request needs an attributeIdPrefix. The message names the
// controller's request attribute. Java reports one of several broken rules at
// random, so each body breaks one rule.
func TestContractSurvivalRequestValidation(t *testing.T) {
	requireAPI(t)
	patient := `{"studyId":"study_es_0","patientId":"TCGA-A1-A0SB"}`
	const size = " size must be between 1 and 10000000"
	for _, c := range []struct{ path, body, msg string }{
		{"/api/survival-data/fetch", `{"attributeIdPrefix":"OS","patientIdentifiers":[]}`, "interceptedSurvivalRequest" + size},
		{"/api/survival-data/fetch", `{"patientIdentifiers":[` + patient + `]}`, "interceptedSurvivalRequest must not be null"},
		{"/api/survival-data/fetch", `{"attributeIdPrefix":null,"patientIdentifiers":[` + patient + `]}`, "interceptedSurvivalRequest must not be null"},
		{"/api/survival-data/fetch", `{}`, "interceptedSurvivalRequest must not be null"},
		{"/api/clinical-events-meta/fetch", `{"patientIdentifiers":[]}`, "interceptedClinicalEventAttributeRequest" + size},
		{"/api/clinical-events-meta/fetch", `{"patientIdentifiers":[],"clinicalEventRequests":[]}`, "interceptedClinicalEventAttributeRequest" + size},
	} {
		wantError(t, "POST", c.path, c.body, http.StatusBadRequest, c.msg)
	}
}
