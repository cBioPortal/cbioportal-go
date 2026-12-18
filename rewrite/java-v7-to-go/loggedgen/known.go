package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"regexp"
	"strings"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
)

// expectation is the comparison setting of logged requests whose difference
// from production is expected: options appended to the corpus header (an
// ignore list, known="reason", known-if-empty="reason",
// known-if-b-fails="reason", known-if-a-subset="reason",
// known-if-b-subset="reason", known-if-na-multiple="reason" or
// known-if-mixed-level="reason") and, for ignored
// keys, a comment with the reason.
type expectation struct {
	match   func(method, path string, query url.Values, body string) bool
	options string
	// optionsFor, when set, builds the options from the query instead.
	optionsFor func(query url.Values) string
	comment    string
}

var plainName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// sortValuesOptions is the expectation of a page that Java orders by one
// value only, so that the elements tied on it fill the page in no set order:
// A and B must hold the same sort values. spec is the sortvalues option, with
// %s standing for the sortBy parameter; a sortBy the option cannot carry
// falls back to known=.
func sortValuesOptions(spec, reason string) func(url.Values) string {
	return func(q url.Values) string {
		sortBy := q.Get("sortBy")
		if !plainName.MatchString(sortBy) {
			return `known="` + reason + `"`
		}
		return "sortvalues=" + strings.ReplaceAll(spec, "%s", sortBy) + ` known-if-same-sort-values="` + reason + `; the sort values are the same"`
	}
}

// clinicalTableSortValues is the expectation of a clinical table page with a
// sortBy. A sample or patient id is a field of every row of a sample, so it is
// read once per sample; any other attribute is the "value" of its own row.
func clinicalTableSortValues(q url.Values) string {
	spec := "value:clinicalAttributeId=%s"
	if sortBy := q.Get("sortBy"); sortBy == "sampleId" || sortBy == "patientId" {
		spec = "%s:once"
	}
	return sortValuesOptions(spec, "Java orders by the sort value only; which of the tied samples fill the page is unspecified")(q)
}

func pathIs(re string) func(string) bool {
	r := regexp.MustCompile(re)
	return r.MatchString
}

var (
	isSession                        = pathIs(`^/api/session(/|$)`)
	isCustomCounts                   = pathIs(`^/api/custom-data-counts/fetch$`)
	isInfo                           = pathIs(`^/api/info$`)
	isAPIDocs                        = pathIs(`^/api/(v2|v3)/api-docs(/|$)`)
	isMissingProxy                   = pathIs(`^/api/(matchminer|proxy)(/|$)`)
	isStudyList                      = pathIs(`^/api/studies$`)
	isStudy                          = pathIs(`^/api/studies/[^/]+$`)
	isLegacyStudies                  = pathIs(`^/api/legacy/studies(/[^/]+)?$`)
	isStudyClinical                  = pathIs(`^/api/studies/[^/]+/clinical-data$`)
	isStudiesFetch                   = pathIs(`^/api/studies/fetch$`)
	isClinicalTable                  = pathIs(`^/api/clinical-data-table/fetch$`)
	isProfileSamples                 = pathIs(`^/api/molecular-profile-sample-counts/fetch$`)
	isCaseListCounts                 = pathIs(`^/api/sample-lists-counts/fetch$`)
	isListMutations                  = pathIs(`^/api/molecular-profiles/[^/]+/mutations(/fetch)?$`)
	isEntityList                     = pathIs(`^/api/(studies/[^/]+/)?(samples|patients)$`)
	isTreatmentRows                  = pathIs(`^/api/treatments/(patient|sample)$`)
	isClinicalFetch                  = pathIs(`^/api/clinical-data/fetch$`)
	isEventPatients                  = pathIs(`^/api/(clinical-events-meta|survival-data)/fetch$`)
	isSVCounts                       = pathIs(`^/api/structuralvariant-counts/fetch$`)
	isGisticRegions                  = pathIs(`^/api/studies/[^/]+/significant-copy-number-regions$`)
	isDiscreteCNAList                = pathIs(`^/api/molecular-profiles/[^/]+/discrete-copy-number(/fetch)?$`)
	isMolecularData                  = pathIs(`^/api/(molecular-profiles/[^/]+/molecular-data(/fetch)?|molecular-data/fetch)$`)
	isKeywordSorted                  = pathIs(`^/api/(legacy/studies|genes|(studies/[^/]+/)?patients)/?$`)
	isMutationsFetch                 = pathIs(`^/api/(legacy/)?mutations/fetch$`)
	isMutationDataCounts             = pathIs(`^/api/mutation-data-counts/fetch$`)
	isDataBinCounts                  = pathIs(`^/api/(legacy/)?(genomic|generic-assay)-data-bin-counts/fetch$`)
	isAltEnrichments                 = pathIs(`^/api/(legacy/)?alteration-enrichments/fetch$`)
	isAlterationGeneTable            = pathIs(`^/api/(legacy/)?(mutated|cna|structuralvariant)-genes/fetch$`)
	isCategoricalEnrichments         = pathIs(`^/api/(legacy/)?generic-assay-categorical-enrichments/fetch$`)
	isClinicalEnrichments            = pathIs(`^/api/(legacy/)?clinical-data-enrichments/fetch$`)
	isEntityClinical                 = pathIs(`^/api/studies/[^/]+/(patients|samples)/[^/]+/clinical-data$`)
	isClinicalEvents                 = pathIs(`^/api/studies/[^/]+/(patients/[^/]+/)?clinical-events$`)
	isLegacyPost                     = pathIs(`^/api/legacy/`)
	isGenomicCounts                  = pathIs(`^/api/(legacy/)?genomic-data-counts/fetch$`)
	isGenericAssayAll                = pathIs(`^/api/generic_assay_data/fetch$`)
	isContEnrichments                = pathIs(`^/api/(legacy/)?(expression|generic-assay)-enrichments/fetch$`)
	isVariantCounts                  = pathIs(`^/api/molecular-profiles/[^/]+/variant-counts/fetch$`)
	isClinicalCounts                 = pathIs(`^/api/(legacy/)?clinical-data-counts/fetch$`)
	isClinicalBins                   = pathIs(`^/api/(legacy/)?clinical-data-bin-counts/fetch$`)
	isColumnStoreClinicalEnrichments = pathIs(`^/api/not-ready-yet/clinical-data-enrichments/fetch$`)
	isGenericAssayMeta               = pathIs(`^/api/(generic-assay-meta|legacy/generic_assay_meta)(/|$)`)
	isMetaIgnored                    = pathIs(`^/api/(sample-lists|gene-panels|resource-definitions|mutation-data-counts|structural-variant)/fetch$`)
)

