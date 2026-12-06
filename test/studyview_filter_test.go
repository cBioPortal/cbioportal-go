package contract

import (
	"maps"
	"slices"
	"testing"
)

// Study-view filter contracts: every StudyViewFilter sub-filter narrows the
// sample set, and a chart's own filter is ignored when computing its counts.

func filteredCount(t *testing.T, filter map[string]any) int {
	t.Helper()
	var d []map[string]any
	post(t, "/api/filtered-samples/fetch", filter, &d)
	return len(d)
}

func es0(extra map[string]any) map[string]any {
	f := map[string]any{"studyIds": []string{"study_es_0"}}
	maps.Copy(f, extra)
	return f
}

func valueCounts(items []map[string]any, attr string) map[string]int {
	out := map[string]int{}
	for _, it := range items {
		if it["attributeId"] != attr {
			continue
		}
		for _, c := range it["counts"].([]any) {
			m := c.(map[string]any)
			out[m["value"].(string)] = int(m["count"].(float64))
		}
	}
	return out
}

var livingFilter = []map[string]any{{"attributeId": "OS_STATUS", "values": []map[string]any{{"value": "0:LIVING"}}}}

func TestContractFilterClinicalCategorical(t *testing.T) {
	requireAPI(t)
	wantEq(t, filteredCount(t, es0(map[string]any{"clinicalDataFilters": livingFilter})), 723)
}

func TestContractFilterClinicalNumericRangesMerged(t *testing.T) {
	requireAPI(t)
	f := es0(map[string]any{"clinicalDataFilters": []map[string]any{{
		"attributeId": "OS_MONTHS",
		"values":      []map[string]any{{"start": 0, "end": 6}, {"start": 6, "end": 12}},
	}}})
	wantEq(t, filteredCount(t, f), 286)
}

// Bins that together cover every number select the samples with a number,
// and with NA also the samples without one. Java joins such bins into one
// range without start or end and then reads it as no filter (NA passes) or,
// with NA selected, as a categorical filter (only NA passes).
func TestContractFilterClinicalNumericWholeRange(t *testing.T) {
	requireAPI(t)
	bins := []map[string]any{{"end": 6}, {"start": 6}}
	f := func(values []map[string]any) map[string]any {
		return es0(map[string]any{"clinicalDataFilters": []map[string]any{{"attributeId": "OS_MONTHS", "values": values}}})
	}
	wantEq(t, filteredCount(t, f(bins)), 810)
	wantEq(t, filteredCount(t, f(append(bins, map[string]any{"value": "NA"}))), 845)
	wantEq(t, filteredCount(t, f([]map[string]any{{"value": "NA"}})), 35)
}

// A numeric range together with NA selects the samples in the range and the
// samples without a number. Java fails with "SQL exception" for this
// combination.
func TestContractFilterClinicalNumericRangeAndNA(t *testing.T) {
	requireAPI(t)
	count := func(values ...map[string]any) int {
		return filteredCount(t, es0(map[string]any{"clinicalDataFilters": []map[string]any{{
			"attributeId": "OS_MONTHS", "values": values}}}))
	}
	rng, na := map[string]any{"start": 0, "end": 6}, map[string]any{"value": "NA"}
	wantEq(t, count(na), 35)
	wantEq(t, count(rng, na), count(rng)+count(na))
	wantEq(t, count(na, rng), count(rng)+count(na))
}

func TestContractFilterGeneMutation(t *testing.T) {
	requireAPI(t)
	f := es0(map[string]any{"geneFilters": []map[string]any{{
		"molecularProfileIds": []string{"study_es_0_mutations"},
		"geneQueries":         [][]map[string]any{{{"hugoGeneSymbol": "BRCA1"}}},
	}}})
	wantEq(t, filteredCount(t, f), 4)
}

func TestContractFilterGeneCnaAmp(t *testing.T) {
	requireAPI(t)
	f := es0(map[string]any{"geneFilters": []map[string]any{{
		"molecularProfileIds": []string{"study_es_0_gistic"},
		"geneQueries":         [][]map[string]any{{{"hugoGeneSymbol": "ERCC5", "alterations": []string{"AMP"}}}},
	}}})
	wantEq(t, filteredCount(t, f), 7)
}

// A gene query with several alterations selects the samples that have one of
// them in that gene. Java renders `gene = X AND (cna = a) OR (cna = b)`, so
// every alteration after the first matches any gene.
func TestContractFilterGeneSeveralAlterations(t *testing.T) {
	requireAPI(t)
	count := func(alterations ...string) int {
		return filteredCount(t, es0(map[string]any{"geneFilters": []map[string]any{{
			"molecularProfileIds": []string{"study_es_0_gistic"},
			"geneQueries":         [][]map[string]any{{{"hugoGeneSymbol": "ERCC5", "alterations": alterations}}},
		}}}))
	}
	amp, homdel, both := count("AMP"), count("HOMDEL"), count("AMP", "HOMDEL")
	if both < max(amp, homdel) || both > amp+homdel {
		t.Errorf("AMP %d, HOMDEL %d, both %d: want between the larger and the sum", amp, homdel, both)
	}
	wantEq(t, count("HOMDEL", "AMP"), both)
}

