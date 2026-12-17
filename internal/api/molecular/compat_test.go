package molecular

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMrnaPercentileRejectsEmptyGeneList(t *testing.T) {
	for _, body := range []string{"[]", "", "null"} {
		req := httptest.NewRequest(http.MethodPost, "/api/molecular-profiles/p/mrna-percentile/fetch?sampleId=s", strings.NewReader(body))
		rec := httptest.NewRecorder()
		Server{}.mrnaPercentileFetch(rec, req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "entrezGeneIds size must be between 1 and 10000000") {
			t.Errorf("body %q: status %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestRoundHalfUp(t *testing.T) {
	for _, c := range []struct{ x, want float64 }{
		{27.155, 27.16}, {27.154, 27.15}, {27.16, 27.16}, {100, 100}, {-1.005, -1.01}, {14.197530864197532, 14.2},
	} {
		if got := roundHalfUp(c.x, 2); got != c.want {
			t.Errorf("roundHalfUp(%v) = %v, want %v", c.x, got, c.want)
		}
	}
}
