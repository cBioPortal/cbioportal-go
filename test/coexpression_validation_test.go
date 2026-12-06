package contract

import (
	"net/http"
	"testing"
)

// CoExpressionFilter's rules: exactly one of entrezGeneId and genesetId,
// exactly one of sampleListId and sampleIds, and sampleIds not empty. Java
// reports one of several broken rules at random, so only a single broken rule
// is pinned. The profile parameters come first, then the body, then the
// threshold; an unreadable body is the malformed-payload 400.
func TestContractCoExpressionBody(t *testing.T) {
	requireAPI(t)
	const path = "/api/molecular-profiles/co-expressions/fetch?molecularProfileIdA=study_es_0_mrna&molecularProfileIdB=study_es_0_mrna"
	const gene = "eitherEntrezGeneIdOrGenesetIdPresent must be true"
	const list = "eitherSampleListIdOrSampleIdsPresent must be true"
	const bad = "There is an error in the JSON format of the request payload"
	for _, c := range []struct{ body, msg string }{
		{`{"sampleListId":"study_es_0_all","entrezGeneId":90993,"genesetId":"X"}`, gene},
		{`{"sampleListId":"study_es_0_all"}`, gene},
		{`{"sampleIds":["TCGA-A1-A0SD-01"]}`, gene},
		{`{"sampleListId":"study_es_0_all","sampleIds":["TCGA-A1-A0SD-01"],"entrezGeneId":90993}`, list},
		{`{"entrezGeneId":90993}`, list},
		{`{"sampleIds":null,"entrezGeneId":90993}`, list},
		{`{"sampleListId":"study_es_0_all","sampleIds":[],"entrezGeneId":90993}`, list},
		{`{"sampleIds":[],"entrezGeneId":90993}`, "sampleIds size must be between 1 and 10000000"},
		{`{"sampleListId":"study_es_0_all","entrezGeneId":90993,"unknown":1}`, bad},
		{`null`, bad},
		{`[]`, bad},
		{`{`, bad},
		{``, bad},
	} {
		wantError(t, "POST", path, c.body, http.StatusBadRequest, c.msg)
	}
	wantError(t, "POST", path+"&threshold=abc", `{"sampleListId":"study_es_0_all"}`, http.StatusBadRequest, gene)
	wantError(t, "POST", path+"&threshold=abc", `{"sampleListId":"study_es_0_all","entrezGeneId":90993}`, http.StatusBadRequest,
		`Request parameter type mismatch: java.lang.NumberFormatException: For input string: "abc"`)
	wantError(t, "POST", "/api/molecular-profiles/co-expressions/fetch?molecularProfileIdB=study_es_0_mrna", `{}`, http.StatusBadRequest,
		"Request parameter is missing: molecularProfileIdA")
}