func TestContractFilterCaseList(t *testing.T) {
	requireAPI(t)
	wantEq(t, filteredCount(t, es0(map[string]any{"caseLists": [][]string{{"cnaseq"}}})), 788)
}

// A case list name matches literally. Java matches it with LIKE, where an
// underscore stands for any character, so "cna_eq" would select cnaseq.
func TestContractFilterCaseListNameIsLiteral(t *testing.T) {
	requireAPI(t)
	wantEq(t, filteredCount(t, es0(map[string]any{"caseLists": [][]string{{"cna_eq"}}})), 0)
}

func TestContractFilterGenomicDataCna(t *testing.T) {
	requireAPI(t)
	f := es0(map[string]any{"genomicDataFilters": []map[string]any{{
		"hugoGeneSymbol": "ERCC5", "profileType": "gistic", "values": []map[string]any{{"value": "2"}},
	}}})
	wantEq(t, filteredCount(t, f), 7)
}

func TestContractClinicalCountsIgnoreOwnFilter(t *testing.T) {
	requireAPI(t)
	var own, other []map[string]any
	post(t, "/api/clinical-data-counts/fetch", map[string]any{
		"attributes":      []map[string]any{{"attributeId": "OS_STATUS"}},
		"studyViewFilter": es0(map[string]any{"clinicalDataFilters": livingFilter}),
	}, &own)
	wantEq(t, valueCounts(own, "OS_STATUS")["1:DECEASED"], 87)
	post(t, "/api/clinical-data-counts/fetch", map[string]any{
		"attributes":      []map[string]any{{"attributeId": "SUBTYPE"}},
		"studyViewFilter": es0(map[string]any{"clinicalDataFilters": livingFilter}),
	}, &other)
	wantEq(t, valueCounts(other, "SUBTYPE")["Luminal A"], 210)
}

func TestContractMutationDataCountsSummary(t *testing.T) {
	requireAPI(t)
	var d []map[string]any
	post(t, "/api/mutation-data-counts/fetch?projection=SUMMARY", map[string]any{
		"genomicDataFilters": []map[string]any{{"hugoGeneSymbol": "BRCA1", "profileType": "mutations"}},
		"studyViewFilter":    es0(nil),
	}, &d)
	if len(d) != 1 {
		t.Fatalf("want 1 item, got %v", d)
	}
	c := d[0]["counts"].([]any)[0].(map[string]any)
	wantEq(t, []any{c["value"], c["count"]}, []any{"MUTATED", 4.0})
}

func TestContractGenomicDataCountsCna(t *testing.T) {
	requireAPI(t)
	var d []map[string]any
	post(t, "/api/genomic-data-counts/fetch", map[string]any{
		"genomicDataFilters": []map[string]any{{"hugoGeneSymbol": "ERCC5", "profileType": "gistic"}},
		"studyViewFilter":    es0(nil),
	}, &d)
	got := map[string]float64{}
	for _, it := range d {
		for _, c := range it["counts"].([]any) {
			m := c.(map[string]any)
			got[m["label"].(string)] = m["count"].(float64)
		}
	}
	wantEq(t, []float64{got["Amplified"], got["Homozygously deleted"]}, []float64{7, 2})
}

func TestContractTreatmentPatientCounts(t *testing.T) {
	requireAPI(t)
	var d struct {
		TotalPatients     int `json:"totalPatients"`
		PatientTreatments []struct {
			Treatment string `json:"treatment"`
			Count     int    `json:"count"`
		} `json:"patientTreatments"`
	}
	post(t, "/api/treatments/patient-counts/fetch", map[string]any{"studyIds": []string{"lgg_ucsf_2014_test_generic_assay"}}, &d)
	counts := map[string]int{}
	for _, p := range d.PatientTreatments {
		counts[p.Treatment] = p.Count
	}
	wantEq(t, []int{d.TotalPatients, counts["TMZ"]}, []int{10, 10})
}

func TestContractClinicalEventTypeCounts(t *testing.T) {
	requireAPI(t)
	var d []struct {
		EventType string `json:"eventType"`
		Count     int    `json:"count"`
	}
	post(t, "/api/clinical-event-type-counts/fetch", map[string]any{"studyIds": []string{"lgg_ucsf_2014_test_generic_assay"}}, &d)
	counts := map[string]int{}
	for _, e := range d {
		counts[e.EventType] = e.Count
	}
	wantEq(t, counts["TREATMENT"], 12)
}

