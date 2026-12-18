package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func mustJSON(t *testing.T, s string) any {
	t.Helper()
	v, err := decodeJSON([]byte(s))
	if err != nil {
		t.Fatalf("decode %s: %v", s, err)
	}
	return v
}

func diff(t *testing.T, a, b string, o compareOptions) diffResult {
	t.Helper()
	return compareJSON(mustJSON(t, a), mustJSON(t, b), o)
}

func TestSelfCheck(t *testing.T) {
	rq := request{Name: "r", Opts: requestOptions{Unordered: true}}
	ok := func(body string) response { return response{Status: 200, Body: []byte(body)} }
	for _, c := range []struct {
		name         string
		a, b, b2     response
		errB2        error
		outcome, ref string
	}{
		{"stable and identical", ok(`[1,2]`), ok(`[2,1]`), ok(`[1,2]`), nil, identical, refSame},
		{"stable reference, A differs", ok(`[1]`), ok(`[2]`), ok(`[2]`), nil, differs, refSame},
		{"unstable reference, A differs", ok(`[1]`), ok(`[2]`), ok(`[3]`), nil, nondeterministic, refDiffers},
		{"unstable reference, A agrees", ok(`[1]`), ok(`[1]`), ok(`[3]`), nil, identical, refDiffers},
		{"unstable status", ok(`[1]`), response{Status: 500, Body: []byte("x")}, ok(`[1]`), nil, status, refDiffers},
		{"status mismatch, B stable", ok(`[1]`), response{Status: 500, Body: []byte("x")}, response{Status: 500, Body: []byte("x")}, nil, status, refSame},
		{"A differs where B is stable", ok(`{"x":1,"y":1}`), ok(`{"x":2,"y":2}`), ok(`{"x":3,"y":2}`), nil, differs, refDiffers},
		{"A differs only where B is unstable", ok(`{"x":1,"y":2}`), ok(`{"x":2,"y":2}`), ok(`{"x":3,"y":2}`), nil, nondeterministic, refDiffers},
		{"B differs from B' above A's difference", ok(`{"x":{"p":1}}`), ok(`{"x":{"p":2}}`), ok(`{"x":5}`), nil, nondeterministic, refDiffers},
		{"gateway on B'", ok(`[1]`), ok(`[2]`), response{Status: 503}, nil, differs, refUnverified},
		{"transport error on B'", ok(`[1]`), ok(`[2]`), response{}, errors.New("reset"), differs, refUnverified},
	} {
		res := compareResponses(rq, c.a, c.b, defaultOptions())
		res = selfCheck(res, rq, c.b, c.b2, c.errB2, defaultOptions())
		if res.Outcome != c.outcome || res.Reference != c.ref {
			t.Errorf("%s: outcome %s, reference %s; want %s, %s", c.name, res.Outcome, res.Reference, c.outcome, c.ref)
		}
	}
}

func TestCompareKeyOrderIrrelevant(t *testing.T) {
	r := diff(t, `{"a":1,"b":{"x":"y","z":[1,2]}}`, `{"b":{"z":[1,2],"x":"y"},"a":1}`, defaultOptions())
	if r.Count != 0 {
		t.Fatalf("want identical, got %v", r.Diffs)
	}
}

func TestCompareFloatTolerance(t *testing.T) {
	o := defaultOptions()
	if r := diff(t, `[0.30000000000000004, 1e-20, 12345678901234567.0]`, `[0.3, 0, 12345678901234568]`, o); r.Count != 0 {
		t.Fatalf("within tolerance: %v", r.Diffs)
	}
	if r := diff(t, `[0.3001]`, `[0.3]`, o); r.Count != 1 {
		t.Fatalf("outside tolerance: want 1 difference, got %v", r.Diffs)
	}
	if r := diff(t, `[1]`, `["1"]`, o); r.Count != 1 {
		t.Fatalf("number vs string must differ: %v", r.Diffs)
	}
}

