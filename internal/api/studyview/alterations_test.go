package studyview

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
)

// An empty tier map selects all tiers, so leaving out unknown tiers keeps the
// rows that have a tier. An all-false map with no unknown tiers keeps nothing.
func TestTierClause(t *testing.T) {
	no, yes := false, true
	for _, c := range []struct {
		name string
		af   core.AlterationFilter
		want string // exact clause, or "~" plus a part of it; "" for no clause
	}{
		{"default", core.AlterationFilter{}, ""},
		{"empty map, unknown tiers", core.AlterationFilter{TiersBooleanMap: map[string]bool{}, IncludeUnknownTier: &yes}, ""},
		{"empty map, no unknown tiers", core.AlterationFilter{TiersBooleanMap: map[string]bool{}, IncludeUnknownTier: &no}, "~driver_tiers_filter IS NOT NULL"},
		{"all false, no unknown tiers", core.AlterationFilter{TiersBooleanMap: map[string]bool{"Class 1": false}, IncludeUnknownTier: &no}, "NULL"},
		{"all false, unknown tiers", core.AlterationFilter{TiersBooleanMap: map[string]bool{"Class 1": false}}, "~driver_tiers_filter IS NULL"},
		{"one tier, no unknown tiers", core.AlterationFilter{TiersBooleanMap: map[string]bool{"Class 1": true}, IncludeUnknownTier: &no}, "~driver_tiers_filter IN"},
	} {
		got := AlterationSQL{Filter: c.af, Args: core.NewArgs()}.driverClause()
		if part, ok := strings.CutPrefix(c.want, "~"); ok {
			if !strings.Contains(got, part) {
				t.Errorf("%s: got %q, want it to contain %q", c.name, got, part)
			}
		} else if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// The legacy gene tables list only real gene panels and have no
// numberOfAlteredCasesOnPanel, as Java's legacy ProfiledCasesCounter.
func TestLegacyGeneCounts(t *testing.T) {
	entrez := int64(7157)
	counts := []GeneAlterationCount{
		{NumberOfAlteredCases: 3, NumberOfAlteredCasesOnPanel: 3, TotalCount: 4, NumberOfProfiledCases: 10,
			MatchingGenePanelIDs: []string{"IMPACT468", "WES"}, EntrezGeneID: &entrez, HugoGeneSymbol: "TP53"},
		{NumberOfAlteredCases: 1, NumberOfAlteredCasesOnPanel: 1, TotalCount: 1, NumberOfProfiledCases: 10,
			MatchingGenePanelIDs: []string{"WES"}, EntrezGeneID: &entrez, HugoGeneSymbol: "TP53", profiledWES: 10, profiledAll: 12},
		// On no panel and no whole-exome samples: every profiled sample.
		{NumberOfAlteredCases: 1, NumberOfAlteredCasesOnPanel: 1, TotalCount: 1, NumberOfProfiledCases: 0,
			MatchingGenePanelIDs: []string{}, EntrezGeneID: &entrez, HugoGeneSymbol: "TP53", profiledAll: 12},
	}
	for i := range counts {
		counts[i] = counts[i].withEventKeys()
	}
	got, _ := json.Marshal(legacyGeneCounts(counts))
	want := `[{"numberOfAlteredCases":3,"totalCount":4,"numberOfProfiledCases":10,"matchingGenePanelIds":["IMPACT468"],"entrezGeneId":7157,"hugoGeneSymbol":"TP53","entrezGeneIds":[7157],"hugoGeneSymbols":["TP53"],"uniqueEventKey":"TP53"},` +
		`{"numberOfAlteredCases":1,"totalCount":1,"numberOfProfiledCases":10,"matchingGenePanelIds":[],"entrezGeneId":7157,"hugoGeneSymbol":"TP53","entrezGeneIds":[7157],"hugoGeneSymbols":["TP53"],"uniqueEventKey":"TP53"},` +
		`{"numberOfAlteredCases":1,"totalCount":1,"numberOfProfiledCases":12,"matchingGenePanelIds":[],"entrezGeneId":7157,"hugoGeneSymbol":"TP53","entrezGeneIds":[7157],"hugoGeneSymbols":["TP53"],"uniqueEventKey":"TP53"}]`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
