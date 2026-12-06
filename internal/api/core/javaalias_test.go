package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The strict request classes answer 400 on the /api/ and /api/not-ready-yet/
// paths (column-store controllers), and an empty 200 where Java's interceptor
// reads the body: the /api/legacy/ aliases and the custom data bin counts at
// /api/.
func TestStrictBodyPerEndpointFlavour(t *testing.T) {
	inner := BodyErrors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v map[string]any
		ReadBody(r, &v)
		w.Write([]byte("ok"))
	}))
	h := ExtraEndpoints(nil, inner)
	const bad = `{"attributes":[{"attributeId":"A","binMethod":"x"}]}`
	const badFilter = `{"studyIds":["s"],"clinicalDataFilters":[{"values":[{"x":1}]}]}`
	for _, c := range []struct {
		path, body string
		status     int
		resp       string
	}{
		{"/api/not-ready-yet/custom-data-bin-counts/fetch", bad, 400, `{"message":"` + MsgBadJSON + `"}`},
		{"/api/custom-data-bin-counts/fetch", bad, 200, ``},
		{"/api/clinical-data-bin-counts/fetch", bad, 400, `{"message":"` + MsgBadJSON + `"}`},
		{"/api/legacy/filtered-samples/fetch", badFilter, 200, ``},
		{"/api/filtered-samples/fetch", badFilter, 400, `{"message":"` + MsgBadJSON + `"}`},
		{"/api/legacy/filtered-samples/fetch", `{"studyIds":["s"]}`, 200, `ok`},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", c.path, strings.NewReader(c.body)))
		if w.Code != c.status || strings.TrimSpace(w.Body.String()) != c.resp {
			t.Errorf("%s: %d %q, want %d %q", c.path, w.Code, w.Body.String(), c.status, c.resp)
		}
	}
}
