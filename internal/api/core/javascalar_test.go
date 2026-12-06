package core

import "testing"

func TestBinOptionTypes(t *testing.T) {
	const class = "ClinicalDataBinCountFilter"
	wrap := func(options string) []byte {
		return []byte(`{"attributes":[{"attributeId":"AGE",` + options + `}]}`)
	}
	for _, c := range []struct {
		options string
		reject  bool
	}{
		{`"customBins":[20,40.5,"60"]`, false},
		{`"customBins":null`, false},
		{`"customBins":[]`, false},
		{`"customBins":"20"`, true},
		{`"customBins":[true]`, true},
		{`"customBins":[{"start":1,"end":2}]`, true},
		{`"customBins":["a"]`, true},
		{`"start":30,"end":"70"`, false},
		{`"start":""`, false},
		{`"start":null`, false},
		{`"start":"x"`, true},
		{`"end":true`, true},
		{`"end":[1]`, true},
		{`"disableLogScale":true`, false},
		{`"disableLogScale":"false"`, false},
		{`"disableLogScale":null`, false},
		{`"disableLogScale":"x"`, true},
		{`"disableLogScale":[]`, true},
		{`"binsGeneratorConfig":{"binSize":10,"anchorValue":"0"}`, false},
		{`"binsGeneratorConfig":{"binSize":"x"}`, true},
	} {
		if got := javaRejectsBody(wrap(c.options), class); got != c.reject {
			t.Errorf("%s: %v, want %v", c.options, got, c.reject)
		}
	}
	genomic := `{"genomicDataBinFilters":[{"hugoGeneSymbol":"A","customBins":["a"]}]}`
	if !javaRejectsBody([]byte(genomic), "GenomicDataBinCountFilter") {
		t.Errorf("%s: accepted", genomic)
	}
	assay := `{"genericAssayDataBinFilters":[{"stableId":"A","end":"x"}]}`
	if !javaRejectsBody([]byte(assay), "GenericAssayDataBinCountFilter") {
		t.Errorf("%s: accepted", assay)
	}
}
