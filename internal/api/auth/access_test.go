package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
)

func TestAuthorities(t *testing.T) {
	u := core.User{Roles: []string{"ROLE_cbioportal:study_a", "cbioportal:Group1", "other:study_b", "study_c"}}
	byApp := accessPolicy{appName: "cbioportal", filterByAppName: true, alwaysShowGroup: "public"}
	got := byApp.authorities(u)
	for _, want := range []string{"STUDY_A", "GROUP1", "PUBLIC"} {
		if !got[want] {
			t.Errorf("filter by app name: missing %s in %v", want, got)
		}
	}
	if got["STUDY_B"] || got["STUDY_C"] || len(got) != 3 {
		t.Errorf("filter by app name: unexpected %v", got)
	}
	all := accessPolicy{appName: "cbioportal"}.authorities(u)
	if !all["CBIOPORTAL:STUDY_A"] || !all["STUDY_C"] || !all["OTHER:STUDY_B"] {
		t.Errorf("no app name filter: %v", all)
	}
}

func TestCanRead(t *testing.T) {
	auth := func(a ...string) map[string]bool {
		m := map[string]bool{}
		for _, x := range a {
			m[x] = true
		}
		return m
	}
	cases := []struct {
		auth          map[string]bool
		study, groups string
		want          bool
	}{
		{auth("STUDY_A"), "study_a", "", true},
		{auth("STUDY_A"), "study_b", "", false},
		{auth("ALL"), "anything", "", true},
		{auth(), "all", "", true},
		{auth("ALL_TCGA"), "brca_tcga", "", true},
		{auth("ALL_TCGA"), "brca_tcga_pub", "", false},
		{auth("ALL_NCI_TARGET"), "aml_target", "", true},
		{auth("ALL_NCI_TARGET"), "all_target_phase2", "", true},
		{auth("PUBLIC"), "study_x", "PUBLIC;GDAC", true},
		{auth("GDAC"), "study_x", " public ; gdac ", true},
		{auth("SU2C"), "study_x", "PUBLIC;GDAC", false},
	}
	for _, c := range cases {
		if got := canRead(c.auth, c.study, c.groups); got != c.want {
			t.Errorf("canRead(%v, %q, %q) = %v, want %v", c.auth, c.study, c.groups, got, c.want)
		}
	}
}

// join renders targets as "studies|profiles|lists", each sorted.
func (t targets) String() string {
	j := func(x []string) string {
		x = slices.Clone(x)
		slices.Sort(x)
		return strings.Join(slices.Compact(x), ",")
	}
	return j(t.studies) + "|" + j(t.profiles) + "|" + j(t.lists)
}

