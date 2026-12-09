package contract

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Contracts from replaying production's logged requests (rewrite/java-v7-to-go/loggedgen).

// Discrete copy-number counts report the samples of the profile's matrix
// (genetic_profile_samples): the data file's samples, for a wide matrix and
// for a discrete-long file alike.
func TestContractDiscreteCopyNumberCountSamples(t *testing.T) {
	requireAPI(t)
	for profile, want := range map[string]float64{
		"ascn_test_study_cna": 6,   // wide matrix: its header's samples
		"study_es_0_gistic":   788, // discrete-long: the file's samples
	} {
		var d []map[string]any
		post(t, "/api/molecular-profiles/"+profile+"/discrete-copy-number-counts/fetch",
			[]map[string]any{{"entrezGeneId": 7157, "alteration": -2}}, &d)
		if len(d) != 1 {
			t.Fatalf("%s: %v", profile, d)
		}
		wantEq(t, d[0]["numberOfSamples"], want)
	}
}

// Variant counts: numberOfSamples is the size of the study's sequenced list;
// an identifier without a keyword has no row (production's
// mutation_count_by_keyword stores a missing keyword as the text "null",
// which `keyword IS NULL` does not match), a repeated identifier one row,
// and a profile that is not a mutation profile is not found.
func TestContractVariantCountsRows(t *testing.T) {
	requireAPI(t)
	var d []map[string]any
	post(t, "/api/molecular-profiles/study_es_0_mutations/variant-counts/fetch", []map[string]any{
		{"entrezGeneId": 7157, "keyword": "TP53 truncating"},
		{"entrezGeneId": 7157, "keyword": "TP53 truncating"},
		{"entrezGeneId": 7157},
	}, &d)
	if len(d) != 1 {
		t.Fatalf("variant counts: %v", d)
	}
	wantEq(t, d[0]["keyword"], "TP53 truncating")
	wantEq(t, d[0]["numberOfSamples"], float64(31))

	resp, body := rawDo(t, "POST", "/api/molecular-profiles/study_es_0_gistic/variant-counts/fetch",
		`[{"entrezGeneId":7157,"keyword":"TP53 truncating"}]`)
	if resp.StatusCode != 404 {
		t.Errorf("CNA profile: %d %s", resp.StatusCode, body)
	}
}

// With sample ids, mutation-data-counts answers one item per gene and
// profile type as the mapper's result map groups its rows: the mutation
// types under "mutations", then "Not Mutated" and "Not Profiled" items of
// their own, present (with count and uniqueCount 0) even when empty.
func TestContractMutationDataCountsWithSampleIDs(t *testing.T) {
	requireAPI(t)
	type count struct {
		Value       string   `json:"value"`
		Count       int      `json:"count"`
		UniqueCount *int     `json:"uniqueCount"`
		SampleIDs   []string `json:"sampleIds"`
	}
	var d []struct {
		HugoGeneSymbol string  `json:"hugoGeneSymbol"`
		ProfileType    string  `json:"profileType"`
		Counts         []count `json:"counts"`
	}
	post(t, "/api/mutation-data-counts/fetch?projection=DETAILED&includeSampleIds=true", map[string]any{
		"genomicDataFilters": []map[string]string{{"hugoGeneSymbol": "TP53", "profileType": "mutations"}},
		"studyViewFilter":    map[string]any{"studyIds": []string{"study_es_0"}},
	}, &d)
	types := map[string][]count{}
	for _, it := range d {
		wantEq(t, it.HugoGeneSymbol, "TP53")
		types[it.ProfileType] = it.Counts
	}
	if len(d) != 3 || len(types["mutations"]) == 0 || len(types["Not Mutated"]) != 1 || len(types["Not Profiled"]) != 1 {
		t.Fatalf("items: %+v", d)
	}
	wantEq(t, types["Not Mutated"][0].Value, "NOT_MUTATED")
	np := types["Not Profiled"][0]
	if np.Value != "NOT_PROFILED" || np.UniqueCount == nil || *np.UniqueCount != np.Count || len(np.SampleIDs) != np.Count {
		t.Errorf("not profiled: %+v", np)
	}

	// A study whose samples are all profiled: the not-profiled item counts 0.
	d = nil
	post(t, "/api/mutation-data-counts/fetch?projection=DETAILED&includeSampleIds=true", map[string]any{
		"genomicDataFilters": []map[string]string{{"hugoGeneSymbol": "TP53", "profileType": "mutations"}},
		"studyViewFilter":    map[string]any{"studyIds": []string{"study_hg38"}},
	}, &d)
	for _, it := range d {
		if it.ProfileType == "Not Profiled" {
			c := it.Counts[0]
			if c.Count != 0 || c.UniqueCount == nil || *c.UniqueCount != 0 || c.SampleIDs != nil {
				t.Errorf("empty not profiled: %+v", c)
			}
			return
		}
	}
	t.Errorf("no Not Profiled item: %+v", d)
}