func TestContractCustomDataCountsAndFilter(t *testing.T) {
	requireAPI(t)
	var created struct {
		ID string `json:"id"`
	}
	post(t, "/api/session/custom_data", map[string]any{
		"displayName": "contract custom", "datatype": "STRING", "patientAttribute": false,
		"origin": []string{"study_es_0"},
		"data": []map[string]any{
			{"studyId": "study_es_0", "sampleId": "TCGA-A1-A0SB-01", "patientId": "TCGA-A1-A0SB", "value": "red"},
			{"studyId": "study_es_0", "sampleId": "TCGA-A1-A0SB-02", "patientId": "TCGA-A1-A0SB", "value": "red"},
			{"studyId": "study_es_0", "sampleId": "TCGA-A1-A0SD-01", "patientId": "TCGA-A1-A0SD", "value": "blue"},
		},
	}, &created)
	var counts []map[string]any
	post(t, "/api/custom-data-counts/fetch", map[string]any{
		"attributes":      []map[string]any{{"attributeId": created.ID}},
		"studyViewFilter": es0(nil),
	}, &counts)
	wantEq(t, valueCounts(counts, created.ID), map[string]int{"red": 2, "blue": 1, "NA": 842})
	f := es0(map[string]any{"customDataFilters": []map[string]any{{
		"attributeId": created.ID, "values": []map[string]any{{"value": "red"}},
	}}})
	wantEq(t, filteredCount(t, f), 2)
}

func TestContractClinicalBinsQuartile(t *testing.T) {
	requireAPI(t)
	var d []map[string]any
	post(t, "/api/clinical-data-bin-counts/fetch?dataBinMethod=STATIC", map[string]any{
		"attributes":      []map[string]any{{"attributeId": "OS_MONTHS", "binMethod": "QUARTILE"}},
		"studyViewFilter": es0(nil),
	}, &d)
	var counts []float64
	for _, b := range d {
		counts = append(counts, b["count"].(float64))
	}
	wantEq(t, counts, []float64{202, 202, 203, 201, 33})
}

func TestContractComputedClinicalAttributes(t *testing.T) {
	requireAPI(t)
	var d []map[string]any
	post(t, "/api/clinical-data-counts/fetch", map[string]any{
		"attributes":      []map[string]any{{"attributeId": "SAMPLE_COUNT"}, {"attributeId": "MUTATION_COUNT"}},
		"studyViewFilter": es0(nil),
	}, &d)
	wantEq(t, valueCounts(d, "SAMPLE_COUNT"), map[string]int{"1": 838, "2": 2, "3": 1})
	if len(valueCounts(d, "MUTATION_COUNT")) == 0 {
		t.Errorf("MUTATION_COUNT missing: %v", d)
	}
}

// A generic assay filter on a profile type none of the studies has adds no
// condition (CategorizedGenericAssayDataCountFilter drops it); on a profile
// the studies have, it narrows the samples.
func TestContractFilterGenericAssayUnknownProfileType(t *testing.T) {
	requireAPI(t)
	all := filteredCount(t, es0(nil))
	filter := func(profileType string) map[string]any {
		return es0(map[string]any{"genericAssayDataFilters": []map[string]any{{
			"stableId": "17-AAG", "profileType": profileType,
			"values": []map[string]any{{"start": 0, "end": 0.1}}}}})
	}
	wantEq(t, filteredCount(t, filter("no_such_profile")), all)
	if n := filteredCount(t, filter("treatment_ic50")); n >= all {
		t.Errorf("a filter on treatment_ic50 selects %d of %d samples", n, all)
	}
}

// A clinical, genomic or generic assay data filter without values adds no
// condition (StudyViewFilterFactory drops it).
func TestContractFilterEmptyValuesAddNoCondition(t *testing.T) {
	requireAPI(t)
	all := filteredCount(t, es0(nil))
	empty := []map[string]any{}
	for name, extra := range map[string]map[string]any{
		"clinical":            {"clinicalDataFilters": []map[string]any{{"attributeId": "OS_STATUS", "values": empty}}},
		"clinical, no values": {"clinicalDataFilters": []map[string]any{{"attributeId": "OS_STATUS"}}},
		"genomic": {"genomicDataFilters": []map[string]any{{
			"hugoGeneSymbol": "BRCA1", "profileType": "mutations", "values": empty}}},
		"generic assay": {"genericAssayDataFilters": []map[string]any{{
			"stableId": "17-AAG", "profileType": "treatment_ic50", "values": empty}}},
	} {
		t.Run(name, func(t *testing.T) { wantEq(t, filteredCount(t, es0(extra)), all) })
	}
	f := es0(map[string]any{"clinicalDataFilters": append(slices.Clone(livingFilter),
		map[string]any{"attributeId": "OS_MONTHS", "values": empty})})
	wantEq(t, filteredCount(t, f), 723)
}
