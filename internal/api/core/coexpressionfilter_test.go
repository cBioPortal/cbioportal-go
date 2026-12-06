package core

import "testing"

// CoExpressionFilter: exactly one of sampleListId and sampleIds, exactly one
// of entrezGeneId and genesetId, and sampleIds not empty. Java reports one of
// several broken rules at random; go reports the first in its order.
func TestReadCoExpressionFilter(t *testing.T) {
	const (
		gene   = "eitherEntrezGeneIdOrGenesetIdPresent"
		list   = "eitherSampleListIdOrSampleIdsPresent"
		sample = "sampleIds"
	)
	for _, c := range []struct {
		name string
		body string
		ok   bool
		prop string
		viol string
	}{
		{"list and gene", `{"sampleListId":"l","entrezGeneId":7157}`, true, "", ""},
		{"ids and geneset", `{"sampleIds":["a"],"genesetId":"g"}`, true, "", ""},
		{"empty geneset id", `{"sampleListId":"l","genesetId":""}`, true, "", ""},
		{"both genes", `{"sampleListId":"l","entrezGeneId":1,"genesetId":"g"}`, true, gene, "must be true"},
		{"no gene", `{"sampleListId":"l"}`, true, gene, "must be true"},
		{"both lists", `{"sampleListId":"l","sampleIds":["a"],"entrezGeneId":1}`, true, list, "must be true"},
		{"no list", `{"entrezGeneId":1}`, true, list, "must be true"},
		{"null ids", `{"sampleIds":null,"entrezGeneId":1}`, true, list, "must be true"},
		{"empty ids", `{"sampleIds":[],"entrezGeneId":1}`, true, sample, "size must be between 1 and 10000000"},
		{"empty ids and list", `{"sampleListId":"l","sampleIds":[],"entrezGeneId":1}`, true, list, "must be true"},
		{"everything wrong", `{}`, true, gene, "must be true"},
		{"unknown property", `{"sampleListId":"l","entrezGeneId":1,"x":1}`, false, "", ""},
		{"null body", `null`, false, "", ""},
		{"empty body", ``, false, "", ""},
		{"array body", `[]`, false, "", ""},
	} {
		ok, prop, viol := coExpressionFilterSchema.readFilter([]byte(c.body), false)
		if ok != c.ok || prop != c.prop || viol != c.viol {
			t.Errorf("%s: ok=%v %q %q, want %v %q %q", c.name, ok, prop, viol, c.ok, c.prop, c.viol)
		}
	}
}
