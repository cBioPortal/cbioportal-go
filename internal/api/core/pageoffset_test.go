package core

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPageOffset(t *testing.T) {
	for _, c := range []struct{ number, size, want int }{
		{0, 10, 0}, {3, 10, 30}, {-2, 10, 0}, {2, -10, 0},
	} {
		if got := PageOffset(c.number, c.size); got != c.want {
			t.Errorf("PageOffset(%d, %d) = %d, want %d", c.number, c.size, got, c.want)
		}
	}
	for _, c := range [][2]int{
		{math.MaxInt, 10}, {10, math.MaxInt}, {math.MaxInt, math.MaxInt}, {1 << 40, 1 << 40},
	} {
		if got := PageOffset(c[0], c[1]); got < 0 {
			t.Errorf("PageOffset(%d, %d) = %d, negative", c[0], c[1], got)
		}
	}
}

func TestPageListHugePageNumber(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[{"geneticEntityId":"1"},{"geneticEntityId":"2"}]` + "\n"))
	})
	for _, q := range []string{
		"pageSize=10&pageNumber=9223372036854775807",
		"pageSize=9223372036854775807&pageNumber=9223372036854775807",
		"pageSize=9223372036854775807&pageNumber=1",
	} {
		rec := httptest.NewRecorder()
		PageList(handler).ServeHTTP(rec, httptest.NewRequest("POST", "/api/molecular-profiles/co-expressions/fetch?molecularProfileIdA=a&"+q, nil))
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Errorf("%s: status %d body %q", q, rec.Code, rec.Body.String())
		}
	}
}
