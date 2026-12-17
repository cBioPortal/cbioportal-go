package parity

import (
	"strings"
	"testing"
)

func TestPublicReportLeavesOutQueryAndBody(t *testing.T) {
	in := reportInput{Day: "2026-12-17", Results: []Result{{
		Name: "post-x-1", Outcome: "differs", Count: 1,
		Request: "POST /api/x/fetch?sampleId=S1", Body: `{"geneList":"TP53 KRAS"}`,
		Diffs: []string{"$[0].a: 1 vs 2"},
	}}}
	full := report(in)
	if !strings.Contains(full, "sampleId=S1") || !strings.Contains(full, "TP53 KRAS") {
		t.Fatalf("full report lost the request:\n%s", full)
	}
	in.Public = true
	public := report(in)
	if strings.Contains(public, "sampleId=S1") || strings.Contains(public, "TP53 KRAS") {
		t.Fatalf("public report shows what the user sent:\n%s", public)
	}
	if !strings.Contains(public, "`POST /api/x/fetch`") {
		t.Fatalf("public report lost the endpoint:\n%s", public)
	}
}
