package contract

import (
	"net/http"
	"testing"
)

// CopyNumberSegmentServiceImpl looks the sample up first, so a sample or study
// that does not exist is a 404, also for projection=META.
func TestContractSegmentsUnknownSample(t *testing.T) {
	requireAPI(t)
	for _, q := range []string{"", "?projection=META", "?projection=ID&pageSize=5"} {
		wantError(t, "GET", "/api/studies/study_es_0/samples/NOPE/copy-number-segments"+q, "", http.StatusNotFound,
			"Sample not found in study study_es_0: NOPE")
		wantError(t, "GET", "/api/studies/no_such_study/samples/NOPE/copy-number-segments"+q, "", http.StatusNotFound,
			"Study not found: no_such_study")
	}
}
