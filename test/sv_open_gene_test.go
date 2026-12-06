package contract

import "testing"

// Java builds a structural-variant query from an entrez id or a special value
// and fails with a 500 when a side has neither (a gene symbol alone, or no
// second gene). go leaves such a side unconstrained.
func TestStructuralVariantQueryOpenGene(t *testing.T) {
	requireAPI(t)
	profiles := []string{"study_es_0_structural_variants"}
	fetch := func(q map[string]any) []map[string]any {
		var out []map[string]any
		post(t, "/api/structural-variant/fetch", map[string]any{
			"molecularProfileIds":      profiles,
			"structuralVariantQueries": []map[string]any{q},
		}, &out)
		return out
	}
	anyGene := map[string]any{"specialValue": "ANY_GENE"}
	withAny := fetch(map[string]any{"gene1": map[string]any{"entrezId": 238}, "gene2": anyGene})
	if len(withAny) == 0 {
		t.Fatal("no ALK structural variants")
	}
	wantEq(t, len(fetch(map[string]any{"gene1": map[string]any{"entrezId": 238}})), len(withAny))

	var all []map[string]any
	post(t, "/api/structural-variant/fetch", map[string]any{"molecularProfileIds": profiles}, &all)
	wantEq(t, len(fetch(map[string]any{"gene1": map[string]any{"hugoSymbol": "ALK"}, "gene2": anyGene})), len(all))
}
