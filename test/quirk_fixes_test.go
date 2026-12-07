package contract

import (
	"slices"
	"testing"
)

// Java reads the sort attribute's metadata and fails with a 500 when the
// attribute does not exist (ClinicalDataMyBatisRepository). go answers the
// table, with the samples in sample id order, as the page it would give for
// a sort by sampleId.
func TestClinicalTableUnknownSortAttribute(t *testing.T) {
	requireAPI(t)
	bySample := clinicalTable(t, "pageSize=10000&sortBy=sampleId")
	unknown := clinicalTable(t, "pageSize=10000&sortBy=NO_SUCH_ATTRIBUTE")
	if len(bySample) == 0 {
		t.Fatal("the fixture study has no samples")
	}
	wantEq(t, len(unknown), len(bySample))
	for key := range bySample {
		if _, ok := unknown[key]; !ok {
			t.Errorf("sample %s is missing from the unknown-attribute table", key)
		}
	}
}

// Java fails with a 500 for projection=ID of generic assay data. go answers
// the same rows as the default projection.
func TestGenericAssayDataProjectionID(t *testing.T) {
	requireAPI(t)
	const path = "/api/generic-assay-data/study_es_0_generic_assay_patient_test/generic-assay/test_patient_generic_assay_1"
	var summary, idOnly []map[string]any
	get(t, path, &summary)
	get(t, path+"?projection=ID", &idOnly)
	if len(summary) == 0 {
		t.Fatal("no generic assay data")
	}
	wantEq(t, len(idOnly), len(summary))
	wantEq(t, ids(idOnly, "sampleId"), ids(summary, "sampleId"))
}

// GeneServiceImpl.filterGenesWithMultipleEntrezIds sorts every page by gene
// symbol, so sortBy there only picks the genes of the page. go gives the
// page in sortBy order: Entrez id by default, either direction on request.
func TestGenesPageFollowsSortBy(t *testing.T) {
	requireAPI(t)
	entrez := func(query string) []int {
		var genes []map[string]any
		get(t, "/api/genes?pageSize=30&"+query, &genes)
		out := make([]int, len(genes))
		for i, g := range genes {
			out[i] = int(g["entrezGeneId"].(float64))
		}
		return out
	}
	asc := entrez("sortBy=entrezGeneId&direction=ASC")
	if len(asc) < 2 {
		t.Fatalf("want a page of genes, got %d", len(asc))
	}
	if !slices.IsSorted(asc) {
		t.Errorf("ascending by Entrez id: %v", asc)
	}
	desc := entrez("sortBy=entrezGeneId&direction=DESC")
	if len(desc) < 2 || !slices.IsSortedFunc(desc, func(a, b int) int { return b - a }) {
		t.Errorf("descending by Entrez id: %v", desc)
	}
	wantEq(t, entrez(""), entrez("sortBy=entrezGeneId"))
}

// A numeric filter on a patient-level generic assay profile selects the
// samples of the patients whose value is in the range; it is not ignored.
// Patient TCGA-A1-A0SB has 0.3703 on both of its samples, TCGA-A1-A0SD
// has 0.0104.
func TestPatientLevelGenericAssayNumericFilter(t *testing.T) {
	requireAPI(t)
	filter := func(start, end float64) map[string]any {
		return es0(map[string]any{"genericAssayDataFilters": []map[string]any{{
			"stableId": "test_patient_generic_assay_1", "profileType": "generic_assay_patient_test",
			"values": []map[string]any{{"start": start, "end": end}}}}})
	}
	var rows []map[string]any
	post(t, "/api/filtered-samples/fetch", filter(0.3, 0.4), &rows)
	got := ids(rows, "sampleId")
	slices.Sort(got)
	wantEq(t, got, []string{"TCGA-A1-A0SB-01", "TCGA-A1-A0SB-02"})
	if n := filteredCount(t, filter(0.01, 0.02)); n != 1 {
		t.Errorf("a range holding only TCGA-A1-A0SD's value selects %d samples, want 1", n)
	}
}
