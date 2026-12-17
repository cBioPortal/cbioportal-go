package auth

import (
	"bufio"
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
)

// Study-level authorization under authenticate=oauth2 (and optional_oauth2
// with security.method_authorization_enabled=true), following the Java
// portal's CancerStudyPermissionEvaluator:
//
//   - A user's authorities are their roles, uppercased; with
//     filter_groups_by_appname only roles prefixed "<app.name>:" count (the
//     prefix removed). always_show_study_group is an authority of everyone.
//   - A study is readable with authority ALL; ALL_TCGA (ids ending _TCGA);
//     ALL_NCI_TARGET (ids ending _TARGET); any of the study's groups
//     (cancer_study.groups, ';'-separated); or the study id itself.
//   - Requests naming an unreadable study get 403: by study, molecular
//     profile or sample list id in the path, in the query, or in a POST body
//     (key names match without regard to case, as the handlers' JSON
//     decoding does; a unique sample or patient key names its study); ids
//     that are not studies, profiles or lists (virtual studies) pass, as in
//     Java. The study export and the sitemaps are checked like the API.
//   - Study, profile, sample list, patient, sample and clinical attribute
//     lists leave unreadable studies out; GET /api/studies keeps them when
//     skin.home_page.show_unauthorized_studies is on, with readPermission
//     false.

type accessPolicy struct {
	appName          string
	filterByAppName  bool
	alwaysShowGroup  string
	showUnauthorized bool
	// anonymous applies the policy to requests without a user too, with
	// always_show_study_group as their only authority (optional_oauth2 with
	// security.method_authorization_enabled).
	anonymous bool
}

func newAccessPolicy(props map[string]string) accessPolicy {
	flag := func(k string, def bool) bool {
		v := strings.TrimSpace(props[k])
		if v == "" {
			return def
		}
		b, err := strconv.ParseBool(v)
		return err == nil && b
	}
	return accessPolicy{
		appName:          strings.TrimSpace(props["app.name"]),
		filterByAppName:  flag("filter_groups_by_appname", true),
		alwaysShowGroup:  strings.TrimSpace(props["always_show_study_group"]),
		showUnauthorized: flag("skin.home_page.show_unauthorized_studies", false),
	}
}

// authorities are the user's study-access groups, uppercased.
func (p accessPolicy) authorities(u core.User) map[string]bool {
	app := strings.ToUpper(p.appName)
	if app == "" {
		app = "PUBLIC_PORTAL"
	}
	out := map[string]bool{}
	for _, role := range u.Roles {
		role = strings.TrimPrefix(role, "ROLE_")
		up := strings.ToUpper(role)
		if p.filterByAppName {
			rest, ok := strings.CutPrefix(up, app+":")
			if !ok {
				continue
			}
			up = rest
		}
		if up != "" {
			out[up] = true
		}
	}
	if p.alwaysShowGroup != "" {
		out[strings.ToUpper(p.alwaysShowGroup)] = true
	}
	return out
}

// canRead reports whether authorities grant the study with the given groups.
func canRead(auth map[string]bool, studyID, groups string) bool {
	id := strings.ToUpper(studyID)
	switch {
	case id == "ALL", auth["ALL"]:
		return true
	case auth["ALL_TCGA"] && strings.HasSuffix(id, "_TCGA"):
		return true
	case auth["ALL_NCI_TARGET"] && (strings.HasSuffix(id, "_TARGET") || id == "ALL_TARGET_PHASE1" || id == "ALL_TARGET_PHASE2"):
		return true
	}
	for _, g := range strings.Split(groups, ";") {
		if g = strings.ToUpper(strings.TrimSpace(g)); g != "" && auth[g] {
			return true
		}
	}
	return auth[id]
}

// studyIndex maps studies, molecular profiles and sample lists to their
// study, with each study's groups.
type studyIndex struct {
	groups   map[string]string   // study id -> groups
	profiles map[string][]string // profile id -> study ids
	lists    map[string][]string // sample list id -> study ids
}

