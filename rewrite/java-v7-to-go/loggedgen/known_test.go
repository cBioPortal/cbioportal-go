package main

import (
	"strings"
	"testing"
)

func TestExpect(t *testing.T) {
	for _, c := range []struct {
		method, target, body string
		want                 string // substring of the options; "" for none
	}{
		{"GET", "/api/session/virtual_study", "", "known="},
		{"POST", "/api/filtered-samples/fetch", `{"customDataFilters":[]}`, "known="},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["x"]}`, ""},
		{"GET", "/api/info", "", "ignore=gitBranch"},
		{"GET", "/api/matchminer/api/trial/NCT02465060", "", "known="},
		{"POST", "/api/proxy/bitly", "{}", "known="},
		{"GET", "/api/proxyfoo", "", ""},
		{"GET", "/api/info/", "", "ignore=gitBranch"},
		{"GET", "/api/v3/api-docs/public", "", "ignore=host,servers"},
		{"GET", "/api/v2/api-docs?group=default", "", "known="},
		{"GET", "/api/studies/", "", "known="},
		{"GET", "/api/studies/acc_tcga", "", "ignore=resourceCounts"},
		{"GET", "/api/studies/acc_tcga/samples", "", ""},
		{"POST", "/api/studies/fetch?projection=DETAILED", `["acc_tcga"]`, "ignore=allSampleCount,resourceCounts,treatmentCount"},
		{"POST", "/api/studies/fetch/", `["acc_tcga"]`, "ignore=allSampleCount,resourceCounts,treatmentCount"},
		{"GET", "/api/legacy/studies/acc_tcga/", "", "ignore=allSampleCount,resourceCounts,treatmentCount"},
		{"GET", "/api/legacy/studies?keyword=lung", "", "ignore=allSampleCount,resourceCounts,treatmentCount"},
		{"GET", "/api/legacy/studies?pageSize=7&pageNumber=3", "", "known="},
		{"GET", "/api/legacy/studies?keyword=breast&sortBy=name&direction=DESC&pageSize=5", "", "known-if-same-shape="},
		{"GET", "/api/patients?keyword=NR&projection=DETAILED&pageSize=3&sortBy=patientId", "", "known-if-same-shape="},
		{"GET", "/api/genes?keyword=TP5&sortBy=hugoGeneSymbol", "", "known-if-same-set="},
		{"GET", "/api/studies/s/patients?keyword=P-&sortBy=patientId", "", "known-if-same-set="},
		{"GET", "/api/genes?keyword=TP5", "", ""},
		{"GET", "/api/studies/s/clinical-data?pageNumber=6&pageSize=200", "", "known-if-same-shape="},
		{"GET", "/api/studies/s/clinical-data?attributeId=AGE", "", ""},
		{"GET", "/api/samples?keyword=ar&pageSize=3", "", "sortvalues=sampleId known-if-same-sort-values="},
		{"GET", "/api/patients?pageSize=5&pageNumber=0&keyword=TCGA-OR-A5J", "", "sortvalues=patientId known-if-same-sort-values="},
		{"GET", "/api/samples?keyword=ar", "", ""},
		{"POST", "/api/clinical-data-table/fetch?pageSize=500&sortBy=X", "{}", "sortvalues=value:clinicalAttributeId=X known-if-same-sort-values="},
		{"POST", "/api/clinical-data-table/fetch?pageSize=500&sortBy=patientId", "{}", "sortvalues=patientId:once known-if-same-sort-values="},
		{"POST", "/api/clinical-data-table/fetch?pageSize=500&sortBy=sampleId", "{}", "sortvalues=sampleId:once known-if-same-sort-values="},
		{"POST", "/api/clinical-data-table/fetch?pageSize=500&sortBy=A%20B", "{}", `known="Java orders by the sort value only`},
		{"POST", "/api/clinical-data-table/fetch?pageSize=500", "{}", "known-if-same-shape="},
		{"POST", "/api/clinical-data-table/fetch", "{}", `known="Java's default pageSize 0`},
		{"POST", "/api/clinical-data-table/fetch?pageSize=0", "{}", `known="Java's default pageSize 0`},
		{"POST", "/api/treatments/patient", `{"studyIds":["a","b"]}`, `known="Java's TreatmentServiceImpl groups`},
		{"POST", "/api/treatments/patient", `{"studyIds":["a"]}`, "known-if-empty="},
		{"POST", "/api/treatments/sample", `{"studyIds":["a","b"]}`, "known-if-empty="},
		{"POST", "/api/legacy/alteration-enrichments/fetch", `{"molecularProfileCasesGroupFilter":[{"molecularProfileCaseIdentifiers":[{"molecularProfileId":"a_mutations","caseId":"s1"},{"molecularProfileId":"b_mutations","caseId":"s2"}]}]}`, "known="},
		{"POST", "/api/alteration-enrichments/fetch", `{"molecularProfileCasesGroupFilter":[{"molecularProfileCaseIdentifiers":[{"molecularProfileId":"a_mutations","caseId":"s1"}]},{"molecularProfileCaseIdentifiers":[{"molecularProfileId":"a_mutations","caseId":"s2"}]}]}`, "known="},
		{"POST", "/api/structural-variant/fetch?projection=META", `{"molecularProfileIds":["p"]}`, `known="Java's controller has no projection`},
		{"POST", "/api/gene-panels/fetch?projection=META", `["WES"]`, `known="Java's controller has no projection`},
		{"POST", "/api/gene-panels/fetch", `["WES"]`, ""},
		{"GET", "/api/generic-assay-meta/p_profile?projection=META", "", `known="Java's controller has no projection`},
		{"GET", "/api/generic-assay-meta/p_profile", "", ""},
		{"POST", "/api/generic-assay-enrichments/fetch?enrichmentType=SAMPLE", `[{"name":"g0","molecularProfileCaseIdentifiers":[]}]`, "reltol=pValue:1e-6"},
		{"POST", "/api/expression-enrichments/fetch", `[]`, "reltol=pValue:1e-6"},
		{"POST", "/api/alteration-enrichments/fetch", `{"molecularProfileCasesGroupFilter":[{"name":"a"},{"name":"b"},{"name":"c"}]}`, "reltol=pValue:1e-6"},
		{"POST", "/api/legacy/alteration-enrichments/fetch", `{"molecularProfileCasesGroupFilter":[{"name":"a"},{"name":"b"},{"name":"c"},{"name":"d"}]}`, "reltol=pValue:1e-6"},
		{"POST", "/api/generic-assay-categorical-enrichments/fetch", `[]`, "reltol=pValue:1e-6,qValue:1e-6"},
		{"POST", "/api/clinical-data-enrichments/fetch", `{"groups":[]}`, "reltol=pValue:1e-6,score:1e-6"},
		{"POST", "/api/not-ready-yet/clinical-data-enrichments/fetch", `{"groups":[]}`, "ignore=studyId reltol=pValue:1e-6,score:1e-6"},
		{"POST", "/api/alteration-enrichments/fetch", `{"molecularProfileCasesGroupFilter":[{"name":"a"},{"name":"b"},{"name":"c"}]}`, `known="Java's AlterationEnrichmentUtil`},
		{"POST", "/api/genomic-data-counts/fetch", `{"genomicDataFilters":[{"hugoGeneSymbol":"CDKN2A","profileType":"cna"},{"hugoGeneSymbol":"MYC","profileType":"cna"}],"studyViewFilter":{"studyIds":["s"]}}`, "known="},
		{"POST", "/api/clinical-data-bin-counts/fetch?dataBinMethod=STATIC", `{"attributes":[{"attributeId":"DIAGNOSIS_AGE"}],"studyViewFilter":{"studyIds":["s"]}}`, `known="Java through v7.2.8 does not treat`},
		{"POST", "/api/clinical-data-bin-counts/fetch?dataBinMethod=STATIC", `{"attributes":[{"attributeId":"AGE_AT_DIAGNOSIS"}],"studyViewFilter":{"studyIds":["s"]}}`, "known-if-mixed-level="},
		{"POST", "/api/genomic-data-counts/fetch", `{"genomicDataFilters":[{"hugoGeneSymbol":"CDKN2A","profileType":"cna"}],"studyViewFilter":{"studyIds":["s"]}}`, ""},
		{"POST", "/api/molecular-profiles/p/mutations/fetch?projection=SUMMARY&pageSize=20000&pageNumber=18&sortBy=entrezGeneId", `{"sampleListId":"l"}`, `sortvalues=entrezGeneId known-if-same-sort-values="Java orders a profile's mutations by the gene only`},
		{"POST", "/api/molecular-profiles/p/mutations/fetch?projection=DETAILED", `{"sampleIds":["a","b"]}`, "known-if-a-subset="},
		{"POST", "/api/molecular-profiles/p/mutations/fetch?projection=DETAILED", `{"sampleListId":"l"}`, ""},
		{"GET", "/api/studies/s/patients/p/clinical-data?clinicalAttributeIds=SUBTYPE&pageSize=5", "", "known-if-same-shape="},
		{"GET", "/api/studies/s/patients/p/clinical-data?pageSize=5&sortBy=attributeId", "", ""},
		{"GET", "/api/studies/s/clinical-events?pageSize=10000&pageNumber=22&sortBy=startNumberOfDaysSinceDiagnosis", "", "sortvalues=startNumberOfDaysSinceDiagnosis known-if-same-sort-values="},
		{"GET", "/api/studies/s/clinical-events?pageSize=10000", "", ""},
		{"POST", "/api/legacy/clinical-data-counts/fetch", `{"attributes":[{"attributeId":"ETHNICITY"}],"studyViewFilter":{"studyIds":["a","b"],"clinicalDataFilters":[{"attributeId":"CANCER_STUDY","values":[{"value":"a"}]}]}}`, `known="Java's legacy StudyViewFilterApplier`},
		{"POST", "/api/legacy/filtered-samples/fetch", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"CANCER_STUDY","values":[{"value":"a"}]}]}`, `known="Java's legacy StudyViewFilterApplier`},
		{"POST", "/api/clinical-data-table/fetch?pageSize=500", `{"studyIds":["a"],"genericAssaySelectionFilters":[{"profileType":"armlevel_cna","patientLevel":false,"values":[[{"stableId":"1q_status","value":"Gain"}]]}]}`, `known="Java's legacy StudyViewFilterApplier has no step`},
		{"POST", "/api/clinical-data-counts/fetch", `{"attributes":[],"studyViewFilter":{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"CANCER_STUDY","values":[{"value":"a"}]}]}}`, "known-if-mixed-level="},
		{"POST", "/api/alteration-enrichments/fetch", `{"alterationEventTypes":{"includeUnknownStatus":false,"includeDriver":true}}`, `known="Java applies the alteration filter's none-selected`},
		{"POST", "/api/alteration-enrichments/fetch", `{"alterationEventTypes":{"tiersBooleanMap":{"Class 1":false}}}`, `known="Java applies the alteration filter's none-selected`},
		{"POST", "/api/mutated-genes/fetch", `{"studyIds":["a"],"alterationFilter":{"includeVUS":false}}`, `known="Java applies the alteration filter's none-selected`},
		{"POST", "/api/legacy/cna-genes/fetch", `{"studyViewFilter":{"studyIds":["a"],"alterationFilter":{"includeDriver":false}}}`, `known="Java applies the alteration filter's none-selected`},
		{"POST", "/api/mutated-genes/fetch", `{"studyIds":["a"],"alterationFilter":{"includeVUS":true,"tiersBooleanMap":{}}}`, ""},
		{"POST", "/api/mutated-genes/fetch", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"CT_SIZE","values":[{"end":0.75},{"start":0.75,"end":1},{"start":1}]}]}`, `known="Java's DataFilterUtil.mergeDataFilters`},
		// The study view's own bins of CT_SIZE, as a nightly request sends them.
		{"POST", "/api/mutated-genes/fetch", `{"clinicalDataFilters":[{"attributeId":"CT_SIZE","values":[{"end":0.75},{"start":0.75,"end":1},{"start":1,"end":1.25},{"start":1.25,"end":1.5},{"start":1.5,"end":1.75},{"start":1.75,"end":2},{"start":2,"end":2.25},{"start":2.25}]}],"studyIds":["luad_mskcc_2020","x"],"alterationFilter":{"includeVUS":true,"tiersBooleanMap":{}}}`, `known="Java's DataFilterUtil.mergeDataFilters`},
		{"POST", "/api/clinical-data-counts/fetch", `{"attributes":[],"studyViewFilter":{"studyIds":["a"],"genomicDataFilters":[{"hugoGeneSymbol":"G","profileType":"rna_seq","values":[{"end":1},{"start":1,"end":2.0},{"start":2}]}]}}`, `known="Java's DataFilterUtil.mergeDataFilters`},
		{"POST", "/api/mutated-genes/fetch", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"AGE","values":[{"start":1,"end":2}]},{"attributeId":"SEX","values":[{"value":"NA"}]}]}`, ""},
		{"POST", "/api/mutated-genes/fetch", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"CT_SIZE","values":[{"end":0.75},{"start":0.75},{"value":"NA"}]}]}`, `known="Java's DataFilterUtil.mergeDataFilters`},
		{"POST", "/api/legacy/mutated-genes/fetch", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"CT_SIZE","values":[{"end":0.75},{"start":0.75}]}]}`, ""},
		{"POST", "/api/mutated-genes/fetch", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"CT_SIZE","values":[{"end":0.75},{"start":1}]}]}`, ""},
		{"POST", "/api/mutated-genes/fetch", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"CT_SIZE","values":[{"end":0.75},{"start":0.75,"end":1},{"value":"NA"}]}]}`, ""},
		{"POST", "/api/mutated-genes/fetch", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"CT_SIZE","values":[{"end":1},{"start":0.5}]}]}`, ""},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["a"],"genomicDataFilters":[{"hugoGeneSymbol":"A","profileType":"rna_seq","values":[{"start":0,"end":1000},{"start":1000,"end":2500}]},{"hugoGeneSymbol":"B","profileType":"rna_seq","values":[{"value":"NA"}]}]}`, `known="Java's DataFilterUtil.mergeDataFilters`},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["a"],"genericAssayDataFilters":[{"stableId":"E","profileType":"ic50","values":[{"start":0,"end":1},{"start":1,"end":3}]},{"stableId":"L","profileType":"ic50","values":[{"value":"NA"}]}]}`, `known="Java's DataFilterUtil.mergeDataFilters`},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["a"],"genomicDataFilters":[{"hugoGeneSymbol":"B","profileType":"rna_seq","values":[{"value":"NA"}]},{"hugoGeneSymbol":"A","profileType":"rna_seq","values":[{"start":0,"end":1000},{"start":1000,"end":2500}]}]}`, ""},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["a"],"genomicDataFilters":[{"hugoGeneSymbol":"A","profileType":"rna_seq","values":[{"start":0,"end":1000}]},{"hugoGeneSymbol":"B","profileType":"rna_seq","values":[{"start":5,"end":6}]}]}`, ""},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["a"],"clinicalDataFilters":[{"attributeId":"AGE","values":[{"start":1,"end":2}]},{"attributeId":"X","values":[{"value":"NA"}]}]}`, ""},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["a"],"genomicDataFilters":[{"hugoGeneSymbol":"A","profileType":"rna_seq","values":[{"start":0,"end":1}]},{"hugoGeneSymbol":"B","profileType":"rna_seq","values":[]}]}`, ""},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["a"],"geneFilters":[{"molecularProfileIds":["a_gistic"],"geneQueries":[[{"hugoGeneSymbol":"TP53","alterations":["AMP","HOMDEL"]}]]}]}`, `known="Java's ClickhouseStudyViewFilterMapper renders a gene query`},
		{"POST", "/api/clinical-data-counts/fetch", `{"attributes":[],"studyViewFilter":{"studyIds":["a"],"geneFilters":[{"molecularProfileIds":["a_gistic"],"geneQueries":[[{"hugoGeneSymbol":"X"},{"hugoGeneSymbol":"TP53","alterations":["AMP","GAIN","HOMDEL"]}]]}]}}`, `known="Java's ClickhouseStudyViewFilterMapper renders a gene query`},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["a"],"geneFilters":[{"molecularProfileIds":["a_gistic"],"geneQueries":[[{"hugoGeneSymbol":"TP53","alterations":["AMP"]}]]}]}`, ""},
		{"POST", "/api/filtered-samples/fetch", `{"studyIds":["a"],"geneFilters":[{"molecularProfileIds":["a_mutations"],"geneQueries":[[{"hugoGeneSymbol":"TP53"}]]}]}`, ""},
		{"POST", "/api/legacy/filtered-samples/fetch", `{"studyIds":["a"],"geneFilters":[{"molecularProfileIds":["a_gistic"],"geneQueries":[[{"hugoGeneSymbol":"TP53","alterations":["AMP","HOMDEL"]}]]}]}`, ""},
		{"POST", "/api/molecular-profile-sample-counts/fetch", "{}", "ignore=label"},
		{"POST", "/api/sample-lists-counts/fetch", "{}", "ignore=label"},
		{"POST", "/api/molecular-profiles/p/mutations/fetch?pageSize=1000&pageNumber=452&projection=DETAILED", `{"sampleListId":"l"}`, "known-if-same-shape="},
		{"POST", "/api/molecular-profiles/p/mutations/fetch?pageSize=1000&sortBy=keyword", `{"sampleListId":"l"}`, ""},
		{"POST", "/api/molecular-profiles/p/mutations/fetch", `{"sampleListId":"l"}`, ""},
		{"GET", "/api/molecular-profiles/p/mutations?sampleListId=l&entrezGeneId=1&pageSize=5", "", "known-if-same-shape="},
		{"GET", "/api/samples?pageSize=10&pageNumber=36761&projection=DETAILED", "", "known="},
		{"GET", "/api/patients?pageSize=10&pageNumber=29059", "", "known="},
		{"GET", "/api/studies/s/samples?pageSize=10", "", "known="},
		{"GET", "/api/samples?pageSize=10&projection=ID", "", ""},
		{"GET", "/api/samples?pageSize=10&sortBy=sampleId", "", ""},
		{"GET", "/api/patients", "", ""},
		{"POST", "/api/treatments/patient?tier=Agent", `{"studyIds": ["acbc_mskcc_2015"]}`, "known-if-empty="},
		{"POST", "/api/treatments/sample?tier=Agent", `{"sampleIdentifiers": [{"studyId": "s", "sampleId": "a"}]}`, "known-if-empty="},
		{"POST", "/api/treatments/sample", `{"studyIds": ["s"], "tiersBooleanMap": {}}`, "known-if-empty="},
		{"POST", "/api/treatments/patient-counts/fetch?tier=Agent", `{"studyIds":["s"]}`, ""},
		// Paging go adds.
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number?sampleListId=l&pageSize=10&pageNumber=1", "", "known-if-a-subset="},
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number?sampleListId=l", "", ""},
		// The gene parameter go adds.
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number?entrezGeneId=8626&sampleListId=l", "", "known-if-a-subset="},
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number/?sampleListId=l&entrezGeneId=7157&projection=DETAILED", "", "known-if-a-subset="},
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number?sampleListId=l&entrezGeneId=", "", ""},
		{"POST", "/api/molecular-profiles/p_gistic/discrete-copy-number/fetch?entrezGeneId=7157", `{"sampleListId":"l"}`, ""},
		{"GET", "/api/sample-lists/l/sample-ids?pageSize=5", "", "known-if-a-subset="},
		{"GET", "/api/sample-lists/l/sample-ids", "", ""},
		{"GET", "/api/generic-assay-meta/p_profile?pageSize=100&pageNumber=5", "", "unordered known-if-a-subset="},
		{"GET", "/api/generic-assay-data/p/generic-assay/g?sortBy=value", "", "known-if-b-fails="},
		{"POST", "/api/molecular-data/fetch?pageSize=2&pageNumber=0", `{"molecularProfileIds":["p"]}`, "known-if-a-subset="},
		{"POST", "/api/genes/fetch?sortBy=hugoGeneSymbol", `["TP53"]`, "known-if-a-subset="},
		{"POST", "/api/mutation-data-counts/fetch?projection=DETAILED&includeSampleIds=true", `{"genomicDataFilters":[{"hugoGeneSymbol":"TP53","profileType":"mutations"}],"studyViewFilter":{"studyIds":["s"]}}`, `known="with sample ids, Java's getMutationCountsByType`},
		{"POST", "/api/mutation-data-counts/fetch?projection=DETAILED", `{"genomicDataFilters":[{"hugoGeneSymbol":"TP53","profileType":"mutations"}],"studyViewFilter":{"studyIds":["s"]}}`, ""},
		{"POST", "/api/genes/fetch?geneIdType=HUGO_GENE_SYMBOL", `["TP53"]`, ""},
		// Java 500s that go answers.
		{"POST", "/api/clinical-data/fetch", `{}`, "known="},
		{"POST", "/api/clinical-data/fetch?clinicalDataType=PATIENT", `{"attributeIds":["MSI_SCORE"]}`, "known="},
		{"POST", "/api/clinical-data/fetch", `{"identifiers":[{"studyId":"s","entityId":"a"}],"bogus":1}`, "known-if-b-empty="},
		{"POST", "/api/clinical-data/fetch", `{"identifiers":[{"studyId":"s","entityId":"a"}]}`, ""},
		{"POST", "/api/clinical-events-meta/fetch", `{"patientIdentifiers":[{"studyId":"s","patientId":"P01"},{"studyId":"s","patientId":"P02"}]}`, "known="},
		{"POST", "/api/clinical-events-meta/fetch", `{"patientIdentifiers":[{"studyId":"s","patientId":"P01"}],"bogus":1}`, "known-if-b-empty="},
		{"POST", "/api/clinical-events-meta/fetch", `{"patientIdentifiers":[{"studyId":"s","patientId":"P01"}]}`, ""},
		{"POST", "/api/survival-data/fetch", `{"attributeIdPrefix":"OS","patientIdentifiers":[{"studyId":"s","patientId":"P01"},{"studyId":"t","patientId":"P02"}]}`, "known="},
		{"POST", "/api/structural-variant/fetch", `{"structuralVariantQueries":[{"gene1":{"hugoSymbol":"ALK"},"gene2":{"specialValue":"ANY_GENE"}}]}`, "known-if-b-fails="},
		{"POST", "/api/structural-variant/fetch", `{"structuralVariantQueries":[{"gene1":{"entrezId":238}}]}`, "known-if-b-fails="},
		{"POST", "/api/structural-variant/fetch", `{"structuralVariantQueries":[{"gene1":{"entrezId":238},"gene2":{"specialValue":"ANY_GENE"}}]}`, ""},
		// A slashed POST whose filter Java's interceptor leaves unparsed.
		{"POST", "/api/clinical-data/fetch/?clinicalDataType=SAMPLE", `{"identifiers":[{"studyId":"s","entityId":"a"}]}`, "known-if-b-fails="},
		{"POST", "/api/clinical-data/fetch/", `{}`, "known-if-b-fails="},
		{"POST", "/api/clinical-events-meta/fetch/", `{"patientIdentifiers":[{"studyId":"s","patientId":"P01"}]}`, "known-if-b-fails="},
		{"POST", "/api/survival-data/fetch/", `{"attributeIdPrefix":"OS"}`, "known-if-b-fails="},
		{"POST", "/api/generic_assay_data/fetch/", `{"molecularProfileIds":["p"]}`, "known-if-b-fails="},
		{"POST", "/api/legacy/mutations/fetch/", `{"molecularProfileIds":["p"]}`, "known-if-b-fails="},
		{"POST", "/api/treatments/patient/?tier=Agent", `{"studyIds":["s"]}`, "known-if-b-fails="},
		{"POST", "/api/mutations/fetch", `{"molecularProfileIds":["p"],"sampleListId":"l"}`, "known-if-b-empty="},
		{"POST", "/api/mutations/fetch", `{"molecularProfileIds":["p"],"projection":"DETAILED"}`, "known-if-b-empty="},
		{"POST", "/api/legacy/mutations/fetch", `{"molecularProfileIds":["p"],"projection":"DETAILED"}`, "known-if-b-empty="},
		{"POST", "/api/mutations/fetch", `{"molecularProfileIds":["p"]}`, ""},
		{"POST", "/api/survival-data/fetch", `{"attributeIdPrefix":"OS","bogus":1}`, "known-if-b-empty="},
		{"POST", "/api/survival-data/fetch", `{"attributeIdPrefix":"OS"}`, ""},
		// Bodies of the 2026-11-30 night that Java's interceptor refused.
		{"POST", "/api/molecular-data/fetch", `{"molecularProfileId": "m", "entrezGeneIds": [5214], "sampleListId": "l"}`, "known-if-b-empty="},
		{"POST", "/api/molecular-data/fetch", `{"molecularProfileIds":["m"],"sampleIds":["a"],"entrezGeneIds":[9817]}`, "known-if-b-empty="},
		{"POST", "/api/molecular-data/fetch", `{"molecularProfileIds": ["m"], "entrezGeneIds": [5214], "sampleListId": "l"}`, "known-if-b-empty="},
		{"POST", "/api/mutations/fetch?projection=SUMMARY", `{"entrezGeneIds": [5728], "sampleListId": "l"}`, "known-if-b-empty="},
		{"POST", "/api/structural-variant/fetch?projection=DETAILED", `{"sampleListId":"l"}`, "known-if-b-empty="},
		{"POST", "/api/treatments/patient?tier=Agent", `{"studyIds":["s"]}`, "known-if-empty="},
		// Any other slashed /api/ path, which Java from v7.2.4 answers 404.
		{"GET", "/api/clinical-data/fetch/", "", slashedPath},
		{"GET", "/api/studies/s/?projection=SUMMARY", "", slashedPath},
		{"POST", "/api/clinical-data-counts/fetch/", `{"studyViewFilter":{"studyIds":["s"]}}`, slashedPath},
		{"POST", "/api/studies/fetch/", `["s"]`, "ignore=allSampleCount,resourceCounts,treatmentCount " + slashedPath},
		{"GET", "/results/", "", ""},
		// Java bugs in the data.
		{"POST", "/api/structuralvariant-counts/fetch", `{"studyIds":["s"]}`, "ignore=matchingGenePanelIds,numberOfProfiledCases"},
		{"GET", "/api/studies/s/significant-copy-number-regions?pageSize=10&projection=SUMMARY", "", "known="},
		{"GET", "/api/studies/s/significant-copy-number-regions?pageSize=10&sortBy=qValue", "", ""},
		{"POST", "/api/mutations/fetch?projection=DETAILED", `{"sampleMolecularIdentifiers":[{"molecularProfileId":"p","sampleId":"a"}]}`, "known-if-a-subset="},
		{"POST", "/api/legacy/mutations/fetch", `{"sampleMolecularIdentifiers":[]}`, "known-if-a-subset="},
		{"POST", "/api/genomic-data-bin-counts/fetch?dataBinMethod=DYNAMIC", `{"genomicDataBinFilters":[]}`, "known-if-b-subset="},
		{"POST", "/api/generic-assay-data-bin-counts/fetch", `{"genericAssayDataBinFilters":[]}`, "known-if-b-subset="},
		{"POST", "/api/clinical-data-bin-counts/fetch", `{"attributes":[]}`, "known-if-na-multiple="},
		{"POST", "/api/clinical-data-bin-counts/fetch?dataBinMethod=STATIC", `{"attributes":[]}`, "known-if-mixed-level="},
		{"POST", "/api/clinical-data-counts/fetch", `{"attributes":[]}`, "known-if-mixed-level="},
		{"POST", "/api/not-ready-yet/clinical-data-enrichments/fetch", `{"groups":[]}`, "known-if-mixed-level="},
		{"POST", "/api/molecular-profiles/p_mutations/variant-counts/fetch", `[{"entrezGeneId":1956,"keyword":"EGFR A289 missense"}]`, "known-if-a-subset="},
	} {
		got, _ := expect(c.method, c.target, c.body)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s %s: %q, want %q", c.method, c.target, got, c.want)
		}
	}
}