func TestCompareIntegersExact(t *testing.T) {
	o := defaultOptions()
	for _, c := range []struct {
		a, b string
		want int
	}{
		{`[12345678901234567]`, `[12345678901234568]`, 1},
		{`[1000000]`, `[1000001]`, 1},
		{`[1000000]`, `[1000000]`, 0},
		{`[1000000]`, `[1000000.0]`, 0},
		{`[1000000.0]`, `[1000000.5]`, 0},
		{`[0]`, `[1e-20]`, 0},
	} {
		if r := diff(t, c.a, c.b, o); r.Count != c.want {
			t.Errorf("%s vs %s: %d differences, want %d: %v", c.a, c.b, r.Count, c.want, r.Diffs)
		}
	}
	if canonical(mustJSON(t, `[1000000001]`)) == canonical(mustJSON(t, `[1000000002]`)) {
		t.Error("canonical form must keep integers exact")
	}
	if canonical(mustJSON(t, `[5]`)) != canonical(mustJSON(t, `[5.0]`)) {
		t.Error("5 and 5.0 should share a canonical form")
	}
}

func TestCompareOrderOnlyReportedOnce(t *testing.T) {
	r := diff(t, `[{"id":1},{"id":2},{"id":3}]`, `[{"id":3},{"id":1},{"id":2}]`, defaultOptions())
	if r.Count != 1 || !strings.Contains(r.Diffs[0], "different order") {
		t.Fatalf("want one order difference, got %v", r.Diffs)
	}
	o := defaultOptions()
	o.Unordered = true
	if r := diff(t, `[{"id":1},{"id":2},{"id":3}]`, `[{"id":3},{"id":1},{"id":2}]`, o); r.Count != 0 {
		t.Fatalf("unordered: %v", r.Diffs)
	}
}

func TestCompareUnorderedNested(t *testing.T) {
	o := defaultOptions()
	o.Unordered = true
	a := `[{"g":"TP53","s":["b","a"]},{"g":"KRAS","s":[]}]`
	b := `[{"g":"KRAS","s":[]},{"g":"TP53","s":["a","b"]}]`
	if r := diff(t, a, b, o); r.Count != 0 {
		t.Fatalf("nested arrays sorted too: %v", r.Diffs)
	}
}

func TestCompareUnorderedAlignsByIdentity(t *testing.T) {
	o := defaultOptions()
	o.Unordered = true
	a := `[{"studyId":"b","count":1},{"studyId":"a","count":5}]`
	b := `[{"studyId":"a","count":9},{"studyId":"b","count":1}]`
	r := diff(t, a, b, o)
	if r.Count != 1 || !strings.Contains(r.Diffs[0], "[0].count: a=5 b=9") {
		t.Fatalf("records should line up by studyId: %v", r.Diffs)
	}
}

func TestCompareTiesKeepRunOrder(t *testing.T) {
	o := defaultOptions()
	o.Ties = []string{"g"}
	a := `[{"g":1,"p":"x"},{"g":1,"p":"y"},{"g":2,"p":"z"}]`
	if r := diff(t, a, `[{"g":1,"p":"y"},{"g":1,"p":"x"},{"g":2,"p":"z"}]`, o); r.Count != 0 {
		t.Fatalf("order within a tie is free: %v", r.Diffs)
	}
	if r := diff(t, a, `[{"g":2,"p":"z"},{"g":1,"p":"x"},{"g":1,"p":"y"}]`, o); r.Count != 1 {
		t.Fatalf("order of the tied runs must still match: %v", r.Diffs)
	}
}

func TestCompareUnorderedKeys(t *testing.T) {
	o := defaultOptions()
	o.UnorderedKeys = map[string]bool{"sampleIds": true}
	a := `[{"id":"l1","sampleIds":["b","a"]},{"id":"l2","sampleIds":[]}]`
	if r := diff(t, a, `[{"id":"l1","sampleIds":["a","b"]},{"id":"l2","sampleIds":[]}]`, o); r.Count != 0 {
		t.Fatalf("sampleIds unordered: %v", r.Diffs)
	}
	if r := diff(t, a, `[{"id":"l2","sampleIds":[]},{"id":"l1","sampleIds":["a","b"]}]`, o); r.Count != 1 {
		t.Fatalf("outer list still ordered: %v", r.Diffs)
	}
}

func TestCompareLengthMismatchListsExtras(t *testing.T) {
	r := diff(t, `[{"id":1},{"id":2},{"id":4}]`, `[{"id":1},{"id":2}]`, defaultOptions())
	if r.Count != 2 || !strings.Contains(r.Diffs[0], "length a=3 b=2") || !strings.Contains(r.Diffs[1], `only in a: {"id":4}`) {
		t.Fatalf("got %v", r.Diffs)
	}
}

