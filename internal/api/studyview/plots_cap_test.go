package studyview

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlotResolutionCaps(t *testing.T) {
	for name, c := range map[string]struct {
		h     http.HandlerFunc
		query string
		field string
	}{
		"density x":    {Server{}.clinicalDataDensityPlotFetch, "xAxisBinCount=2000000000&yAxisBinCount=2000000000", "xAxisBinCount"},
		"density y":    {Server{}.clinicalDataDensityPlotFetch, "yAxisBinCount=1001", "yAxisBinCount"},
		"violin":       {Server{}.clinicalDataViolinPlotsFetch, "numCurvePoints=99999999", "numCurvePoints"},
		"violin limit": {Server{}.clinicalDataViolinPlotsFetch, "numCurvePoints=10001", "numCurvePoints"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/x?"+c.query, strings.NewReader("{}"))
		rec := httptest.NewRecorder()
		c.h(rec, req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), c.field+" must be at most") {
			t.Errorf("%s: status %d %s", name, rec.Code, rec.Body.String())
		}
	}
}