func (s Server) studyIndex() (studyIndex, error) {
	idx := studyIndex{map[string]string{}, map[string][]string{}, map[string][]string{}}
	groups, err := core.CachedQuery[struct {
		K string `json:"k"`
		V string `json:"v"`
	}](s.State, "SELECT study_id AS k, ifNull(groups, '') AS v FROM cancer_study")
	if err != nil {
		return idx, err
	}
	for _, r := range groups {
		idx.groups[r.K] = r.V
	}
	for _, q := range []struct {
		dst map[string][]string
		sql string
	}{
		{idx.profiles, "SELECT molecular_profile_id AS k, groupUniqArray(study_id) AS v FROM molecular_profile GROUP BY k"},
		{idx.lists, "SELECT list_id AS k, groupUniqArray(study_id) AS v FROM " + core.AcrossStudies.Rows(core.ParamsBinder{}, core.TSampleList) + " GROUP BY k"},
	} {
		rows, err := core.CachedQuery[struct {
			K string   `json:"k"`
			V []string `json:"v"`
		}](s.State, q.sql)
		if err != nil {
			return idx, err
		}
		for _, r := range rows {
			q.dst[r.K] = r.V
		}
	}
	return idx, nil
}

// readable reports whether the user may read every study the targets name.
func (idx studyIndex) readable(auth map[string]bool, t targets) bool {
	check := func(study string) bool {
		groups, ok := idx.groups[study]
		return !ok || canRead(auth, study, groups)
	}
	for _, id := range t.studies {
		if !check(id) {
			return false
		}
	}
	for _, id := range t.profiles {
		if slices.ContainsFunc(idx.profiles[id], func(st string) bool { return !check(st) }) {
			return false
		}
	}
	for _, id := range t.lists {
		if slices.ContainsFunc(idx.lists[id], func(st string) bool { return !check(st) }) {
			return false
		}
	}
	return true
}

// filteredLists are the GET list endpoints that leave out unreadable studies.
var filteredLists = map[string]bool{
	"/api/studies": true, "/api/molecular-profiles": true, "/api/sample-lists": true,
	"/api/patients": true, "/api/samples": true, "/api/clinical-attributes": true,
}

// studyLists are the endpoints that list or count the studies themselves.
// With skin.home_page.show_unauthorized_studies they keep the studies the
// caller may not read, marked readPermission false where they have records.
var studyLists = map[string]bool{"/api/studies": true, "/api/studies/meta": true}

// readableStudies are the studies the authorities grant, for a count that
// filters on them.
func (idx studyIndex) readableStudies(auth map[string]bool) []string {
	out := make([]string, 0, len(idx.groups))
	for id, groups := range idx.groups {
		if canRead(auth, id, groups) {
			out = append(out, id)
		}
	}
	return out
}

// metaCounted reports whether a GET on the path answers with a count and no
// records: the studies endpoint that only counts, or a filtered list under
// projection=META. The count is then made over the studies the caller may
// read, since there are no records to filter.
func metaCounted(path, projection string) bool {
	return path == "/api/studies/meta" || (filteredLists[path] && strings.EqualFold(projection, "META"))
}

// apiPath is the /api/ path that serves the request: its own, or for a
// request on an /api/legacy/ or /api/not-ready-yet/ alias the path the alias
// is served by, so the alias is checked like the endpoint it reaches.
func apiPath(r *http.Request) string {
	if to, ok := core.APIAliasPath(r.URL.Path); ok {
		return to
	}
	return r.URL.Path
}

// guardedPage reports whether a non-API path serves study data: the study
// export and the sitemaps.
func guardedPage(p string) bool {
	return strings.HasPrefix(p, "/export/study/") || p == "/sitemap_study.xml" || p == "/sitemap_index.xml"
}

