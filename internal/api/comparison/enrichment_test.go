package comparison

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/stats"
)

// TestEnrichmentPValueChiSquare pins the p-value of three or more groups:
// commons-math's chi-square test over every group, as Java's
// AlterationEnrichmentUtil computes it.
func TestEnrichmentPValueChiSquare(t *testing.T) {
	all := []CountSummary{{AlteredCount: 5, ProfiledCount: 40}, {AlteredCount: 12, ProfiledCount: 35}, {AlteredCount: 2, ProfiledCount: 50}}
	want := stats.CommonsChiSquareTest([][]int64{{5, 35}, {12, 23}, {2, 48}})
	if got := enrichmentPValue(all); got == nil || *got != want || math.IsNaN(*got) || *got <= 0 || *got >= 1 {
		t.Errorf("all profiled: %v, want %v", got, want)
	}

	// A group with no sample profiled for the gene is an empty row: the
	// test is NaN and the p-value 1, as in Java.
	partial := []CountSummary{{AlteredCount: 5, ProfiledCount: 40}, {AlteredCount: 0, ProfiledCount: 0}, {AlteredCount: 12, ProfiledCount: 35}}
	if got := enrichmentPValue(partial); got == nil || *got != 1 {
		t.Errorf("one group unprofiled: %v, want 1", got)
	}

	// Every profiled case altered: an empty column, NaN in commons-math, 1 as in Java.
	full := []CountSummary{{AlteredCount: 4, ProfiledCount: 4}, {AlteredCount: 3, ProfiledCount: 3}, {AlteredCount: 9, ProfiledCount: 9}}
	if got := enrichmentPValue(full); got == nil || *got != 1 {
		t.Errorf("all altered: %v, want 1", got)
	}
}

// TestEnrichmentPValueNoTest mirrors Java's AlterationEnrichmentScoreUtilTest:
// there is no p-value when no test can be run, and the row leaves the field
// out.
func TestEnrichmentPValueNoTest(t *testing.T) {
	for name, c := range map[string][]CountSummary{
		"one of two groups profiled":             {{AlteredCount: 0, ProfiledCount: 0}, {AlteredCount: 76, ProfiledCount: 8136}},
		"one of three groups profiled":           {{AlteredCount: 3, ProfiledCount: 30}, {AlteredCount: 0, ProfiledCount: 0}, {AlteredCount: 0, ProfiledCount: 0}},
		"no group profiled":                      {{AlteredCount: 0, ProfiledCount: 0}, {AlteredCount: 0, ProfiledCount: 0}},
		"more altered than profiled":             {{AlteredCount: 5, ProfiledCount: 3}, {AlteredCount: 2, ProfiledCount: 10}},
		"more altered than profiled, chi-square": {{AlteredCount: 5, ProfiledCount: 3}, {AlteredCount: 2, ProfiledCount: 10}, {AlteredCount: 1, ProfiledCount: 10}},
	} {
		got := enrichmentPValue(c)
		if got != nil {
			t.Errorf("%s: p = %v, want none", name, *got)
		}
		b, err := json.Marshal(AlterationEnrichment{Counts: c, EntrezGeneID: 675, HugoGeneSymbol: "BRCA2", PValue: got})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "pValue") {
			t.Errorf("%s: row %s has a pValue", name, b)
		}
	}

	p := 0.25
	b, _ := json.Marshal(AlterationEnrichment{Counts: []CountSummary{}, PValue: &p})
	if !strings.Contains(string(b), `"pValue":0.25`) {
		t.Errorf("row %s lacks its pValue", b)
	}
}