func TestBodyTargets(t *testing.T) {
	for name, c := range map[string]struct{ path, body, want string }{
		"nested filters": {"/api/samples/fetch", `{"sampleIdentifiers":[{"studyId":"s1","sampleId":"x"}],
			"studyViewFilter":{"studyIds":["s2"]},"molecularProfileIds":["p1"],"sampleListIds":["l1"],
			"molecularProfileCaseIdentifiers":[{"molecularProfileId":"p2","caseId":"c"}]}`, "s1,s2|p1,p2|l1"},
		"studies fetch":     {"/api/studies/fetch", `["s1","s2"]`, "s1,s2||"},
		"genes are no ids":  {"/api/genes/fetch", `["TP53"]`, "||"},
		"upper case keys":   {"/api/samples/fetch", `{"STUDYIDS":["s1"],"MolecularProfileIds":["p1"],"SAMPLELISTID":"l1"}`, "s1|p1|l1"},
		"mixed case nested": {"/api/x", `{"a":{"StudyId":"s3"}}`, "s3||"},
		"geneticProfileId":  {"/api/x", `{"geneticProfileId":"p9"}`, "|p9|"},
		"clinical attrs":    {"/api/clinical-attributes/fetch", `["s1","s2"]`, "s1,s2||"},
		"resource defs":     {"/api/resource-definitions/fetch", `["s1"]`, "s1||"},
		"namespace attrs":   {"/api/namespace-attributes/fetch", `["s1"]`, "s1||"},
		"display patient":   {"/api/treatments/display-patient", `["s1"]`, "s1||"},
		"display sample":    {"/api/treatments/display-sample", `["s1"]`, "s1||"},
		"sample lists":      {"/api/sample-lists/fetch", `["l1","l2"]`, "||l1,l2"},
		"driver report":     {"/api/custom-driver-annotation-report/fetch", `["p1"]`, "|p1|"},
		"unique sample keys": {"/api/samples/fetch", `{"uniqueSampleKeys":["` + core.UniqueKey("s7", "S1") +
			`"],"uniquePatientKeys":["` + core.UniqueKey("s8", "P1") + `"]}`, "s7,s8||"},
		"undecodable key": {"/api/samples/fetch", `{"uniqueSampleKeys":["!!"]}`, "||"},
	} {
		if got := bodyTargets(c.path, []byte(c.body)).String(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestQueryTargets(t *testing.T) {
	for query, want := range map[string]string{
		"studyId=s1": "s1||",
		"molecularProfileIdA=p1&molecularProfileIdB=p2": "|p1,p2|",
		"geneticProfileId=p3&sampleListId=l1":           "|p3|l1",
		"STUDYID=s4":                                    "s4||",
		"pageSize=10&keyword=x":                         "||",
	} {
		q, _ := url.ParseQuery(query)
		if got := queryTargets(q).String(); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
}

func TestPathTargets(t *testing.T) {
	for path, want := range map[string]string{
		"GET /api/studies/s1":                                      "s1||",
		"GET /api/studies/s1/samples":                              "s1||",
		"POST /api/studies/fetch":                                  "||",
		"GET /api/molecular-profiles/p1/mutations":                 "|p1|",
		"POST /api/molecular-profiles/fetch":                       "||",
		"GET /api/sample-lists/l1/sample-ids":                      "||l1",
		"GET /export/study/s9.zip":                                 "s9||",
		"GET /api/genes/TP53":                                      "||",
		"GET /api/studies/meta":                                    "||",
		"GET /api/generic-assay-data/p1/generic-assay/g":           "|p1|",
		"POST /api/generic_assay_data/p1/fetch":                    "|p1|",
		"GET /api/generic-assay-meta/p1":                           "|p1|",
		"POST /api/genetic-profiles/p1/geneset-genetic-data/fetch": "|p1|",
	} {
		method, p, _ := strings.Cut(path, " ")
		if got := pathTargets(method, apiPath(httptest.NewRequest(method, p, nil))).String(); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

func TestGuardedPage(t *testing.T) {
	for p, want := range map[string]bool{
		"/export/study/s1.zip": true, "/sitemap_study.xml": true, "/sitemap_index.xml": true,
		"/robots.txt": false, "/study/summary": false,
	} {
		if guardedPage(p) != want {
			t.Errorf("guardedPage(%q) = %v", p, !want)
		}
	}
}

// TestAPIPath checks that the /api/legacy/ and /api/not-ready-yet/ aliases
// are checked as the endpoints they reach: they serve the same data, so
// naming a study through an alias must be refused just the same.
func TestAPIPath(t *testing.T) {
	for alias, want := range map[string]string{
		"/api/legacy/studies/brca_tcga":   "/api/studies/brca_tcga",
		"/api/legacy/studies/fetch":       "/api/studies/fetch",
		"/api/not-ready-yet/sample-lists": "/api/sample-lists",
		"/api/studies":                    "/api/studies",
	} {
		if got := apiPath(httptest.NewRequest("GET", alias, nil)); got != want {
			t.Errorf("apiPath(%q) = %q, want %q", alias, got, want)
		}
	}
	if s := pathTargets("GET", apiPath(httptest.NewRequest("GET", "/api/legacy/studies/brca_tcga", nil))).studies; strings.Join(s, ",") != "brca_tcga" {
		t.Errorf("study of a legacy alias path: %v", s)
	}
	if s := bodyTargets(apiPath(httptest.NewRequest("POST", "/api/legacy/studies/fetch", nil)), []byte(`["s1"]`)).studies; strings.Join(s, ",") != "s1" {
		t.Errorf("studies of a legacy fetch body: %v", s)
	}
}

// TestMetaCounted checks which requests answer with a count the caller's
// readable studies decide, rather than with records that are filtered.
func TestMetaCounted(t *testing.T) {
	for _, c := range []struct {
		path, projection string
		want             bool
	}{
		{"/api/studies/meta", "", true},
		{"/api/studies", "META", true},
		{"/api/studies", "meta", true},
		{"/api/samples", "META", true},
		{"/api/clinical-attributes", "META", true},
		{"/api/studies", "SUMMARY", false},
		{"/api/studies", "", false},
		{"/api/genes", "META", false},
	} {
		if got := metaCounted(c.path, c.projection); got != c.want {
			t.Errorf("metaCounted(%q, %q) = %v, want %v", c.path, c.projection, got, c.want)
		}
	}
}

// TestGroupFilterStudies checks that the studies of a group comparison body
// and of a multi-study clinical data body are found, so a group naming a
// study the caller may not read is refused (Java's
// CancerStudyPermissionEvaluator denies these filter types outright when it
// cannot tell their studies).
func TestGroupFilterStudies(t *testing.T) {
	s := bodyTargets("/api/clinical-data-enrichments/fetch", []byte(
		`{"groups":[{"name":"a","sampleIdentifiers":[{"studyId":"s1","sampleId":"x"}]},
		{"name":"b","sampleIdentifiers":[{"studyId":"s2","sampleId":"y"}]}]}`)).studies
	slices.Sort(s)
	if strings.Join(s, ",") != "s1,s2" {
		t.Errorf("group filter studies: %v", s)
	}
	s = bodyTargets("/api/clinical-data/fetch", []byte(
		`{"attributeIds":["AGE"],"identifiers":[{"studyId":"s1","entityId":"p1"}]}`)).studies
	if strings.Join(s, ",") != "s1" {
		t.Errorf("multi-study clinical data filter studies: %v", s)
	}
}

func TestFilterByStudy(t *testing.T) {
	body := []byte(`[{"studyId":"a","readPermission":true,"z":1},{"studyId":"b","readPermission":true,"z":2},{"name":"no study"}]`)
	readable := func(s string) bool { return s == "a" }
	h := http.Header{"Total-Count": {"3"}}
	if got := string(filterByStudy(body, studyFilter{readable: readable, studies: true}, h)); got != `[{"studyId":"a","readPermission":true,"z":1},{"name":"no study"}]` {
		t.Errorf("filtered: %s", got)
	}
	if h.Get("total-count") != "2" {
		t.Errorf("total-count %q", h.Get("total-count"))
	}
	got := string(filterByStudy(body, studyFilter{readable: readable, keepAll: true, studies: true}, http.Header{}))
	if got != `[{"studyId":"a","readPermission":true,"z":1},{"studyId":"b","readPermission":false,"z":2},{"name":"no study"}]` {
		t.Errorf("show unauthorized: %s", got)
	}
}

func TestFilterByStudyListIDs(t *testing.T) {
	body := []byte(`[{"sampleListId":"a_all"},{"sampleListId":"b_all"},{"sampleListId":"virtual"}]`)
	f := studyFilter{
		readable: func(s string) bool { return s == "a" },
		lists:    map[string][]string{"a_all": {"a"}, "b_all": {"b"}},
	}
	if got := string(filterByStudy(body, f, http.Header{})); got != `[{"sampleListId":"a_all"},{"sampleListId":"virtual"}]` {
		t.Errorf("sample list ids of unreadable studies kept: %s", got)
	}
}

func TestStudyIndexReadable(t *testing.T) {
	idx := studyIndex{
		groups:   map[string]string{"a": "PUBLIC", "b": "PRIVATE"},
		profiles: map[string][]string{"b_mutations": {"b"}, "shared": {"a", "b"}},
		lists:    map[string][]string{"b_all": {"b"}},
	}
	auth := map[string]bool{"PUBLIC": true}
	if !idx.readable(auth, targets{studies: []string{"a", "virtual_study_id"}}) {
		t.Error("readable study (and an unknown id) refused")
	}
	for _, tg := range []targets{
		{studies: []string{"b"}},
		{profiles: []string{"b_mutations"}},
		{profiles: []string{"shared"}},
		{lists: []string{"b_all"}},
	} {
		if idx.readable(auth, tg) {
			t.Errorf("unreadable study allowed: %+v", tg)
		}
	}
}