// paged reports a request for one page of a list.
func paged(q url.Values) bool { return q.Has("pageSize") || q.Has("pageNumber") }

// addedPaging matches the endpoints go pages and sorts although their Java
// controllers declare no paging parameters (core.AddedPagedEndpoints).
var addedPaging = func() []func(method, path string) bool {
	var out []func(method, path string) bool
	for _, a := range core.AddedPagedEndpoints {
		re := regexp.MustCompile(`^` + regexp.MustCompile(`\\\{[^/]*\}`).ReplaceAllString(regexp.QuoteMeta(a.Path), `[^/]+`) + `$`)
		method := a.Method
		out = append(out, func(m, p string) bool { return m == method && re.MatchString(p) })
	}
	return out
}()

// usesAddedPaging reports a request that pages or sorts an endpoint whose
// paging go adds.
func usesAddedPaging(method, path string, q url.Values) bool {
	if !paged(q) && !q.Has("sortBy") && !q.Has("direction") {
		return false
	}
	for _, m := range addedPaging {
		if m(method, path) {
			return true
		}
	}
	return false
}

// bodyObject decodes a JSON object body, or nil.
func bodyObject(body string) map[string]json.RawMessage {
	var f map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &f) != nil {
		return nil
	}
	return f
}

// lacksIdentifiers reports a clinical-data/fetch filter without identifiers.
func lacksIdentifiers(body string) bool {
	f := bodyObject(body)
	if f == nil {
		return false
	}
	ids, ok := f["identifiers"]
	return !ok || string(ids) == "null"
}

// openSVQuery reports a structural-variant filter with a query whose gene1 or
// gene2 has neither an entrez id nor a special value.
func openSVQuery(body string) bool {
	var f struct {
		Queries []map[string]json.RawMessage `json:"structuralVariantQueries"`
	}
	if json.Unmarshal([]byte(body), &f) != nil {
		return false
	}
	for _, q := range f.Queries {
		for _, side := range []string{"gene1", "gene2"} {
			var g map[string]json.RawMessage
			if json.Unmarshal(q[side], &g) != nil || (g["entrezId"] == nil && g["specialValue"] == nil) ||
				string(g["entrezId"]) == "null" && string(g["specialValue"]) == "null" {
				return true
			}
		}
	}
	return false
}

// patientCount is the number of distinct patient ids in a body's
// patientIdentifiers.
func patientCount(body string) int {
	var f struct {
		PatientIdentifiers []struct {
			PatientID string `json:"patientId"`
		} `json:"patientIdentifiers"`
	}
	if json.Unmarshal([]byte(body), &f) != nil {
		return 0
	}
	seen := map[string]bool{}
	for _, p := range f.PatientIdentifiers {
		seen[p.PatientID] = true
	}
	return len(seen)
}

// alterationGroupCount is the number of groups an alteration-enrichments
// request compares.
func alterationGroupCount(body string) int {
	var f struct {
		Groups []json.RawMessage `json:"molecularProfileCasesGroupFilter"`
	}
	if json.Unmarshal([]byte(body), &f) != nil {
		return 0
	}
	return len(f.Groups)
}

// studyCount is the number of distinct study ids in a body's studyIds.
func studyCount(body string) int {
	var f struct {
		StudyIDs []string `json:"studyIds"`
	}
	if json.Unmarshal([]byte(body), &f) != nil {
		return 0
	}
	seen := map[string]bool{}
	for _, s := range f.StudyIDs {
		seen[s] = true
	}
	return len(seen)
}

// filtersMissingAttribute reports a study view filter, at the top of the
// body or under studyViewFilter, with a clinical data filter on a name that
// is no clinical attribute: CANCER_STUDY, which API clients send for the
// study a sample belongs to.
func filtersMissingAttribute(body string) bool {
	f := bodyObject(body)
	if inner, ok := f["studyViewFilter"]; ok {
		var g map[string]json.RawMessage
		if json.Unmarshal(inner, &g) == nil {
			f = g
		}
	}
	var filters []struct {
		AttributeID string `json:"attributeId"`
	}
	if json.Unmarshal(f["clinicalDataFilters"], &filters) != nil {
		return false
	}
	for _, c := range filters {
		if c.AttributeID == "CANCER_STUDY" {
			return true
		}
	}
	return false
}