func TestSkip(t *testing.T) {
	for _, c := range []struct {
		method, target, body string
		want                 bool
	}{
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number?sampleListId=l&discreteCopyNumberEventType=ALL&projection=SUMMARY", "", true},
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number/?sampleListId=l&discreteCopyNumberEventType=ALL", "", true},
		{"POST", "/api/molecular-profiles/p_cna/discrete-copy-number/fetch?projection=SUMMARY&pageSize=3&discreteCopyNumberEventType=ALL", `{"sampleListId": "l"}`, true},
		{"POST", "/api/molecular-profiles/p_cna/discrete-copy-number/fetch?discreteCopyNumberEventType=ALL", `{"entrezGeneIds": [207], "sampleListId": "l"}`, false},
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number?sampleListId=l&entrezGeneIds=8880&discreteCopyNumberEventType=ALL", "", true},
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number?entrezGeneId=8626&sampleListId=l&discreteCopyNumberEventType=ALL", "", true},
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number?sampleListId=l", "", false},
		{"GET", "/api/molecular-profiles/p_gistic/discrete-copy-number-counts?discreteCopyNumberEventType=ALL", "", false},
		{"POST", "/api/molecular-profiles/p_gistic/molecular-data/fetch?projection=DETAILED&pageSize=500000&pageNumber=10", `{"sampleIds": ["s1", "s2"]}`, true},
		{"POST", "/api/molecular-data/fetch?pageNumber=1", `{"molecularProfileIds": ["p_mrna"]}`, true},
		{"GET", "/api/molecular-profiles/p_mrna/molecular-data?sampleListId=l&pageSize=10", "", true},
		{"POST", "/api/molecular-profiles/p_gistic/molecular-data/fetch?pageSize=10", `{"sampleIds": ["s1"], "entrezGeneIds": [7157]}`, false},
		{"POST", "/api/molecular-profiles/p_gistic/molecular-data/fetch", `{"sampleIds": ["s1"]}`, true},
		{"POST", "/api/molecular-data/fetch", `{"molecularProfileIds": ["p_mrna"], "sampleIds": ["s1"], "genes": ["CDK1"]}`, true},
		{"POST", "/api/molecular-data/fetch", `{"molecularProfileIds": ["p_mrna"], "entrezGeneIds": [983]}`, false},
		{"POST", "/api/molecular-data/fetch", `{"molecularProfileIds": ["p_mrna"], "entrezGeneIds": []}`, false},
		{"POST", "/api/molecular-profiles/p_cna/molecular-data/fetch", `{"entrezGeneIds": [` + strings.Repeat("1, ", maxGenes) + `2], "sampleListId": "l"}`, true},
		{"POST", "/api/molecular-profiles/p_cna/molecular-data/fetch", `{"entrezGeneIds": [` + strings.Repeat("1, ", maxGenes-1) + `2], "sampleListId": "l"}`, false},
		{"GET", "/api/molecular-profiles/p_mrna/molecular-data?sampleListId=l", "", false},
		{"POST", "/api/molecular-profiles/p_mrna/molecular-data/fetch?entrezGeneId=6124", `{"sampleIds": ["s1"]}`, true},
		{"POST", "/api/generic_assay_data/fetch", `{"genericAssayDataFilter": {"genericAssayStableIds": ["cg1"]}, "molecularProfileIds": ["p_methylation"]}`, true},
		{"POST", "/api/generic_assay_data/fetch", `{"genericAssayStableIds": ["cg1"], "molecularProfileIds": ["p_methylation"]}`, false},
	} {
		if got := skip(c.method, c.target, c.body); got != c.want {
			t.Errorf("%s %s %s: %v, want %v", c.method, c.target, c.body, got, c.want)
		}
	}
}

