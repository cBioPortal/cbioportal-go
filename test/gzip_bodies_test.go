package contract

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"
)

// gzipped sends body gzip-compressed with Content-Encoding: gzip, the way the
// frontend sends large POST bodies (RequestBodyGZipFilter inflates them).
func gzipped(t *testing.T, path, body string) (*http.Response, []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(body))
	zw.Close()
	h := jsonHeader()
	h.Set("Content-Encoding", "gzip")
	return send(t, http.MethodPost, path, buf.Bytes(), h)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// POST /api/studies/tags/fetch: StudyController returns the CancerStudyTags
// of the listed studies that have tags (cancerStudyId, studyId and the
// tags document as a string).
func TestContractStudyTagsFetch(t *testing.T) {
	requireAPI(t)
	const path = "/api/studies/tags/fetch"
	resp, b := rawDo(t, "POST", path, `["study_es_0","no_such_study"]`)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	var items []map[string]any
	if err := json.Unmarshal(b, &items); err != nil || len(items) != 1 {
		t.Fatalf("want one study with tags: %s (%v)", b, err)
	}
	wantEq(t, sortedKeys(items[0]), []string{"cancerStudyId", "studyId", "tags"})
	wantEq(t, items[0]["studyId"], "study_es_0")
	if _, ok := items[0]["cancerStudyId"].(float64); !ok {
		t.Errorf("cancerStudyId is %T, want a number", items[0]["cancerStudyId"])
	}
	tags, _ := items[0]["tags"].(string)
	var doc map[string]any
	if err := json.Unmarshal([]byte(tags), &doc); err != nil || doc["Loaded by"] != "Jill" {
		t.Errorf("tags must be the YAML document as a JSON string: %q (%v)", tags, err)
	}

	// The filter RequestBodyGZipFilter reads is transparent: the same answer.
	gresp, gb := gzipped(t, path, `["study_es_0","no_such_study"]`)
	if gresp.StatusCode != 200 || !bytes.Equal(gb, b) {
		t.Errorf("gzip body: %d %s, want the plain answer %s", gresp.StatusCode, gb, b)
	}
}

// An empty list answers an empty list (StudyMyBatisRepository returns before
// the query); a missing or null body is the malformed-payload 400 of the
// required @RequestBody, and so is a body of the wrong JSON type.
func TestContractStudyTagsFetchErrors(t *testing.T) {
	requireAPI(t)
	const path = "/api/studies/tags/fetch"
	const badBody = `{"message":"There is an error in the JSON format of the request payload"}`
	for _, c := range []struct {
		body   string
		status int
		want   string
	}{
		{`[]`, 200, `[]`},
		{`["no_such_study"]`, 200, `[]`},
		{``, 400, badBody},
		{`null`, 400, badBody},
		{`{}`, 400, badBody},
		{`"study_es_0"`, 400, badBody},
		{`["study_es_0"`, 400, badBody},
	} {
		resp, b := rawDo(t, "POST", path, c.body)
		if resp.StatusCode != c.status || strings.TrimSpace(string(b)) != c.want {
			t.Errorf("%q: %d %s, want %d %s", c.body, resp.StatusCode, b, c.status, c.want)
		}
	}
	for _, body := range []string{`[]`, `null`} {
		resp, b := gzipped(t, path, body)
		want := map[string]int{`[]`: 200, `null`: 400}[body]
		if resp.StatusCode != want {
			t.Errorf("gzip %s: %d %s, want %d", body, resp.StatusCode, b, want)
		}
	}
}

// A POST that says Content-Encoding: gzip with a body that is not gzip makes
// RequestBodyGZipFilter throw: Spring's generic 500.
func TestContractGzipBodyNotGzip(t *testing.T) {
	requireAPI(t)
	h := jsonHeader()
	h.Set("Content-Encoding", "gzip")
	for _, path := range []string{"/api/studies/tags/fetch", "/api/generic-assay-data-bin-counts/fetch"} {
		resp, b := send(t, http.MethodPost, path, []byte(`["study_es_0"]`), h)
		if resp.StatusCode != 500 || !strings.Contains(string(b), `"error":"Internal Server Error"`) {
			t.Errorf("%s: %d %s, want Spring's 500", path, resp.StatusCode, b)
		}
	}
}