// studyViewFilterOf returns the study view filter of a body: the body
// itself, or its studyViewFilter field.
func studyViewFilterOf(body string) map[string]json.RawMessage {
	f := bodyObject(body)
	if inner, ok := f["studyViewFilter"]; ok {
		var g map[string]json.RawMessage
		if json.Unmarshal(inner, &g) == nil {
			return g
		}
	}
	return f
}

// hasGenericAssaySelection reports a study view filter with a generic assay
// selection filter. Java's legacy StudyViewFilterApplier ignores it.
func hasGenericAssaySelection(body string) bool {
	var filters []json.RawMessage
	return json.Unmarshal(studyViewFilterOf(body)["genericAssaySelectionFilters"], &filters) == nil && len(filters) > 0
}

// hasMultiAlterationGeneQuery reports a study view filter with a gene filter
// whose gene query lists two or more alterations. Java's mapper renders the
// alterations as `gene = X AND (cna = a) OR (cna = b)`, so every alteration
// after the first matches any gene.
func hasMultiAlterationGeneQuery(body string) bool {
	var filters []struct {
		GeneQueries [][]struct {
			Alterations []json.RawMessage `json:"alterations"`
		} `json:"geneQueries"`
	}
	if json.Unmarshal(studyViewFilterOf(body)["geneFilters"], &filters) != nil {
		return false
	}
	for _, f := range filters {
		for _, queries := range f.GeneQueries {
			for _, q := range queries {
				if len(q.Alterations) >= 2 {
					return true
				}
			}
		}
	}
	return false
}

// ageSuffixAttribute matches an attributeId that ends with _AGE in a body.
var ageSuffixAttribute = regexp.MustCompile(`"attributeId"\s*:\s*"[^"]*_AGE"`)

// binsAgeSuffixAttribute reports a clinical data bin request for an
// attribute whose id ends with _AGE.
func binsAgeSuffixAttribute(body string) bool { return ageSuffixAttribute.MatchString(body) }

// restrictsAlterationFilter reports a body whose alteration filter turns an
// include flag off or a tier off: the alterationEventTypes of an enrichment
// request, or the alterationFilter of a study view filter.
func restrictsAlterationFilter(body string) bool {
	top := bodyObject(body)
	var raws []json.RawMessage
	for _, o := range []map[string]json.RawMessage{top, studyViewFilterOf(body)} {
		raws = append(raws, o["alterationEventTypes"], o["alterationFilter"])
	}
	for _, raw := range raws {
		var f map[string]json.RawMessage
		if json.Unmarshal(raw, &f) != nil {
			continue
		}
		for k, v := range f {
			if strings.HasPrefix(k, "include") && string(v) == "false" {
				return true
			}
		}
		var tiers map[string]bool
		if json.Unmarshal(f["tiersBooleanMap"], &tiers) == nil {
			for _, on := range tiers {
				if !on {
					return true
				}
			}
		}
	}
	return false
}

// filterValue is one value of a clinical, genomic or generic assay data
// filter: a range, or a categorical value.
type filterValue struct {
	Start *big.Rat
	End   *big.Rat
	Value *string
}