func TestAnnotate(t *testing.T) {
	in := "# head\n\n## get-info-1 unordered\nGET /api/info\n\n## post-x-1 unordered\nPOST /api/x/fetch\n{}\n" +
		"\n## get-session-1 unordered known=\"stale\"\nGET /api/session/a\n" +
		"\n# an old reason\n## get-studies-1 unordered ignore=old\nGET /api/studies/s\n" +
		"\n## get-dcn-1 unordered\nGET /api/molecular-profiles/p/discrete-copy-number?sampleListId=l&discreteCopyNumberEventType=ALL\n" +
		"\n## post-treatments-sample-1 unordered known=\"stale\"\nPOST /api/treatments/sample\n{\"studyIds\":[\"s\"]}\n" +
		"\n## post-clinical-1 unordered known-if-b-fails=\"stale\"\nPOST /api/clinical-data/fetch/\n{}\n" +
		"\n## post-mutations-1 unordered known-if-b-fails=\"stale\"\nPOST /api/mutations/fetch\n{\"bogus\":1}\n"
	var out, report strings.Builder
	if err := annotate(strings.NewReader(in), &out, &report); err != nil {
		t.Fatal(err)
	}
	opts := func(method, target, body string) string { o, _ := expect(method, target, body); return o }
	_, studyComment := expect("GET", "/api/studies/s", "")
	want := "# head\n\n# version fields describe the deployment\n## get-info-1 unordered ignore=" + versionFields +
		"\nGET /api/info\n\n## post-x-1 unordered\nPOST /api/x/fetch\n{}\n" +
		"\n## get-session-1 unordered " + opts("GET", "/api/session/a", "") + "\nGET /api/session/a\n" +
		"\n# " + studyComment + "\n## get-studies-1 unordered ignore=resourceCounts\nGET /api/studies/s\n" +
		"\n## post-treatments-sample-1 unordered " + opts("POST", "/api/treatments/sample", `{"studyIds":["s"]}`) +
		"\nPOST /api/treatments/sample\n{\"studyIds\":[\"s\"]}\n" +
		"\n## post-clinical-1 unordered " + opts("POST", "/api/clinical-data/fetch/", "{}") + "\nPOST /api/clinical-data/fetch/\n{}\n" +
		"\n## post-mutations-1 unordered " + opts("POST", "/api/mutations/fetch", `{"bogus":1}`) + "\nPOST /api/mutations/fetch\n{\"bogus\":1}\n"
	if out.String() != want {
		t.Errorf("annotate:\n%s\nwant:\n%s", out.String(), want)
	}
	if !strings.Contains(report.String(), "left out 1 ") {
		t.Errorf("report: %q", report.String())
	}
}