// studyAccess enforces the policy on API requests of logged-in users, and
// on the study export and sitemap pages.
func (s Server) studyAccess(policy accessPolicy, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := core.GetUser(r.Context())
		if (!ok && !policy.anonymous) || !(core.IsAPIPath(r.URL.Path) || guardedPage(r.URL.Path)) {
			next.ServeHTTP(w, r)
			return
		}
		idx, err := s.studyIndex()
		if err != nil {
			core.WriteError(w, http.StatusInternalServerError, "could not check study permissions")
			return
		}
		auth := policy.authorities(user)
		path := apiPath(r)
		t := pathTargets(r.Method, path)
		t.add(queryTargets(r.URL.Query()))
		if r.Method == http.MethodPost {
			t.add(bodyTargets(path, core.BufferedBody(r)))
		}
		if !idx.readable(auth, t) {
			core.ReadBody(r, nil)
			core.WriteError(w, http.StatusForbidden, "Access to the specified resource has been forbidden")
			return
		}
		readable := func(study string) bool {
			groups, ok := idx.groups[study]
			return !ok || canRead(auth, study, groups)
		}
		if path == "/sitemap_index.xml" {
			// The index advertises the studies an anonymous visitor may read.
			anon := policy.authorities(core.User{})
			r = core.WithStudyReadable(r, func(study string) bool {
				groups, ok := idx.groups[study]
				return !ok || canRead(anon, study, groups)
			})
			next.ServeHTTP(w, r)
			return
		}
		r = core.WithStudyReadable(r, readable)
		counting := metaCounted(path, r.URL.Query().Get("projection"))
		keepAll := studyLists[path] && policy.showUnauthorized
		if r.Method != http.MethodGet || !(filteredLists[path] || counting) {
			next.ServeHTTP(w, r)
			return
		}
		if counting {
			// A META answer has no records to filter, so the count is made
			// over the readable studies where it is made: the number must
			// be the one the list endpoint's records add up to.
			if !keepAll {
				r = core.WithMetaStudyFilter(r, core.NewMetaStudyFilter(idx.readableStudies(auth)))
			}
			next.ServeHTTP(w, r)
			return
		}
		f := studyFilter{readable: readable, keepAll: keepAll, studies: studyLists[path], lists: idx.lists}
		// A successful array is filtered element by element as it is
		// written, unless its total-count header must count the kept records.
		var bw *bufio.Writer
		rec := core.NewElementWriter(func(h http.Header) bool {
			if h.Get("total-count") != "" {
				return false
			}
			maps.Copy(w.Header(), h)
			w.Header().Del("Content-Length")
			w.WriteHeader(http.StatusOK)
			bw = bufio.NewWriterSize(w, 64<<10)
			bw.WriteByte('[')
			return true
		}, func(el []byte) error {
			f.record(bw, el)
			_, err := bw.Write(nil) // the error of an earlier write, if any
			return err
		})
		next.ServeHTTP(rec, r)
		if rec.Finish() {
			bw.WriteByte(']')
			bw.Flush()
			return
		}
		status := rec.Status
		body := rec.Raw.Bytes()
		if status == http.StatusOK {
			body = filterByStudy(body, f, rec.Header())
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(status)
		w.Write(body)
	})
}

// targets are the study, molecular profile and sample list ids a request
// names.
type targets struct{ studies, profiles, lists []string }

func (t *targets) add(o targets) {
	t.studies = append(t.studies, o.studies...)
	t.profiles = append(t.profiles, o.profiles...)
	t.lists = append(t.lists, o.lists...)
}

// addKey records the ids of a parameter or body field called key, when key
// names ids; it reports whether it does. Keys match without regard to case,
// as encoding/json matches fields; a unique sample or patient key (base64
// of "<id>:<studyId>") names its study.
func (t *targets) addKey(key string, ids ...string) bool {
	switch strings.ToLower(key) {
	case "studyid", "studyids":
		t.studies = append(t.studies, ids...)
	case "molecularprofileid", "molecularprofileids", "molecularprofileida", "molecularprofileidb", "geneticprofileid":
		t.profiles = append(t.profiles, ids...)
	case "samplelistid", "samplelistids":
		t.lists = append(t.lists, ids...)
	case "uniquesamplekey", "uniquesamplekeys", "uniquepatientkey", "uniquepatientkeys":
		for _, k := range ids {
			if study, _, ok := core.DecodeUniqueKey(k); ok {
				t.studies = append(t.studies, study)
			}
		}
	default:
		return false
	}
	return true
}

// queryTargets are the ids in a request's query parameters.
func queryTargets(q url.Values) (t targets) {
	for k, v := range q {
		t.addKey(k, v...)
	}
	return
}