func (v *filterValue) UnmarshalJSON(b []byte) error {
	var raw struct {
		Start *json.Number `json:"start"`
		End   *json.Number `json:"end"`
		Value *string      `json:"value"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	num := func(n *json.Number) (*big.Rat, error) {
		if n == nil {
			return nil, nil
		}
		r, ok := new(big.Rat).SetString(n.String())
		if !ok {
			return nil, fmt.Errorf("not a number: %s", n)
		}
		return r, nil
	}
	var err error
	if v.Start, err = num(raw.Start); err != nil {
		return err
	}
	if v.End, err = num(raw.End); err != nil {
		return err
	}
	v.Value = raw.Value
	return nil
}

// mergesToWholeRange reports a study view filter with a data filter whose
// bins Java's DataFilterUtil.mergeDataFilters joins into one range with
// neither start nor end: bins that cover every number. Java's mapper reads
// that range as no filter, so NA passes too, or, with NA also selected, the
// filter as categorical, so only NA passes.
//
// Java also keeps its "has a numerical bin" flag from one filter of a list
// to the next. In a list of genomic or generic assay data filters, every
// filter after one with a numerical bin therefore gets an empty range too,
// even when all its values are categorical, and a filter of only NA then
// passes every sample with data. For clinical filters that empty range is
// harmless, since such a filter takes the categorical branch, so only the
// merged bins count there.
func mergesToWholeRange(body string) bool {
	f := studyViewFilterOf(body)
	for _, key := range []string{"clinicalDataFilters", "genomicDataFilters", "genericAssayDataFilters"} {
		var filters []struct {
			Values []filterValue `json:"values"`
		}
		if json.Unmarshal(f[key], &filters) != nil || len(filters) == 0 {
			continue
		}
		if !validDataFilters(filters) {
			continue
		}
		carriesFlag := key != "clinicalDataFilters"
		sawNumerical := false
		for _, flt := range filters {
			var start, end *big.Rat
			var merged [][2]*big.Rat
			numerical := false
			for _, v := range flt.Values {
				if v.Value != nil {
					continue
				}
				numerical = true
				switch {
				case start == nil && end == nil:
					start, end = v.Start, v.End
				case end != nil && v.Start != nil && end.Cmp(v.Start) == 0:
					end = v.End
				default:
					merged = append(merged, [2]*big.Rat{start, end})
					start, end = v.Start, v.End
				}
			}
			if numerical || (carriesFlag && sawNumerical) {
				merged = append(merged, [2]*big.Rat{start, end})
			}
			sawNumerical = sawNumerical || numerical
			for _, r := range merged {
				if r[0] == nil && r[1] == nil {
					return true
				}
			}
		}
	}
	return false
}

// validDataFilters is Java's DataFilterUtil.areValidFilters: every filter
// has values, a categorical value has no range, and the ranges increase
// without overlapping. Java merges only valid filters.
func validDataFilters(filters []struct {
	Values []filterValue `json:"values"`
}) bool {
	for _, flt := range filters {
		if len(flt.Values) == 0 {
			return false
		}
		var lastStart, lastEnd *big.Rat
		for _, v := range flt.Values {
			if v.Value != nil {
				if v.Start != nil || v.End != nil {
					return false
				}
				continue
			}
			if v.Start != nil && v.End != nil && v.Start.Cmp(v.End) >= 0 {
				return false
			}
			if v.Start != nil && ((lastStart != nil && lastStart.Cmp(v.Start) >= 0) || (lastEnd != nil && v.Start.Cmp(lastEnd) < 0)) {
				return false
			}
			if v.End != nil && lastEnd != nil && lastEnd.Cmp(v.End) >= 0 {
				return false
			}
			if v.Start != nil {
				lastStart = v.Start
			}
			if v.End != nil {
				lastEnd = v.End
			}
		}
	}
	return true
}

// hasGenes reports a request that names genes, in its query or its body.
func hasGenes(q url.Values, body string) bool {
	return q.Has("entrezGeneId") || q.Has("entrezGeneIds") || bodyHasGenes(body)
}

// bodyHasGenes reports whether a request body names entrezGeneIds.
func bodyHasGenes(body string) bool {
	f := bodyObject(body)
	ids, ok := f["entrezGeneIds"]
	return ok && string(ids) != "null"
}

// maxGenes is the most genes a replayed molecular-data POST may name. A
// request for more asks for nearly whole matrices: every gene of a
// profile, for one, is gigabytes from both servers.
const maxGenes = 1000

// bodyGeneCount counts the entrezGeneIds a request body names.
func bodyGeneCount(body string) int {
	var ids []json.RawMessage
	json.Unmarshal(bodyObject(body)["entrezGeneIds"], &ids)
	return len(ids)
}

// skip reports a request too costly to replay against production every
// night, gigabytes from Java even when go is asked for one page of it:
//   - the whole copy-number matrix of a profile (event type ALL keeps the
//     diploid values too) for every gene;
//   - one page of a profile's values for every gene. Java's molecular-data
//     controllers have no paging parameters and answer the whole matrix,
//     so the answers differ anyway (go pages them, a known difference);
//   - a molecular-data fetch that names no genes, or more than maxGenes,
//     which asks for whole matrices. Java's filters do not require entrezGeneIds. Where the body
//     also has a field the filter lacks (such as sampleIds or genes on
//     molecular-data/fetch), Java answers an empty 200 and go the matrices.
func skip(method, target, body string) bool {
	path, rawQuery, _ := strings.Cut(target, "?")
	path = strings.TrimSuffix(path, "/")
	q, _ := url.ParseQuery(rawQuery)
	switch {
	case isDiscreteCNAList(path):
		// Java's GET has no gene parameter: an entrezGeneId in its query is
		// ignored, and only the POST body's entrezGeneIds narrow the list.
		return strings.EqualFold(q.Get("discreteCopyNumberEventType"), "ALL") && !bodyHasGenes(body)
	case isMolecularData(path):
		// Java's POST reads its genes from the body only.
		if method == "POST" {
			return !bodyHasGenes(body) || bodyGeneCount(body) > maxGenes
		}
		return paged(q) && !hasGenes(q, body)
	case method == "POST" && isGenericAssayAll(path):
		// Without genericAssayStableIds at the top of the body, the request
		// asks for whole profiles (a filter nested under an unknown key is
		// ignored by go and makes Java answer an empty 200).
		ids, ok := bodyObject(body)["genericAssayStableIds"]
		return !ok || string(ids) == "null"
	}
	return false
}

// versionFields are /api/info's fields that describe the deployment.
const versionFields = "gitBranch,gitCommitId,gitCommitIdAbbrev,gitCommitIdDescribe,gitCommitIdDescribeShort," +
	"gitCommitMessageFull,gitCommitMessageShort,gitCommitMessageUserEmail,gitCommitMessageUserName," +
	"portalVersion,goRewriteVersion,goRewriteJavaParityCommit,gitDirty,dbVersion,derivedTableVersion"

var expectations = []expectation{
	{
		match:   func(m, p string, q url.Values, b string) bool { return isSession(p) },
		options: `known="www's session store: its sessions and generated ids exist only there"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return isCustomCounts(p) || strings.Contains(b, `"customDataFilters"`)
		},
		options: `known="custom data ids are sessions in www's session store"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && !isLegacyPost(p) && mergesToWholeRange(b)
		},
		options: `known="Java's DataFilterUtil.mergeDataFilters joins bins that cover every number into one range without start or end, which its mapper reads as no filter, so samples without a number (NA) pass too, or with NA also selected as a categorical filter, so only NA passes (and in a list of genomic or generic assay data filters, a filter after one with a numerical bin also gets an empty range, so a filter of only NA passes every sample with data); go keeps the samples whose value is in a selected bin, and NA when selected (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && !isLegacyPost(p) && hasMultiAlterationGeneQuery(b)
		},
		options: `known="Java's ClickhouseStudyViewFilterMapper renders a gene query with two or more alterations as gene = X AND (cna = a) OR (cna = b), so every alteration after the first matches any gene; go requires the gene for every alteration (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool { return isMissingProxy(p) },
		options: `known="go does not serve the proxies to MatchMiner and the old /api/proxy services ` +
			`(docs/rewrite/api-coverage.md); www passes them on to services outside cBioPortal"`,
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return isInfo(p) },
		options: "ignore=" + versionFields,
		comment: "version fields describe the deployment",
	},
	{
		match: func(m, p string, q url.Values, b string) bool { return isAPIDocs(p) },
		options: `ignore=host,servers,oauth2RedirectUrl known="go documents the parameters it adds: paging and sorting ` +
			`(docs/rewrite/api-coverage.md#paging-that-go-adds) and the copy-number GET's entrezGeneId (Added in go; docs/rewrite/java-quirks.md)"`,
		comment: "the API documentation names the origin it is served from",
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return m == "GET" && isStudyList(p) },
		options: `known="www lists resource definitions of other studies sharing a resource id (CancerStudyMapper joins resource_definition on resource_id only)"`,
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return m == "GET" && isStudy(p) },
		options: "ignore=resourceCounts",
		comment: "www counts resource definitions of other studies sharing a resource id (CancerStudyMapper joins resource_definition on resource_id only)",
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && isKeywordSorted(p) && q.Get("keyword") != "" && q.Get("sortBy") != ""
		},
		optionsFor: func(q url.Values) string {
			const reason = "Java ignores sortBy and direction in a keyword search (StudyMapper, GeneMapper, PatientMapper); go sorts the matches as asked"
			if paged(q) {
				return `known-if-same-shape="` + reason + `, so which matches fill a page differs; the pages have the same number of items and the same fields"`
			}
			return `known-if-same-set="` + reason + `, so the two answers hold the same items in another order"`
		},
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && isLegacyStudies(p) && paged(q) && !q.Has("sortBy") && !q.Has("keyword") &&
				!strings.EqualFold(q.Get("projection"), "ID")
		},
		options: `known="without sortBy or keyword Java's legacy StudyMapper.getStudies has no ORDER BY, so which studies fill a page is unspecified"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return (m == "POST" && isStudiesFetch(p)) || (m == "GET" && isLegacyStudies(p))
		},
		options: "ignore=allSampleCount,resourceCounts,treatmentCount",
		comment: "Java's legacy StudyMapper reports allSampleCount 1, joins resource_definition on resource_id only, listing other studies' definitions of a resource, " +
			"and counts only events of type 'Treatment', so studies whose events are 'TREATMENT' report 0 treated patients",
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && p == "/api/samples" && q.Has("keyword") && q.Has("pageSize")
		},
		options: `sortvalues=sampleId known-if-same-sort-values="a sample id in several studies ties in the keyword order, which Java leaves unspecified, so the page boundary picks either study's sample; the sample ids on the page are the same"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && p == "/api/patients" && q.Has("keyword") && q.Has("pageSize")
		},
		options: `sortvalues=patientId known-if-same-sort-values="a patient id in several studies ties in the keyword order, which Java leaves unspecified, so the page boundary picks either study's patient; the patient ids on the page are the same"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && (isLegacyPost(p) || isClinicalTable(p)) && hasGenericAssaySelection(b)
		},
		options: `known="Java's legacy StudyViewFilterApplier has no step for genericAssaySelectionFilters, so it drops the filter and answers every sample the other filters keep; go applies it, as Java's newer endpoints do (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return isClinicalTable(p) && (!q.Has("pageSize") || q.Get("pageSize") == "0")
		},
		options: `known="Java's default pageSize 0 means no paging, but ClinicalDataServiceImpl cuts the list at offset plus 0 and answers no samples; go answers every sample (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return isClinicalTable(p) && q.Get("sortBy") != "" && q.Has("pageSize")
		},
		optionsFor: clinicalTableSortValues,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return isClinicalTable(p) && q.Get("sortBy") == "" && q.Has("pageSize")
		},
		options: `known-if-same-shape="without sortBy Java's getVisibleSampleInternalIdsForClinicalTable has no ORDER BY, so which samples fill a page is unspecified (production answers a different page on repeated calls); the pages have the same number of samples and the same fields"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && isStudyClinical(p) && q.Has("pageSize")
		},
		options: `known-if-same-shape="Java orders by the sample's or patient's internal id only; which of the attributes of the entity at a page boundary fall on the page follows ClickHouse's unstable sort; the pages have the same number of items and the same fields"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && isEntityClinical(p) && paged(q) && q.Get("sortBy") == ""
		},
		options: `known-if-same-shape="without sortBy Java's ClinicalDataMapper lists a patient's or sample's clinical data in no set order, so which attributes fill a page is unspecified; the pages have the same number of items and the same fields"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && isClinicalEvents(p) && paged(q) && q.Get("sortBy") != ""
		},
		optionsFor: sortValuesOptions("%s", "Java orders by the sort value only; which of the events that tie at a page boundary fall on the page is unspecified"),
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return isListMutations(p) && paged(q) && q.Get("sortBy") == ""
		},
		options: `known-if-same-shape="Java orders a profile's mutations by profile, sample and gene only (MutationMapper); which of a sample's mutations in one gene fall on a page at its boundary follows ClickHouse's unstable sort; the pages have the same number of mutations and the same fields"`,
	}, {
		match: func(m, p string, q url.Values, b string) bool {
			return isListMutations(p) && paged(q) && q.Get("sortBy") == "entrezGeneId"
		},
		optionsFor: sortValuesOptions("entrezGeneId", "Java orders a profile's mutations by the gene only; which of a gene's mutations at a page boundary fall on the page is unspecified"),
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isListMutations(p) && strings.Contains(b, `"sampleIds"`)
		},
		options: `known-if-a-subset="for a profile's samples Java's MutationMapper selects the samples, not the profile, so it adds the samples' records of the study's other mutation profiles (such as _uncalled); go answers the profile's records (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},

	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && isEntityList(p) && paged(q) && q.Get("sortBy") == "" && !q.Has("keyword") &&
				!strings.EqualFold(q.Get("projection"), "ID")
		},
		options: `known="without sortBy or keyword Java's SUMMARY and DETAILED sample and patient lists have no ORDER BY (ClickhouseSampleMapper, PatientMapper), so which entities fill a page is unspecified (production answers a different page on repeated calls)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && isGisticRegions(p) && paged(q) && q.Get("sortBy") == ""
		},
		options: `known="without sortBy go lists GISTIC regions by amp, chromosome and position, not Java's import order (gistic_roi_id); unsorted order is not copied, so a page holds other regions"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool { return usesAddedPaging(m, p, q) },
		options: `unordered known-if-a-subset="go pages and sorts this endpoint (docs/rewrite/api-coverage.md#paging-that-go-adds); Java's controller has no such parameters and answers the whole list, so go's page is part of Java's list" ` +
			`known-if-b-fails="go pages and sorts this endpoint (docs/rewrite/api-coverage.md#paging-that-go-adds); Java's controller has no such parameters and fails on the request"`,
		comment: "arrays are compared unordered: Java's list has no sort and go's page is in the order sortBy asks for, so only the elements are compared; " +
			"a plain known= is not used because the page must be part of Java's list",
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "GET" && isDiscreteCNAList(p) && q.Get("entrezGeneId") != ""
		},
		options: `known-if-a-subset="Java's copy-number GET has no gene parameter and answers every gene's calls; go reads entrezGeneId and answers that gene's (Added in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return m == "POST" && isContEnrichments(p) },
		options: "reltol=pValue:1e-6",
		comment: "Java's t-test and ANOVA subtract nearly equal sums, so the order its values are added in moves the 9th digit of a p-value; go adds them in another order",
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return m == "POST" && isCategoricalEnrichments(p) },
		options: "reltol=pValue:1e-6,qValue:1e-6",
		comment: "Java's chi-square test and go's add the same terms in another order, which moves the last digits of a p-value and of the q-values computed from it",
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return m == "POST" && isClinicalEnrichments(p) },
		options: "reltol=pValue:1e-6,score:1e-6",
		comment: "Java's chi-square and Kruskal-Wallis tests and go's add the same terms in another order, which moves the last digits of a p-value and of a score",
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isLegacyPost(p) && filtersMissingAttribute(b)
		},
		options: `known="Java's legacy StudyViewFilterApplier drops a clinical data filter on an attribute none of the studies has and answers every sample; go applies it and matches none, as Java's newer endpoints do (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isTreatmentRows(p) && strings.HasSuffix(p, "/patient") && studyCount(b) > 1
		},
		options: `known="Java's TreatmentServiceImpl groups samples by patient id alone, so a patient id used in two of the studies gets the other study's samples and is counted once; go keeps the studies apart (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && (isAltEnrichments(p) || isAlterationGeneTable(p)) && restrictsAlterationFilter(b)
		},
		options: `known="Java applies the alteration filter's none-selected cases (no driver option, no tier) only when another option is partly selected, and otherwise returns every row; it drops copy-number events when a mutation status option is off; and an empty tier map without unknown tiers filters nothing. go keeps each flag in force, leaves copy-number events out of the mutation status filter, and with an empty tier map and no unknown tiers keeps the rows that have a tier (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isAltEnrichments(p) && alterationGroupCount(b) >= 3
		},
		options: "reltol=pValue:1e-6 " + alterationEnrichmentsKnown,
		comment: "with three or more groups Java's chi-square test and go's add the same terms in another order, which moves the last digits of a p-value",
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isAltEnrichments(p)
		},
		options: alterationEnrichmentsKnown,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return (m == "POST" && isMetaIgnored(p) || isGenericAssayMeta(p)) && strings.EqualFold(q.Get("projection"), "META")
		},
		options: `known="Java's controller has no projection parameter and answers the records; go answers META with the total count (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && pathIs(`^/api/structural-variant/fetch$`)(p) && openSVQuery(b)
		},
		options: `known-if-b-fails="a structural-variant query whose gene1 or gene2 has neither an entrez id nor a special value makes Java fail with a 500; go leaves that side unconstrained (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return m == "POST" && isTreatmentRows(p) },
		options: `known-if-empty="for studies or samples without treatment data Java's TreatmentServiceImpl filters every sample out, TreatmentMapper then builds no WHERE clause for the empty lists, and production lists the treatments of the whole portal"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isClinicalFetch(p) && lacksIdentifiers(b)
		},
		options: `known="without identifiers Java's ClinicalDataController.fetchClinicalData reads the identifiers of a filter that has none and fails with a 500; go answers an empty list"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isEventPatients(p) && patientCount(b) > 1
		},
		options: `known="for more than one patient Java's ClinicalEventMapper calls SqlUtils.combineStudyAndPatientIds, which does not exist, and fails with a 500; go answers the data"`,
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return isSVCounts(p) },
		options: "ignore=matchingGenePanelIds,numberOfProfiledCases",
		comment: "Java's ProfiledCasesCounter adds a pair's gene2 panels to gene1's panel list, which later pairs share, so they report extra panels and profiled cases",
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return isProfileSamples(p) },
		options: "ignore=label",
		comment: "a profile type's label is the name of the profile ClickHouse's unordered GROUP BY yields first, in hash-table order that shifts with the filtered samples",
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isMutationsFetch(p) && strings.Contains(b, `"sampleMolecularIdentifiers"`)
		},
		options: `known-if-a-subset="for (profile, sample) pairs Java's MutationMapper selects the samples, not the profiles, so it adds the samples' records of the study's other mutation profiles (such as _uncalled); go answers the named profiles' records (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isGenomicCounts(p) && strings.Count(b, `"hugoGeneSymbol"`) > 1
		},
		options: `known="Java's ClickhouseGenomicDataMapper attaches the request's single NA count to a gene ClickHouse picks; go attaches it to the first gene (docs/rewrite/java-quirks.md, can't match)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isMutationDataCounts(p) && strings.EqualFold(q.Get("projection"), "DETAILED") && strings.EqualFold(q.Get("includeSampleIds"), "true")
		},
		options: `known="with sample ids, Java's getMutationCountsByType builds the Not Profiled item from every sample of the studies, ignoring the study view filter; go counts only the filtered samples (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return m == "POST" && isDataBinCounts(p) },
		options: `known-if-b-subset="Java's StudyViewMapper adds one NA bin for the whole request, attached to whichever gene or entity ClickHouse lists first, so the others have none; go gives each its own NA bin (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool { return m == "POST" && isVariantCounts(p) },
		options: `known-if-a-subset="Java reads mutation_count_by_keyword, where the importer adds a profile's counts each time it computes them ` +
			`and never removes the earlier ones, so Java also lists outdated counts; go counts the profile's mutations, which is one of Java's rows (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isClinicalBins(p) && binsAgeSuffixAttribute(b)
		},
		options: `known="Java through v7.2.8 does not treat an attribute whose id ends with _AGE as an age (DataBinHelper.isAgeAttribute has the pattern (.*_AGE&)), so its first bin does not start at 18; go starts it at 18, as Java does after cBioPortal/cbioportal#12418 (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool { return m == "POST" && isClinicalBins(p) },
		options: `known-if-mixed-level="for an attribute some selected studies store per patient and others per sample, Java's ClickhouseClinicalDataMapper counts every sample of the selected patients, also samples outside the selection; go counts the selected samples (Fixed in go; docs/rewrite/java-quirks.md)" known-if-na-multiple="when the filtered samples have no value for an attribute, Java's GetClinicalDataCountsUseCase adds an NA count ` +
			`for each selected study that defines it and sums them, so the NA count is a multiple of the samples; go counts each sample once (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return m == "POST" && isClinicalCounts(p) },
		options: `known-if-mixed-level="for an attribute some selected studies store per patient and others per sample, Java's ClickhouseClinicalDataMapper counts every sample of the selected patients, also samples outside the selection; go counts the selected samples (Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match: func(m, p string, q url.Values, b string) bool {
			return m == "POST" && isColumnStoreClinicalEnrichments(p)
		},
		comment: "an attribute defined in several of the request's studies is reported with the study of whichever copy Java's FetchClinicalDataEnrichmentsUseCase keeps last, in the unordered order of clinical_attribute_meta",
		options: `ignore=studyId reltol=pValue:1e-6,score:1e-6 known-if-mixed-level="for a categorical attribute some of the groups' studies store per patient and others per sample, Java's ` +
			`ClickhouseClinicalDataMapper joins every value row to all samples of its patient, so a patient's sample values count once for each of ` +
			`the patient's samples in the group; go counts each sample's value once, as Java's /api/clinical-data-enrichments/fetch does ` +
			`(Fixed in go; docs/rewrite/java-quirks.md)"`,
	},
	{
		match:   func(m, p string, q url.Values, b string) bool { return isCaseListCounts(p) },
		options: "ignore=label",
		comment: "a case list type's label is the name of the list ClickHouse's unordered GROUP BY yields first (mergeCaseListCounts), in hash-table order that shifts with the filtered samples",
	},
}