// POST /api/generic-assay-data-bin-counts/fetch on study_es_0's AEW541: every
// sample falls in exactly one bin (value bins and the NA bin), each item has
// the filter's stableId and profileType, and a gzip-compressed body gives the
// same answer.
func TestContractGenericAssayDataBinCountsShape(t *testing.T) {
	requireAPI(t)
	body := `{"genericAssayDataBinFilters":[{"stableId":"AEW541","profileType":"treatment_ic50"}],` +
		`"studyViewFilter":{"studyIds":["study_es_0"]}}`
	var samples []map[string]any
	get(t, "/api/studies/study_es_0/samples", &samples)
	for _, method := range []string{"", "?dataBinMethod=STATIC", "?dataBinMethod=DYNAMIC"} {
		path := "/api/generic-assay-data-bin-counts/fetch" + method
		resp, b := rawDo(t, "POST", path, body)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, b)
		}
		var bins []map[string]any
		if err := json.Unmarshal(b, &bins); err != nil || len(bins) == 0 {
			t.Fatalf("%s: %s (%v)", path, b, err)
		}
		total := 0.0
		for _, bin := range bins {
			wantEq(t, bin["stableId"], "AEW541")
			wantEq(t, bin["profileType"], "treatment_ic50")
			keys := sortedKeys(bin)
			valueBin := slices.Equal(keys, []string{"count", "end", "profileType", "stableId", "start"})
			special := slices.Contains(keys, "specialValue")
			if !valueBin && !special {
				t.Errorf("%s: unexpected bin fields %v", path, keys)
			}
			total += bin["count"].(float64)
		}
		wantEq(t, int(total), len(samples))

		gresp, gb := gzipped(t, path, body)
		if gresp.StatusCode != 200 || !bytes.Equal(gb, b) {
			t.Errorf("%s gzip body: %d %s, want the plain answer", path, gresp.StatusCode, gb)
		}
	}
}

// BasicDataBinner.getDataBins answers an empty list when there are no bin
// filters or no studyViewFilter; a request without the filter list (or
// without a body) dereferences null: Spring's 500.
func TestContractGenericAssayDataBinCountsErrors(t *testing.T) {
	requireAPI(t)
	const path = "/api/generic-assay-data-bin-counts/fetch"
	filter := `{"stableId":"AEW541","profileType":"treatment_ic50"}`
	study := `"studyViewFilter":{"studyIds":["study_es_0"]}`
	for _, method := range []string{"", "?dataBinMethod=STATIC"} {
		for _, c := range []struct {
			body   string
			status int
		}{
			{`{"genericAssayDataBinFilters":[],` + study + `}`, 200},
			{`{"genericAssayDataBinFilters":[` + filter + `]}`, 200},
			{`{"genericAssayDataBinFilters":[` + filter + `],"studyViewFilter":null}`, 200},
			{`{` + study + `}`, 500},
			{`{"genericAssayDataBinFilters":null,` + study + `}`, 500},
			{``, 500},
			{`null`, 500},
		} {
			resp, b := rawDo(t, "POST", path+method, c.body)
			if resp.StatusCode != c.status {
				t.Errorf("%s %q: %d %s, want %d", method, c.body, resp.StatusCode, b, c.status)
			} else if c.status == 200 && strings.TrimSpace(string(b)) != "[]" {
				t.Errorf("%s %q: %s, want []", method, c.body, b)
			} else if c.status == 500 && !strings.Contains(string(b), `"error":"Internal Server Error"`) {
				t.Errorf("%s %q: %s, want Spring's 500", method, c.body, b)
			}
		}
	}
}