// pathTargets are the study, profile and sample list ids in a path.
func pathTargets(method, path string) (t targets) {
	if file, ok := strings.CutPrefix(path, "/export/study/"); ok {
		t.studies = append(t.studies, strings.TrimSuffix(file, ".zip"))
		return
	}
	parts := strings.Split(strings.TrimPrefix(path, "/api/"), "/")
	if len(parts) < 2 || parts[1] == "" {
		return
	}
	id := parts[1]
	switch parts[0] {
	case "studies":
		if id == "meta" {
			return
		}
		if method == http.MethodPost && (id == "fetch" || id == "tags") {
			return
		}
		t.studies = append(t.studies, id)
	case "molecular-profiles", "genetic-profiles", "generic-assay-data", "generic_assay_data", "generic-assay-meta":
		if id != "fetch" {
			t.profiles = append(t.profiles, id)
		}
	case "sample-lists":
		if id != "fetch" {
			t.lists = append(t.lists, id)
		}
	}
	return
}

// bareArrays are the endpoints whose body is a JSON array of ids, and what
// the ids are.
var bareArrays = map[string]string{
	"/api/studies/fetch":                         "study",
	"/api/studies/tags/fetch":                    "study",
	"/api/clinical-attributes/fetch":             "study",
	"/api/resource-definitions/fetch":            "study",
	"/api/namespace-attributes/fetch":            "study",
	"/api/treatments/display-patient":            "study",
	"/api/treatments/display-sample":             "study",
	"/api/sample-lists/fetch":                    "list",
	"/api/custom-driver-annotation-report/fetch": "profile",
}

// bodyTargets collects the study, profile and sample list ids a POST body
// names, at any depth (filters nest them).
func bodyTargets(path string, body []byte) (t targets) {
	if len(bytes.TrimSpace(body)) == 0 {
		return
	}
	var v any
	if json.Unmarshal(body, &v) != nil {
		return
	}
	if arr, ok := v.([]any); ok && bareArrays[path] != "" {
		ids := appendStrings(nil, arr)
		switch bareArrays[path] {
		case "study":
			t.studies = ids
		case "list":
			t.lists = ids
		default:
			t.profiles = ids
		}
		return
	}
	var walk func(any)
	walk = func(n any) {
		switch n := n.(type) {
		case []any:
			for _, x := range n {
				walk(x)
			}
		case map[string]any:
			for k, x := range n {
				if !t.addKey(k, appendStrings(nil, x)...) {
					walk(x)
				}
			}
		}
	}
	walk(v)
	return
}

func appendStrings(dst []string, v any) []string {
	switch v := v.(type) {
	case string:
		return append(dst, v)
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				dst = append(dst, s)
			}
		}
	}
	return dst
}

// filterByStudy drops the records of unreadable studies from a JSON array,
// or with keepAll marks them readPermission false (study lists).
// Records keep their bytes, so field order is unchanged.
func filterByStudy(body []byte, f studyFilter, header http.Header) []byte {
	var records []json.RawMessage
	if json.Unmarshal(body, &records) != nil {
		return body
	}
	var out bytes.Buffer
	out.WriteByte('[')
	for _, rec := range records {
		f.record(&out, rec)
	}
	out.WriteByte(']')
	if header.Get("total-count") != "" {
		header.Set("total-count", strconv.Itoa(f.n))
	}
	return out.Bytes()
}

// studyFilter writes the records of a list that the user may read.
type studyFilter struct {
	readable func(string) bool
	// keepAll keeps unreadable records too; in study lists (studies) they
	// are marked readPermission false.
	keepAll, studies bool
	// lists maps a sample list id to its studies, for records that carry
	// the list id and no study id (the ID projection of sample lists).
	lists map[string][]string
	n     int // records written
}

// record writes rec to out, after a comma unless it is the first, when it
// is kept.
func (f *studyFilter) record(out core.ByteWriter, rec []byte) {
	var id struct {
		StudyID      string `json:"studyId"`
		SampleListID string `json:"sampleListId"`
	}
	json.Unmarshal(rec, &id)
	ok := true
	if id.StudyID != "" {
		ok = f.readable(id.StudyID)
	} else {
		ok = !slices.ContainsFunc(f.lists[id.SampleListID], func(st string) bool { return !f.readable(st) })
	}
	if !ok && !f.keepAll {
		return
	}
	if f.studies && !ok {
		rec = bytes.Replace(rec, []byte(`"readPermission":true`), []byte(`"readPermission":false`), 1)
	}
	if f.n > 0 {
		out.WriteByte(',')
	}
	out.Write(rec)
	f.n++
}