// slashedIntercepted is the expectation of a POST with a trailing slash to
// a legacy endpoint whose filter Java's InvolvedCancerStudyExtractorInterceptor
// parses: that interceptor matches the exact path, so Java's controller
// fails on the request, while go answers it as without the slash.
const slashedIntercepted = `known-if-b-fails="with a trailing slash Java's InvolvedCancerStudyExtractorInterceptor, which matches exact paths, leaves the filter unparsed and the controller fails; go answers as without the slash (Fixed in go; docs/rewrite/java-quirks.md)"`

// slashedPath is the expectation of any other /api/ request with a trailing
// slash: Java from v7.2.4 (Spring Framework 7, which has no trailing-slash
// matching) answers 404, while go answers it as without the slash.
const slashedPath = `known-if-b-fails="Java from v7.2.4 (Spring Framework 7) matches no path with a trailing slash and answers 404; go answers as without the slash (Fixed in go; docs/rewrite/java-quirks.md)"`

// unknownIntercepted is the expectation of a POST to a legacy endpoint whose
// filter Java's InvolvedCancerStudyExtractorInterceptor parses, when the body
// has a property the filter does not declare: the interceptor fails and Java
// answers an empty 200, while go answers as without the property.
const unknownIntercepted = `known-if-b-empty="Java's InvolvedCancerStudyExtractorInterceptor fails on a filter property it does not declare and answers an empty 200; go answers as without the property (Fixed in go; docs/rewrite/java-quirks.md)"`