// With sample ids, the "Not Profiled" and "Not Mutated" items count only the
// samples the study view filter selects. Java's all_samples CTE ignores the
// filter and lists every sample of the studies as not profiled.
func TestContractMutationDataCountsNotProfiledFiltered(t *testing.T) {
	requireAPI(t)
	type item struct {
		ProfileType string `json:"profileType"`
		Counts      []struct {
			Count     int      `json:"count"`
			SampleIDs []string `json:"sampleIds"`
		} `json:"counts"`
	}
	filter := map[string]any{
		"genomicDataFilters": []map[string]string{{"hugoGeneSymbol": "TP53", "profileType": "mutations"}},
		"studyViewFilter": map[string]any{"sampleIdentifiers": []map[string]string{
			{"studyId": "study_es_0", "sampleId": "TEST_SAMPLE_1"},
			{"studyId": "study_es_0", "sampleId": "TCGA-A1-A0SJ-01"},
		}},
	}
	var d []item
	post(t, "/api/mutation-data-counts/fetch?projection=DETAILED&includeSampleIds=true", filter, &d)
	got := map[string][]string{}
	for _, it := range d {
		if it.ProfileType == "Not Profiled" || it.ProfileType == "Not Mutated" {
			wantEq(t, len(it.Counts), 1)
			wantEq(t, it.Counts[0].Count, len(it.Counts[0].SampleIDs))
			got[it.ProfileType] = it.Counts[0].SampleIDs
		}
	}
	wantEq(t, fmt.Sprint(got["Not Profiled"]), "[study_es_0_TCGA-A1-A0SJ-01]")
	wantEq(t, fmt.Sprint(got["Not Mutated"]), "[study_es_0_TEST_SAMPLE_1]")

	// SUMMARY counts the same filtered samples.
	var sum []struct {
		Counts []struct {
			Value string `json:"value"`
			Count int    `json:"count"`
		} `json:"counts"`
	}
	post(t, "/api/mutation-data-counts/fetch?projection=SUMMARY", filter, &sum)
	for _, it := range sum {
		for _, c := range it.Counts {
			if c.Value == "NOT_PROFILED" {
				wantEq(t, c.Count, 1)
			}
		}
	}
}

// mutation-data-counts without genomicDataFilters: the DETAILED table counts
// every mutated gene (the mapper's gene condition is empty), the SUMMARY pie
// has no genes to count.
func TestContractMutationDataCountsWithoutFilters(t *testing.T) {
	requireAPI(t)
	const body = `{"genomicDataFilters":[],"studyViewFilter":{"studyIds":["study_es_0"]}}`
	all := listOf(t, "POST", "/api/mutation-data-counts/fetch?projection=DETAILED", body)
	one := listOf(t, "POST", "/api/mutation-data-counts/fetch?projection=DETAILED",
		`{"genomicDataFilters":[{"hugoGeneSymbol":"TP53","profileType":"mutations"}],"studyViewFilter":{"studyIds":["study_es_0"]}}`)
	if len(one) != 1 || len(all) < 10 {
		t.Fatalf("%d genes without filters, %d for TP53", len(all), len(one))
	}
	if !slices.Contains(fieldOf(all, "hugoGeneSymbol"), "TP53") {
		t.Errorf("TP53 missing from the unfiltered counts")
	}
	wantEq(t, len(listOf(t, "POST", "/api/mutation-data-counts/fetch", body)), 0)
	// A genomic data filter without a gene: Java leaves hugoGeneSymbol null
	// and omits it.
	noGene := listOf(t, "POST", "/api/mutation-data-counts/fetch",
		`{"genomicDataFilters":[{"values":[{"value":"MUTATION"}],"profileType":"MUTATION"}],"studyViewFilter":{"studyIds":["study_es_0"]}}`)
	if len(noGene) != 1 {
		t.Fatalf("gene-less filter: %d items", len(noGene))
	}
	if _, ok := noGene[0]["hugoGeneSymbol"]; ok {
		t.Errorf("gene-less filter: hugoGeneSymbol present: %v", noGene[0])
	}
}

// clinical-data/fetch without identifiers names no samples or patients:
// an empty list, where Java fails with a 500 (it reads the identifiers of a
// filter that has none).
func TestClinicalDataFetchWithoutIdentifiers(t *testing.T) {
	requireAPI(t)
	for _, body := range []string{`{}`, `{"attributeIds":["OS_STATUS"]}`} {
		resp, b := rawDo(t, "POST", "/api/clinical-data/fetch?clinicalDataType=PATIENT", body)
		wantEq(t, resp.StatusCode, 200)
		wantEq(t, strings.TrimSpace(string(b)), "[]")
	}
}

// An identifier without an alteration, or without a protein position, is
// null in Java: the copy-number count leaves the alteration out and counts
// no altered samples, and the count by position is null.
func TestContractMissingIdentifierFields(t *testing.T) {
	requireAPI(t)
	var cna []map[string]any
	post(t, "/api/molecular-profiles/study_es_0_gistic/discrete-copy-number-counts/fetch",
		[]map[string]any{{"entrezGeneId": 7157}}, &cna)
	if len(cna) != 1 {
		t.Fatalf("copy-number counts: %v", cna)
	}
	_, hasAlteration := cna[0]["alteration"]
	_, hasAltered := cna[0]["numberOfSamplesWithAlterationInGene"]
	wantEq(t, []any{hasAlteration, hasAltered, cna[0]["numberOfSamples"]}, []any{false, false, float64(788)})

	var pos []map[string]any
	post(t, "/api/mutation-counts-by-position/fetch", []map[string]any{
		{"entrezGeneId": 7157}, {"entrezGeneId": 7157, "proteinPosStart": 1}, {"entrezGeneId": 7157, "proteinPosStart": 1, "proteinPosEnd": 400},
	}, &pos)
	if len(pos) != 3 || pos[0] != nil || pos[1] != nil || pos[2] == nil {
		t.Errorf("counts by position: %v", pos)
	}
}
