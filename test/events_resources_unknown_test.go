package contract

import (
	"net/http"
	"testing"
)

// The services of the clinical-events and resource-data endpoints look the
// study, patient or sample up first, so an unknown one is a 404 with the
// usual message, also for projection=META of the patient's events.
func TestContractUnknownEntityOfEventsAndResources(t *testing.T) {
	requireAPI(t)
	for _, c := range []struct{ path, msg string }{
		{"/api/studies/study_es_0/patients/NOPE/clinical-events", "Patient not found in study study_es_0: NOPE"},
		{"/api/studies/study_es_0/patients/NOPE/clinical-events?projection=META", "Patient not found in study study_es_0: NOPE"},
		{"/api/studies/no_such_study/patients/NOPE/clinical-events", "Study not found: no_such_study"},
		{"/api/studies/study_es_0/patients/NOPE/resource-data", "Patient not found in study study_es_0: NOPE"},
		{"/api/studies/study_es_0/samples/NOPE/resource-data", "Sample not found in study study_es_0: NOPE"},
		{"/api/studies/no_such_study/samples/NOPE/resource-data", "Study not found: no_such_study"},
		{"/api/studies/no_such_study/resource-data", "Study not found: no_such_study"},
		{"/api/studies/no_such_study/resource-data-all", "Study not found: no_such_study"},
		{"/api/studies/no_such_study/resource-definitions", "Study not found: no_such_study"},
		{"/api/studies/no_such_study/resource-definitions/NOPE", "Study not found: no_such_study"},
	} {
		wantError(t, "GET", c.path, "", http.StatusNotFound, c.msg)
	}
}

// The controller's @Size(min = 1) makes an empty list a 400, not an empty answer.
func TestContractMutationCountsByPositionEmptyList(t *testing.T) {
	requireAPI(t)
	wantError(t, "POST", "/api/mutation-counts-by-position/fetch", `[]`, http.StatusBadRequest,
		"mutationPositionIdentifiers size must be between 1 and 10000000")
}

// GlobalExceptionHandler maps ResourceDefinitionNotFoundException to a 404
// that names only the resource id.
func TestContractResourceDefinitionNotFound(t *testing.T) {
	requireAPI(t)
	wantError(t, "GET", "/api/studies/study_es_0/resource-definitions/NOPE", "", http.StatusNotFound,
		"Resource not found: NOPE")
}

// A filter that carries a property the class lacks (studyIds on a
// ClinicalAttributeCountFilter) fails InvolvedCancerStudyExtractorInterceptor's
// read, and Java answers an empty 200. go skips the property and answers the
// counts it gives without it.
func TestClinicalAttributeCountsUnknownProperty(t *testing.T) {
	requireAPI(t)
	var plain, extra []map[string]any
	post(t, "/api/clinical-attributes/counts/fetch", map[string]any{"sampleListId": "study_es_0_all"}, &plain)
	post(t, "/api/clinical-attributes/counts/fetch",
		map[string]any{"sampleListId": "study_es_0_all", "studyIds": []string{"study_es_0"}}, &extra)
	if len(plain) == 0 {
		t.Fatal("no attribute counts")
	}
	wantEq(t, extra, plain)
}

// The attribute-count filters are validated like the other intercepted
// filters: a clinical-attribute count wants a sample list or sample
// identifiers, a namespace-attribute count wants both of its lists.
func TestContractAttributeCountFilters(t *testing.T) {
	requireAPI(t)
	const clinical = "/api/clinical-attributes/counts/fetch"
	const namespace = "/api/namespace-attributes/counts/fetch"
	ids := `[{"studyId":"study_es_0","sampleId":"TCGA-A1-A0SB-01"}]`
	wantError(t, "POST", clinical, `{}`, 400, "interceptedClinicalAttributeCountFilter must be true")
	wantError(t, "POST", clinical, `{"sampleListId":"study_es_0_all","sampleIdentifiers":`+ids+`}`, 400,
		"interceptedClinicalAttributeCountFilter must be true")
	wantError(t, "POST", clinical, `{"sampleIdentifiers":[]}`, 400,
		"interceptedClinicalAttributeCountFilter size must be between 1 and 10000000")
	wantError(t, "POST", namespace, `{}`, 400, "interceptedNamespaceAttributeCountFilter must be true")
	wantError(t, "POST", namespace, `{"sampleIdentifiers":`+ids+`}`, 400, "interceptedNamespaceAttributeCountFilter must be true")
	wantError(t, "POST", namespace, `{"namespaceAttributes":[{"outerKey":"a","innerKey":"b"}]}`, 400,
		"interceptedNamespaceAttributeCountFilter must be true")
}