// expect returns the extra header options and comment for a request. Java
// up to v7.2.3 matches a path with a trailing slash as the path without it,
// except for the filter of a legacy multi-study POST (slashedIntercepted);
// from v7.2.4 it answers 404 (slashedPath), so a slashed request gets the
// expectations of the path without the slash and slashedPath.
func expect(method, target, body string) (options, comment string) {
	path, rawQuery, _ := strings.Cut(target, "?")
	slashed := strings.HasPrefix(path, "/api/") && strings.HasSuffix(path, "/")
	options, comment = expectUnslashed(method, strings.TrimSuffix(path, "/"), rawQuery, body, slashed)
	if slashed && options != slashedIntercepted {
		options = strings.TrimSpace(options + " " + slashedPath)
	}
	return options, comment
}

// expectUnslashed is expect for the path without its trailing slash.
func expectUnslashed(method, path, rawQuery, body string, slashed bool) (options, comment string) {
	intercepted := method == "POST" && core.InterceptedBodyPath(path)
	if intercepted && slashed {
		return slashedIntercepted, ""
	}
	if intercepted {
		// Without a property the filter lacks, Java's interceptor reads the
		// body, so an empty 200 is not explained by it. A path whose filter
		// class is not in the contract table keeps the expectation.
		if found, known := core.InterceptedUnknownProperty(path, []byte(body)); known && !found {
			intercepted = false
		}
	}
	q, _ := url.ParseQuery(rawQuery)
	for _, e := range expectations {
		if e.match(method, path, q, body) {
			opts := e.options
			if e.optionsFor != nil {
				opts = e.optionsFor(q)
			}
			if intercepted {
				return strings.TrimSpace(opts + " " + unknownIntercepted), e.comment
			}
			return opts, e.comment
		}
	}
	if intercepted {
		return unknownIntercepted, ""
	}
	return "", ""
}

