package contract

import (
	"net/http"
	"testing"
)

// MutationServiceImpl and DiscreteCopyNumberServiceImpl answer 404 "Molecular
// profile not found" for a profile of another type: mutations need a mutation
// profile, discrete copy number needs a discrete copy-number profile. A bad
// body is still answered first.
func TestContractProfileTypeMismatch(t *testing.T) {
	requireAPI(t)
	const fetchBody = `{"sampleListId":"study_es_0_all","entrezGeneIds":[7157]}`
	notFound := func(profile string) string { return "Molecular profile not found: " + profile }
	for _, profile := range []string{"study_es_0_gistic", "study_es_0_mrna", "study_es_0_log2CNA"} {
		base := "/api/molecular-profiles/" + profile
		wantError(t, "POST", base+"/mutations/fetch", fetchBody, http.StatusNotFound, notFound(profile))
		wantError(t, "GET", base+"/mutations?sampleListId=study_es_0_all&entrezGeneId=7157", "", http.StatusNotFound, notFound(profile))
	}
	for _, profile := range []string{"study_es_0_mrna", "study_es_0_mutations", "study_es_0_log2CNA"} {
		base := "/api/molecular-profiles/" + profile
		wantError(t, "POST", base+"/discrete-copy-number/fetch", fetchBody, http.StatusNotFound, notFound(profile))
		wantError(t, "GET", base+"/discrete-copy-number?sampleListId=study_es_0_all", "", http.StatusNotFound, notFound(profile))
	}

	for _, c := range []struct{ method, path string }{
		{"POST", "/api/molecular-profiles/study_es_0_mutations/mutations/fetch"},
		{"GET", "/api/molecular-profiles/study_es_0_mutations/mutations?sampleListId=study_es_0_all&entrezGeneId=7157"},
		{"POST", "/api/molecular-profiles/study_es_0_gistic/discrete-copy-number/fetch"},
		{"GET", "/api/molecular-profiles/study_es_0_gistic/discrete-copy-number?sampleListId=study_es_0_all"},
	} {
		body := ""
		if c.method == "POST" {
			body = fetchBody
		}
		if resp, b := rawDo(t, c.method, c.path, body); resp.StatusCode != http.StatusOK {
			t.Errorf("%s %s: %d %s", c.method, c.path, resp.StatusCode, b)
		}
	}

	wantError(t, "POST", "/api/molecular-profiles/study_es_0_gistic/mutations/fetch", `{}`,
		http.StatusBadRequest, "eitherSampleListIdOrSampleIdsPresent must be true")
	wantError(t, "POST", "/api/molecular-profiles/study_es_0_mrna/discrete-copy-number/fetch", `{}`,
		http.StatusBadRequest, "eitherSampleListIdOrSampleIdsPresent must be true")
}