func TestCompareFieldDiffPaths(t *testing.T) {
	r := diff(t, `[{"id":1,"v":"x","extra":true}]`, `[{"id":1,"v":"y","more":null}]`, defaultOptions())
	want := []string{`$[0].extra: only in a (true)`, `$[0].more: only in b (null)`, `$[0].v: a="x" b="y"`}
	if r.Count != 3 {
		t.Fatalf("got %v", r.Diffs)
	}
	for i, w := range want {
		if strings.TrimPrefix(r.Diffs[i], "$") != strings.TrimPrefix(w, "$") {
			t.Errorf("diff %d: got %q want %q", i, r.Diffs[i], w)
		}
	}
}

func TestCompareNullIsMissingAndIgnore(t *testing.T) {
	o := defaultOptions()
	o.NullIsMissing = true
	o.Ignore = map[string]bool{"importDate": true}
	r := diff(t, `{"a":null,"importDate":"2024","b":[{"importDate":1,"k":2}]}`, `{"importDate":"2025","b":[{"k":2}]}`, o)
	if r.Count != 0 {
		t.Fatalf("got %v", r.Diffs)
	}
}

func TestCompareMaxDiffsCapsListNotCount(t *testing.T) {
	o := defaultOptions()
	o.MaxDiffs = 2
	r := diff(t, `[1,2,3,4]`, `[5,6,7,8]`, o)
	if r.Count != 4 || len(r.Diffs) != 2 {
		t.Fatalf("count %d diffs %v", r.Count, r.Diffs)
	}
}