// alterationEnrichmentsKnown is the expectation of the alteration enrichments.
const alterationEnrichmentsKnown = `known="Java's AlterationEnrichmentUtil gives a group with no altered sample the whole group's profiled count, also for samples whose gene panel lacks the gene (as with MSK-IMPACT's several panels in one profile); go counts the samples profiled for the gene, and gives no p-value where no test can be run (fewer than two groups profiled for the gene, or more altered than profiled cases), where Java through v7.2.8 gives 0 (Fixed in go; docs/rewrite/java-quirks.md)"`

// expectationOptions are the header options expect sets; annotate replaces
// them.
var expectationOptions = regexp.MustCompile(` (known|known-if-empty|known-if-b-fails|known-if-b-empty|known-if-a-subset|known-if-b-subset|known-if-na-multiple|known-if-mixed-level|known-if-same-sort-values|known-if-same-set|known-if-same-shape)="[^"]*"| ignore=\S+| reltol=\S+| sortvalues=\S+`)

// annotate copies a corpus written by this command with the expectations
// marked as they stand now: the options and comments of earlier
// expectations are replaced, and requests that are now skipped are left
// out (their number goes to report).
func annotate(r io.Reader, w io.Writer, report io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := sc.Err(); err != nil {
		return err
	}
	bw := bufio.NewWriter(w)
	var comments []string
	skipped := 0
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		switch {
		case strings.HasPrefix(line, "# "):
			// A comment right before an entry is an expectation's.
			comments = append(comments, line)
			continue
		case !strings.HasPrefix(line, "## ") || i+1 >= len(lines):
			for _, c := range comments {
				fmt.Fprintln(bw, c)
			}
			comments = nil
			fmt.Fprintln(bw, line)
			continue
		}
		comments = nil
		header := expectationOptions.ReplaceAllString(line, "")
		method, target, _ := strings.Cut(lines[i+1], " ")
		body := ""
		if i+2 < len(lines) && !strings.HasPrefix(lines[i+2], "#") {
			body = lines[i+2]
		}
		if skip(method, target, body) {
			skipped++
			for i+1 < len(lines) && !strings.HasPrefix(lines[i+1], "## ") && !strings.HasPrefix(lines[i+1], "# ") {
				i++
			}
			continue
		}
		if opts, comment := expect(method, target, body); opts != "" {
			if comment != "" {
				fmt.Fprintln(bw, "# "+comment)
			}
			header += " " + opts
		}
		fmt.Fprintln(bw, header)
	}
	for _, c := range comments {
		fmt.Fprintln(bw, c)
	}
	if skipped > 0 && report != nil {
		fmt.Fprintf(report, "loggedgen: left out %d requests for whole profile matrices\n", skipped)
	}
	return bw.Flush()
}
