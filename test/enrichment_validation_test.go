package contract

import (
	"encoding/json"
	"net/http"
	"testing"
)

const enrichmentTypeMismatch = "Request parameter type mismatch: java.lang.IllegalArgumentException: " +
	"No enum constant org.cbioportal.legacy.model.EnrichmentType."

// The enrichmentType parameter of the enrichment endpoints is Spring's
// conversion to the EnrichmentType enum: SAMPLE and PATIENT exactly (a blank
// value is SAMPLE), anything else a 400. The parameter is converted before
// the body is checked.
func TestContractEnrichmentTypeEnum(t *testing.T) {
	requireAPI(t)
	groups := func(profile string) string {
		b, _ := json.Marshal(halves(t, "study_es_0", profile))
		return string(b)
	}
	alteration := `{"molecularProfileCasesGroupFilter":` + groups("study_es_0_mutations") + `}`
	cases := []struct{ path, body string }{
		{"/api/expression-enrichments/fetch", groups("study_es_0_methylation_hm27")},
		{"/api/generic-assay-enrichments/fetch", groups("study_es_0_treatment_ec50")},
		{"/api/alteration-enrichments/fetch", alteration},
	}
	for _, c := range cases {
		for _, et := range []string{"sample", "patient", "FOO", "Sample"} {
			wantError(t, "POST", c.path+"?enrichmentType="+et, c.body, http.StatusBadRequest, enrichmentTypeMismatch+et)
		}
		for _, et := range []string{"", "SAMPLE"} {
			if resp, b := rawDo(t, "POST", c.path+"?enrichmentType="+et, c.body); resp.StatusCode != http.StatusOK {
				t.Errorf("POST %s enrichmentType=%q: %d %s", c.path, et, resp.StatusCode, b)
			}
		}
		wantError(t, "POST", c.path+"?enrichmentType=FOO", `[]`, http.StatusBadRequest, enrichmentTypeMismatch+"FOO")
	}
	// The alteration endpoint reads its body after the parameter, so an
	// unreadable body does not hide the parameter's error.
	wantError(t, "POST", "/api/alteration-enrichments/fetch?enrichmentType=FOO", `{`, http.StatusBadRequest, enrichmentTypeMismatch+"FOO")
	wantError(t, "POST", "/api/alteration-enrichments/fetch?enrichmentType=FOO", ``, http.StatusBadRequest, enrichmentTypeMismatch+"FOO")
	wantError(t, "POST", "/api/alteration-enrichments/fetch", `{`, http.StatusBadRequest,
		"There is an error in the JSON format of the request payload")
}

// A group list that names no molecular profile: the expression and generic
// assay endpoints take the first profile of an empty set and answer 404 with
// an empty object; the alteration endpoint's list must hold a group.
func TestContractEnrichmentsZeroGroups(t *testing.T) {
	requireAPI(t)
	for _, path := range []string{"/api/expression-enrichments/fetch", "/api/generic-assay-enrichments/fetch"} {
		for _, q := range []string{"", "?enrichmentType=SAMPLE", "?enrichmentType=PATIENT"} {
			resp, b := rawDo(t, "POST", path+q, `[]`)
			if resp.StatusCode != http.StatusNotFound || string(b) != "{}" || resp.Header.Get("Content-Type") != "application/json" {
				t.Errorf("POST %s%s: %d %q %q, want 404 {}", path, q, resp.StatusCode, b, resp.Header.Get("Content-Type"))
			}
		}
	}
	wantError(t, "POST", "/api/alteration-enrichments/fetch", `{"molecularProfileCasesGroupFilter":[]}`,
		http.StatusBadRequest, "molecularProfileCasesGroupFilter size must be between 1 and 10000000")
	wantError(t, "POST", "/api/alteration-enrichments/fetch?enrichmentType=PATIENT",
		`{"molecularProfileCasesGroupFilter":[],"alterationEventTypes":{}}`,
		http.StatusBadRequest, "molecularProfileCasesGroupFilter size must be between 1 and 10000000")

	// One group is a valid request with nothing to compare.
	one, _ := json.Marshal(halves(t, "study_es_0", "study_es_0_methylation_hm27")[:1])
	var d []any
	post(t, "/api/expression-enrichments/fetch", json.RawMessage(one), &d)
	wantEq(t, len(d), 0)
}

// GroupFilter wants at least two groups, each with at least one sample. The
// legacy endpoint names the filter's attribute and reports an empty group
// first; the column-store endpoint (/api/not-ready-yet/) names the field and
// reports the group count first.
func TestContractClinicalDataEnrichmentsGroupCount(t *testing.T) {
	requireAPI(t)
	group := `{"name":"a","sampleIdentifiers":[{"studyId":"study_es_0","sampleId":"TCGA-A2-A04P-01"}]}`
	empty := `{"name":"b","sampleIdentifiers":[]}`
	const legacy, columnStore = "/api/clinical-data-enrichments/fetch", "/api/not-ready-yet/clinical-data-enrichments/fetch"
	const few = " size must be between 2 and 2147483647"
	const sample = " size must be between 1 and 10000000"
	for _, c := range []struct{ path, body, msg string }{
		{legacy, `{"groups":[]}`, "interceptedGroupFilter" + few},
		{legacy, `{"groups":[` + group + `]}`, "interceptedGroupFilter" + few},
		{legacy, `{"groups":[` + empty + `]}`, "interceptedGroupFilter" + sample},
		{legacy, `{"groups":[` + group + `,` + empty + `]}`, "interceptedGroupFilter" + sample},
		{columnStore, `{"groups":[]}`, "groups" + few},
		{columnStore, `{"groups":[` + group + `]}`, "groups" + few},
		{columnStore, `{"groups":[` + empty + `]}`, "groups" + few},
		{columnStore, `{"groups":[` + group + `,` + empty + `]}`, "groups[1].sampleIdentifiers" + sample},
	} {
		wantError(t, "POST", c.path, c.body, http.StatusBadRequest, c.msg)
	}
}