func TestParseCorpus(t *testing.T) {
	src := `# comment
## studies unordered ignore=importDate,readPermission known="www is newer"
GET /api/studies?projection=SUMMARY

## mutations nullmissing
POST /api/mutations/fetch
{
  "entrezGeneIds": [7157]
}
`
	reqs, err := parseCorpus(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 {
		t.Fatalf("got %d requests", len(reqs))
	}
	s := reqs[0]
	if s.Name != "studies" || s.Method != "GET" || s.Path != "/api/studies?projection=SUMMARY" || s.Body != "" ||
		!s.Opts.Unordered || len(s.Opts.Ignore) != 2 || s.Opts.Known != "www is newer" {
		t.Fatalf("studies: %+v", s)
	}
	m := reqs[1]
	if m.Method != "POST" || !m.Opts.NullIsMissing || !strings.Contains(m.Body, `"entrezGeneIds": [7157]`) {
		t.Fatalf("mutations: %+v", m)
	}
	if _, err := parseCorpus(strings.NewReader("## a\nGET /x\n## a\nGET /y\n")); err == nil {
		t.Fatal("duplicate names must fail")
	}
	if reqs, err := parseCorpus(strings.NewReader("## a unordered=sampleIds ties=g,h\nGET /x\n")); err != nil ||
		len(reqs[0].Opts.UnorderedKeys) != 1 || len(reqs[0].Opts.Ties) != 2 {
		t.Fatalf("keyed options: %+v %v", reqs, err)
	}
	if _, err := parseCorpus(strings.NewReader("## a bogus\nGET /x\n")); err == nil {
		t.Fatal("unknown option must fail")
	}
	if reqs, err := parseCorpus(strings.NewReader("## a unordered known-if-empty=\"no rows, Java's \" ignore=b\nGET /x\n")); err != nil ||
		reqs[0].Opts.KnownIfEmpty != "no rows, Java's " || reqs[0].Opts.Known != "" || len(reqs[0].Opts.Ignore) != 1 {
		t.Fatalf("known-if-empty: %+v %v", reqs, err)
	}
	if _, err := parseCorpus(strings.NewReader("## a known-if-empty=\"open\nGET /x\n")); err == nil {
		t.Fatal("unterminated known-if-empty must fail")
	}
	if reqs, err := parseCorpus(strings.NewReader("## a known-if-b-fails=\"Java's 500\" unordered\nGET /x\n")); err != nil ||
		reqs[0].Opts.KnownIfBFails != "Java's 500" || reqs[0].Opts.Known != "" || !reqs[0].Opts.Unordered {
		t.Fatalf("known-if-b-fails: %+v %v", reqs, err)
	}
}

func TestCompareResponsesOutcomes(t *testing.T) {
	o := defaultOptions()
	rq := request{Name: "x"}
	if r := compareResponses(rq, response{Status: 200, Body: []byte(`{"a":1}`)}, response{Status: 200, Body: []byte(`{"a":1}`)}, o); r.Outcome != identical {
		t.Fatalf("got %+v", r)
	}
	if r := compareResponses(rq, response{Status: 200, Body: []byte(`{}`)}, response{Status: 400, Body: []byte(`{}`)}, o); r.Outcome != status {
		t.Fatalf("got %+v", r)
	}
	rq.Opts.Known = "reason"
	if r := compareResponses(rq, response{Status: 200, Body: []byte(`{"a":1}`)}, response{Status: 200, Body: []byte(`{"a":2}`)}, o); r.Outcome != known {
		t.Fatalf("got %+v", r)
	}

	rq.Opts.Known, rq.Opts.KnownIfEmpty = "", "only when A is empty"
	for a, want := range map[string]string{"[]": known, " [ ]\n": known, `[{"a":1}]`: differs, `{}`: differs} {
		r := compareResponses(rq, response{Status: 200, Body: []byte(a)}, response{Status: 200, Body: []byte(`[{"a":2}]`)}, o)
		if r.Outcome != want || (want == known && r.Known != "only when A is empty") {
			t.Errorf("a=%q: got %+v, want %s", a, r, want)
		}
	}

	rq.Opts.KnownIfEmpty, rq.Opts.KnownIfBFails = "", "only when B fails"
	for _, c := range []struct {
		a, b int
		want string
	}{
		{200, 500, known}, {200, 400, known}, {204, 404, known},
		{200, 502, status}, {200, 503, status}, {400, 500, status}, {500, 200, status}, {200, 302, status},
	} {
		r := compareResponses(rq, response{Status: c.a, Body: []byte(`[]`)}, response{Status: c.b, Body: []byte(`{}`)}, o)
		if r.Outcome != c.want || (c.want == known && r.Known != "only when B fails") {
			t.Errorf("a=%d b=%d: got %+v, want %s", c.a, c.b, r, c.want)
		}
	}
	if r := compareResponses(rq, response{Status: 200, Body: []byte(`[1]`)}, response{Status: 200, Body: []byte(`[2]`)}, o); r.Outcome != differs {
		t.Errorf("same status: got %+v, want %s", r, differs)
	}
}

func TestTransient(t *testing.T) {
	for _, c := range []struct {
		r    result
		want bool
	}{
		{result{Outcome: failed}, true},
		{result{Outcome: status, StatusA: 502, StatusB: 200}, true},
		{result{Outcome: status, StatusA: 200, StatusB: 504}, true},
		{result{Outcome: status, StatusA: 500, StatusB: 200}, false},
		{result{Outcome: status, StatusA: 200, StatusB: 500}, true},
		{result{Outcome: status, StatusA: 404, StatusB: 500}, false},
		{result{Outcome: differs, StatusA: 200, StatusB: 200}, false},
		{result{Outcome: known, StatusA: 503, StatusB: 200}, false},
	} {
		if got := transient(c.r); got != c.want {
			t.Errorf("transient(%+v) = %v, want %v", c.r, got, c.want)
		}
	}
}

func TestSettleJavaFailed(t *testing.T) {
	for _, c := range []struct {
		r    result
		want string
	}{
		{result{Outcome: status, StatusA: 200, StatusB: 500}, javaFailed},
		{result{Outcome: status, StatusA: 200, StatusB: 504}, javaFailed},
		{result{Outcome: status, StatusA: 500, StatusB: 200}, status},
		{result{Outcome: status, StatusA: 200, StatusB: 404}, status},
		{result{Outcome: known, StatusA: 200, StatusB: 500}, known},
	} {
		if got := settleJavaFailed(c.r).Outcome; got != c.want {
			t.Errorf("settleJavaFailed(%+v) = %s, want %s", c.r, got, c.want)
		}
	}
}

func TestKnownIfBEmpty(t *testing.T) {
	rq := request{Name: "r", Opts: requestOptions{KnownIfBEmpty: "interceptor"}}
	var o compareOptions
	for _, c := range []struct {
		a, b response
		want string
	}{
		{response{Status: 200, Body: []byte(`[1]`)}, response{Status: 200, Body: []byte(``)}, known},
		{response{Status: 400, Body: []byte(`{"message":"x"}`)}, response{Status: 200, Body: []byte("\n")}, known},
		{response{Status: 200, Body: []byte(`[1]`)}, response{Status: 200, Body: []byte(`[]`)}, differs},
		{response{Status: 400, Body: []byte(`{}`)}, response{Status: 500, Body: []byte(``)}, status},
	} {
		if r := compareResponses(rq, c.a, c.b, o); r.Outcome != c.want {
			t.Errorf("a=%d %q b=%d %q: %s, want %s", c.a.Status, c.a.Body, c.b.Status, c.b.Body, r.Outcome, c.want)
		}
	}
}

func TestKnownIfSubset(t *testing.T) {
	prev := streamAbove
	defer func() { streamAbove = prev }()
	for _, c := range []struct {
		name       string
		opts       requestOptions
		a, b, want string
	}{
		{"a in b", requestOptions{KnownIfASubset: "x"}, `[{"p":1},{"p":2}]`, `[{"p":3},{"p":2},{"p":1}]`, known},
		{"a in b, a empty", requestOptions{KnownIfASubset: "x"}, `[]`, `[{"p":1}]`, known},
		{"a not in b", requestOptions{KnownIfASubset: "x"}, `[{"p":1},{"p":4}]`, `[{"p":3},{"p":2},{"p":1}]`, differs},
		{"b in a, wrong side", requestOptions{KnownIfASubset: "x"}, `[{"p":3},{"p":2},{"p":1}]`, `[{"p":1}]`, differs},
		{"same length", requestOptions{KnownIfASubset: "x"}, `[{"p":1}]`, `[{"p":2}]`, differs},
		{"nested", requestOptions{KnownIfASubset: "x"}, `{"r":[{"p":1}]}`, `{"r":[{"p":1},{"p":2}]}`, differs},
		{"b in a", requestOptions{KnownIfBSubset: "x"}, `[{"g":"A","n":1},{"g":"B","n":1}]`, `[{"g":"A","n":1}]`, known},
		{"b not in a", requestOptions{KnownIfBSubset: "x"}, `[{"g":"A","n":1},{"g":"B","n":1}]`, `[{"g":"A","n":2}]`, differs},
		{"a in b, b-subset option", requestOptions{KnownIfBSubset: "x"}, `[{"p":1}]`, `[{"p":1},{"p":2}]`, differs},
	} {
		c.opts.Unordered = true
		rq := request{Name: c.name, Opts: c.opts}
		ra, rb := response{Status: 200, Body: []byte(c.a)}, response{Status: 200, Body: []byte(c.b)}
		for _, above := range []int{1 << 30, 0} {
			streamAbove = above
			if r := compareResponses(rq, ra, rb, defaultOptions()); r.Outcome != c.want {
				t.Errorf("%s (stream above %d): %s %q, want %s", c.name, above, r.Outcome, r.Diffs, c.want)
			}
		}
	}
}

func TestKnownIfSameSortValues(t *testing.T) {
	table := func(rows ...string) string {
		return `{"byUniqueSampleKey":{` + strings.Join(rows, ",") + `}}`
	}
	row := func(key, sample, value string) string {
		return `"` + key + `":[{"sampleId":"` + sample + `","clinicalAttributeId":"AGE","value":"` + value + `"},` +
			`{"sampleId":"` + sample + `","clinicalAttributeId":"SEX","value":"F"}]`
	}
	prow := func(key, sample, patient string, attrs int) string {
		rows := make([]string, attrs)
		for i := range rows {
			rows[i] = `{"sampleId":"` + sample + `","patientId":"` + patient + `","clinicalAttributeId":"A` + strconv.Itoa(i) + `"}`
		}
		return `"` + key + `":[` + strings.Join(rows, ",") + `]`
	}
	for _, c := range []struct {
		name       string
		opts       requestOptions
		a, b, want string
	}{
		{"once: tied patient's other sample with another number of rows", requestOptions{SortValues: "patientId:once"},
			table(prow("k1", "s1", "P-1", 3), prow("k2", "s2", "P-2", 2)), table(prow("k1", "s1", "P-1", 3), prow("k3", "s3", "P-2", 5)), known},
		{"once: another patient", requestOptions{SortValues: "patientId:once"},
			table(prow("k1", "s1", "P-1", 3), prow("k2", "s2", "P-2", 2)), table(prow("k1", "s1", "P-1", 3), prow("k3", "s3", "P-3", 2)), differs},
		{"tied samples swapped at the boundary", requestOptions{SortValues: "value:clinicalAttributeId=AGE"},
			table(row("k1", "s1", "5"), row("k2", "s2", "7")), table(row("k1", "s1", "5"), row("k3", "s3", "7")), known},
		{"other sort value", requestOptions{SortValues: "value:clinicalAttributeId=AGE"},
			table(row("k1", "s1", "5"), row("k2", "s2", "7")), table(row("k1", "s1", "5"), row("k3", "s3", "8")), differs},
		{"fewer rows", requestOptions{SortValues: "value:clinicalAttributeId=AGE"},
			table(row("k1", "s1", "5"), row("k2", "s2", "7")), table(row("k1", "s1", "5")), differs},
		{"ignores the other attribute", requestOptions{SortValues: "value:clinicalAttributeId=SEX"},
			table(row("k1", "s1", "5")), table(row("k1", "s1", "6")), known},
		{"array in order", requestOptions{SortValues: "day"},
			`[{"day":1,"id":"a"},{"day":2,"id":"b"}]`, `[{"day":1,"id":"c"},{"day":2,"id":"d"}]`, known},
		{"array in another order", requestOptions{SortValues: "day"},
			`[{"day":1,"id":"a"},{"day":2,"id":"b"}]`, `[{"day":2,"id":"b"},{"day":1,"id":"a"}]`, differs},
		{"no value anywhere", requestOptions{SortValues: "day"},
			`[{"id":"a"}]`, `[{"id":"b"}]`, differs},
		{"option without a reason", requestOptions{},
			`[{"day":1,"id":"a"}]`, `[{"day":1,"id":"b"}]`, differs},
	} {
		if c.opts.SortValues != "" && c.name != "option without a reason" {
			c.opts.KnownIfSameSortValues = "x"
		}
		rq := request{Name: c.name, Opts: c.opts}
		ra, rb := response{Status: 200, Body: []byte(c.a)}, response{Status: 200, Body: []byte(c.b)}
		if r := compareResponses(rq, ra, rb, defaultOptions()); r.Outcome != c.want {
			t.Errorf("%s: %s %q, want %s", c.name, r.Outcome, r.Diffs, c.want)
		}
	}
	rq, err := parseHeader(`r sortvalues=value:clinicalAttributeId=AGE known-if-same-sort-values="ties"`)
	if err != nil || rq.Opts.SortValues != "value:clinicalAttributeId=AGE" || rq.Opts.KnownIfSameSortValues != "ties" {
		t.Errorf("parseHeader: %+v, %v", rq.Opts, err)
	}
	if _, err := parseHeader("r sortvalues=:x=y"); err == nil {
		t.Error("an empty key must be refused")
	}
}

func TestKnownIfSameSet(t *testing.T) {
	for _, c := range []struct {
		name, a, b, want string
	}{
		{"same items in another order", `[{"id":"a"},{"id":"b"}]`, `[{"id":"b"},{"id":"a"}]`, known},
		{"another item", `[{"id":"a"},{"id":"b"}]`, `[{"id":"a"},{"id":"c"}]`, differs},
		{"fewer items", `[{"id":"a"},{"id":"b"}]`, `[{"id":"a"}]`, differs},
		{"a changed value", `[{"id":"a","v":1}]`, `[{"id":"a","v":2}]`, differs},
	} {
		rq := request{Name: c.name, Opts: requestOptions{KnownIfSameSet: "x"}}
		ra, rb := response{Status: 200, Body: []byte(c.a)}, response{Status: 200, Body: []byte(c.b)}
		if r := compareResponses(rq, ra, rb, defaultOptions()); r.Outcome != c.want {
			t.Errorf("%s: %s %q, want %s", c.name, r.Outcome, r.Diffs, c.want)
		}
	}
	rq, err := parseHeader(`r known-if-same-set="order"`)
	if err != nil || rq.Opts.KnownIfSameSet != "order" {
		t.Errorf("parseHeader: %+v, %v", rq.Opts, err)
	}
}

func TestKnownIfSameShape(t *testing.T) {
	table := func(rows ...string) string {
		return `{"byUniqueSampleKey":{` + strings.Join(rows, ",") + `}}`
	}
	row := func(key, sample string) string {
		return `"` + key + `":[{"sampleId":"` + sample + `","clinicalAttributeId":"AGE","value":"1"}]`
	}
	for _, c := range []struct {
		name, a, b, want string
	}{
		{"other samples, same number", table(row("k1", "s1"), row("k2", "s2")), table(row("k1", "s1"), row("k3", "s3")), known},
		{"fewer samples", table(row("k1", "s1"), row("k2", "s2")), table(row("k1", "s1")), differs},
		{"another field set", table(row("k1", "s1")), `{"byUniqueSampleKey":{"k1":[{"sampleId":"s1","other":"x"}]}}`, differs},
		{"list of other items", `[{"id":"a","v":1},{"id":"b","v":2}]`, `[{"id":"a","v":1},{"id":"c","v":3}]`, known},
		{"list with fewer items", `[{"id":"a"},{"id":"b"}]`, `[{"id":"a"}]`, differs},
		{"list with another field set", `[{"id":"a"}]`, `[{"name":"b"}]`, differs},
		{"equal totals", `{"totalItems":5,"items":[{"id":"a"}]}`, `{"totalItems":5,"items":[{"id":"b"}]}`, known},
		{"another total", `{"totalItems":5,"items":[{"id":"a"}]}`, `{"totalItems":6,"items":[{"id":"b"}]}`, differs},
		{"scalar bodies", `1`, `2`, differs},
	} {
		rq := request{Name: c.name, Opts: requestOptions{KnownIfSameShape: "x"}}
		ra, rb := response{Status: 200, Body: []byte(c.a)}, response{Status: 200, Body: []byte(c.b)}
		if r := compareResponses(rq, ra, rb, defaultOptions()); r.Outcome != c.want {
			t.Errorf("%s: %s %q, want %s", c.name, r.Outcome, r.Diffs, c.want)
		}
	}
	rq, err := parseHeader(`r known-if-same-shape="page"`)
	if err != nil || rq.Opts.KnownIfSameShape != "page" {
		t.Errorf("parseHeader: %+v, %v", rq.Opts, err)
	}
}

func TestTransientGatewayStatuses(t *testing.T) {
	for _, c := range []struct {
		a, b int
		want bool
	}{
		{524, 200, true}, // Cloudflare: origin timed out
		{520, 200, true},
		{200, 503, true},
		{200, 500, true},
		{500, 200, false}, // a go 500 always shows
		{404, 200, false},
		{525, 200, false},
	} {
		r := result{Outcome: status, StatusA: c.a, StatusB: c.b}
		if got := transient(r); got != c.want {
			t.Errorf("transient(a=%d b=%d) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// reltol=key:tol compares the numbers a key holds with its own relative
// tolerance; other numbers keep the default one.
func TestKeyRelTol(t *testing.T) {
	rq, err := parseHeader("r reltol=pValue:1e-4")
	if err != nil || rq.Opts.KeyRelTol["pValue"] != 1e-4 {
		t.Fatalf("parse: %+v %v", rq.Opts, err)
	}
	a, _ := decodeJSON([]byte(`[{"pValue": 0.45, "mean": 0.1}]`))
	b, _ := decodeJSON([]byte(`[{"pValue": 0.450005, "mean": 0.1}]`))
	o := defaultOptions()
	if d := compareJSON(a, b, o); d.Count == 0 {
		t.Errorf("default tolerance accepts a 1e-5 difference")
	}
	o.KeyRelTol = rq.Opts.KeyRelTol
	if d := compareJSON(a, b, o); d.Count != 0 {
		t.Errorf("reltol: %v", d.Diffs)
	}
	c, _ := decodeJSON([]byte(`[{"pValue": 0.45, "mean": 0.100005}]`))
	if d := compareJSON(a, c, o); d.Count == 0 {
		t.Errorf("reltol loosened another key")
	}
	if _, err := parseHeader("r reltol=pValue:x"); err == nil {
		t.Errorf("bad reltol accepted")
	}
}

func TestFetchFailed(t *testing.T) {
	tooLarge := fmt.Errorf("%w: larger than 10 bytes (-max-body)", errTooLarge)
	other := errors.New("connection reset")
	for _, c := range []struct {
		errA, errB error
		want       string
	}{
		{nil, tooLarge, known},
		{tooLarge, tooLarge, known},
		{tooLarge, nil, failed},
		{other, tooLarge, failed},
		{nil, other, failed},
	} {
		if got := fetchFailed("r", 200, c.errA, c.errB).Outcome; got != c.want {
			t.Errorf("a %v, b %v: %s, want %s", c.errA, c.errB, got, c.want)
		}
	}
}

// TestKnownIfNAMultiple checks the NA-bin option: accepted only when every
// difference is an NA bin whose count in B is a whole multiple of A's.
func TestKnownIfNAMultiple(t *testing.T) {
	const bin = `{"attributeId":"X","start":1,"end":2,"count":3}`
	na := func(n int) string { return fmt.Sprintf(`{"attributeId":"X","specialValue":"NA","count":%d}`, n) }
	for _, c := range []struct {
		name, a, b, want string
	}{
		{"doubled", "[" + bin + "," + na(23) + "]", "[" + bin + "," + na(46) + "]", known},
		{"tripled", "[" + na(5) + "]", "[" + na(15) + "]", known},
		{"not a multiple", "[" + bin + "," + na(23) + "]", "[" + bin + "," + na(47) + "]", differs},
		{"smaller", "[" + na(46) + "]", "[" + na(23) + "]", differs},
		{"another bin too", "[" + bin + "," + na(2) + "]", `[{"attributeId":"X","start":1,"end":2,"count":4},` + na(4) + "]", differs},
		{"other attribute", "[" + na(2) + "]", `[{"attributeId":"Y","specialValue":"NA","count":4}]`, differs},
		{"lengths", "[" + na(2) + "]", "[" + na(4) + "," + bin + "]", differs},
	} {
		rq := request{Name: c.name, Opts: requestOptions{KnownIfNAMultiple: "x"}}
		ra, rb := response{Status: 200, Body: []byte(c.a)}, response{Status: 200, Body: []byte(c.b)}
		if r := compareResponses(rq, ra, rb, defaultOptions()); r.Outcome != c.want {
			t.Errorf("%s: %s %q, want %s", c.name, r.Outcome, r.Diffs, c.want)
		}
	}
	if _, err := parseHeader(`n known-if-na-multiple="Java adds NA per study"`); err != nil {
		t.Error(err)
	}
}

// TestCloudflareScriptIgnored checks that HTML pages differing only by the
// script Cloudflare adds are identical.
func TestCloudflareScriptIgnored(t *testing.T) {
	page := "<html><body>x\n  %s</body></html>"
	cf := `<script>(function(){function c(){var b=a.contentDocument;if(b){var d=b.createElement('script');d.innerHTML="window.__CF$cv$params={r:'a5a7',t:'MTc5'};var u='/cdn-cgi/challenge-platform/scripts/jsd/main.js';";}}})();</script>`
	rq := request{Name: "html"}
	a := response{Status: 200, Body: []byte(fmt.Sprintf(page, cf))}
	if r := compareResponses(rq, a, response{Status: 200, Body: []byte(fmt.Sprintf(page, ""))}, defaultOptions()); r.Outcome != identical {
		t.Errorf("with Cloudflare's script: %s %v", r.Outcome, r.Diffs)
	}
	if r := compareResponses(rq, a, response{Status: 200, Body: []byte(fmt.Sprintf(page, "<p>y</p>"))}, defaultOptions()); r.Outcome == identical {
		t.Error("another difference was hidden")
	}
}

// The default tolerance accepts a float rounded one step differently.
func TestDefaultTolFloat32(t *testing.T) {
	a, _ := decodeJSON([]byte(`[{"value": 0.123456789}]`))
	b, _ := decodeJSON([]byte(`[{"value": 0.12345679104328156}]`))
	if d := compareJSON(a, b, defaultOptions()); d.Count != 0 {
		t.Errorf("float32 rounding counted: %v", d.Diffs)
	}
}
