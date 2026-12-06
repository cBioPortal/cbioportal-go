package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHasUnknownJavaProperty(t *testing.T) {
	for _, c := range []struct {
		name, class, body string
		want              bool
	}{
		{"known filter", "StudyViewFilter", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"X","values":[{"value":"v"},{"start":1,"end":2},"bare"]}]}`, false},
		{"study view filter ignores unknown", "StudyViewFilter", `{"studyIds":["a"],"negateFilters":true}`, false},
		{"unknown in clinical filter", "StudyViewFilter", `{"clinicalDataFilters":[{"attributeId":"X","bogus":1}]}`, true},
		{"unknown in filter value", "StudyViewFilter", `{"clinicalDataFilters":[{"attributeId":"X","values":[{"value":"v","specialValue":">"}]}]}`, true},
		{"unknown in sample identifier", "StudyViewFilter", `{"sampleIdentifiers":[{"studyId":"a","sampleId":"b","x":1}]}`, true},
		{"unknown in gene filter", "StudyViewFilter", `{"geneFilters":[{"molecularProfileIds":["p"],"geneQueries":[[{"hugoGeneSymbol":"TP53"}]],"x":1}]}`, true},
		{"gene query ignores unknown", "StudyViewFilter", `{"geneFilters":[{"geneQueries":[[{"hugoGeneSymbol":"TP53","x":1}]]}]}`, false},
		{"alteration filter ignores unknown", "StudyViewFilter", `{"alterationFilter":{"x":1}}`, false},
		{"mutation data filter ignores unknown", "StudyViewFilter", `{"mutationDataFilters":[{"x":1}]}`, false},
		{"unknown in mutation data value", "StudyViewFilter", `{"mutationDataFilters":[{"values":[[{"x":1}]]}]}`, true},
		{"unknown in treatment filter", "StudyViewFilter", `{"patientTreatmentFilters":{"filters":[{"filters":[{"treatment":"t","x":1}]}]}}`, true},
		{"unknown in structural variant sub query", "StudyViewFilter", `{"structuralVariantFilters":[{"structVarQueries":[[{"gene2Query":{"x":1}}]]}]}`, true},
		{"unknown in count filter root", "ClinicalDataCountFilter", `{"attributes":[],"studyViewFilter":{},"x":1}`, true},
		{"unknown in count attribute", "ClinicalDataCountFilter", `{"attributes":[{"attributeId":"A","x":1}]}`, true},
		{"bin attribute ignores unknown", "ClinicalDataBinCountFilter", `{"attributes":[{"attributeId":"A","x":1}]}`, false},
		{"unknown in bins generator config", "ClinicalDataBinCountFilter", `{"attributes":[{"binsGeneratorConfig":{"x":1}}]}`, true},
		{"unknown in genomic bin filter", "GenomicDataBinCountFilter", `{"genomicDataBinFilters":[{"hugoGeneSymbol":"A","x":1}]}`, true},
		{"known genomic bin filter", "GenomicDataBinCountFilter", `{"genomicDataBinFilters":[{"hugoGeneSymbol":"A","profileType":"p","customBins":[1],"binMethod":"MEDIAN"}]}`, false},
		{"wrong shape is left to the decoder", "StudyViewFilter", `{"clinicalDataFilters":{"x":1},"sampleIdentifiers":"s"}`, false},
		{"not json", "StudyViewFilter", `{`, false},
	} {
		if got := hasUnknownJavaProperty([]byte(c.body), c.class); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestReadBodyRejectsUnknownJavaProperty(t *testing.T) {
	handler := BodyErrors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v map[string]any
		ReadBody(r, &v)
		w.WriteHeader(http.StatusOK)
	}))
	for _, c := range []struct {
		path, body string
		status     int
	}{
		{"/api/clinical-data-counts/fetch", `{"attributes":[{"attributeId":"A","x":1}]}`, 400},
		{"/api/clinical-data-counts/fetch", `{"attributes":[{"attributeId":"A"}]}`, 200},
		{"/api/filtered-samples/fetch", `{"clinicalDataFilters":[{"values":[{"x":1}]}]}`, 400},
		{"/api/legacy/filtered-samples/fetch", `{"clinicalDataFilters":[{"values":[{"x":1}]}]}`, 200},
		{"/api/other/fetch", `{"clinicalDataFilters":[{"values":[{"x":1}]}]}`, 200},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", c.path, strings.NewReader(c.body)))
		if w.Code != c.status {
			t.Errorf("%s %s: %d, want %d", c.path, c.body, w.Code, c.status)
		}
		if c.status == 400 && strings.TrimSpace(w.Body.String()) != `{"message":"`+MsgBadJSON+`"}` {
			t.Errorf("%s: body %s", c.path, w.Body.String())
		}
	}
}
