package core

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/cbioportal/cbioportal-go/internal/databin"
)

// Java's request bodies are read by a Jackson mapper that rejects a property
// its class does not have (HttpMessageNotReadableException, a 400), except
// for the classes marked @JsonIgnoreProperties(ignoreUnknown = true): the
// study view filter, the alteration filters, the mutation data filter and the
// clinical data bin filter. This file holds those request classes as a table,
// for the column-store study view endpoints.

// javaClass describes the properties of one Java request class.
type javaClass struct {
	// tolerant classes ignore properties they do not have.
	tolerant bool
	// props maps each property to the class of its value: "" for a plain
	// value, "Name" for an object, "[]Name" for a list of them, "[][]Name"
	// for a list of lists, "=Name" for a value of the enum Name, and
	// "=Decimal", "=Decimals" (a list of them) and "=Boolean" for scalars.
	props map[string]string
}

var javaClasses = map[string]javaClass{
	"StudyViewFilter": {tolerant: true, props: map[string]string{
		"sampleIdentifiers": "[]SampleIdentifier", "studyIds": "", "clinicalDataFilters": "[]ClinicalDataFilter",
		"geneFilters": "[]GeneFilter", "structuralVariantFilters": "[]StudyViewStructuralVariantFilter",
		"sampleTreatmentFilters":        "AndedSampleTreatmentFilters",
		"sampleTreatmentGroupFilters":   "AndedSampleTreatmentFilters",
		"sampleTreatmentTargetFilters":  "AndedSampleTreatmentFilters",
		"patientTreatmentFilters":       "AndedPatientTreatmentFilters",
		"patientTreatmentGroupFilters":  "AndedPatientTreatmentFilters",
		"patientTreatmentTargetFilters": "AndedPatientTreatmentFilters",
		"genomicProfiles":               "", "genomicDataFilters": "[]GenomicDataFilter",
		"genericAssayDataFilters": "[]GenericAssayDataFilter", "genericAssaySelectionFilters": "[]GenericAssaySelectionFilter",
		"caseLists": "", "customDataFilters": "[]ClinicalDataFilter", "alterationFilter": "",
		"clinicalEventFilters": "[]DataFilter", "mutationDataFilters": "[]MutationDataFilter",
		"namespaceDataFilters": "[]NamespaceDataFilter",
	}},
	"SampleIdentifier": {props: map[string]string{"sampleId": "", "studyId": ""}},
	"ClinicalDataFilter": {props: map[string]string{
		"attributeId": "", "values": "[]DataFilterValue", "samples": "", "datatype": "", "displayName": "",
	}},
	"DataFilter":      {props: map[string]string{"values": "[]DataFilterValue"}},
	"DataFilterValue": {props: map[string]string{"start": "", "end": "", "value": ""}},
	"GenomicDataFilter": {props: map[string]string{
		"hugoGeneSymbol": "", "profileType": "", "values": "[]DataFilterValue",
	}},
	"GenericAssayDataFilter": {props: map[string]string{
		"stableId": "", "profileType": "", "values": "[]DataFilterValue",
	}},
	"GenericAssaySelectionFilter": {props: map[string]string{
		"profileType": "", "patientLevel": "", "values": "[][]GenericAssaySelectionValue",
	}},
	"GenericAssaySelectionValue": {props: map[string]string{"stableId": "", "value": ""}},
	"NamespaceDataFilter": {props: map[string]string{
		"outerKey": "", "innerKey": "", "values": "[][]DataFilterValue",
	}},
	"MutationDataFilter": {tolerant: true, props: map[string]string{"values": "[][]DataFilterValue"}},
	"GeneFilter":         {props: map[string]string{"molecularProfileIds": "", "geneQueries": ""}},
	"StudyViewStructuralVariantFilter": {props: map[string]string{
		"molecularProfileIds": "", "structVarQueries": "[][]StructuralVariantFilterQuery",
	}},
	"StructuralVariantFilterQuery": {tolerant: true, props: map[string]string{
		"gene1Query": "StructuralVariantGeneSubQuery", "gene2Query": "StructuralVariantGeneSubQuery",
	}},
	"StructuralVariantGeneSubQuery": {props: map[string]string{"hugoSymbol": "", "specialValue": "", "entrezId": ""}},
	"AndedSampleTreatmentFilters":   {props: map[string]string{"filters": "[]OredSampleTreatmentFilters"}},
	"OredSampleTreatmentFilters":    {props: map[string]string{"filters": "[]SampleTreatmentFilter"}},
	"SampleTreatmentFilter":         {props: map[string]string{"treatment": "", "time": ""}},
	"AndedPatientTreatmentFilters":  {props: map[string]string{"filters": "[]OredPatientTreatmentFilters"}},
	"OredPatientTreatmentFilters":   {props: map[string]string{"filters": "[]PatientTreatmentFilter"}},
	"PatientTreatmentFilter":        {props: map[string]string{"treatment": ""}},
	"BinsGeneratorConfig":           {props: map[string]string{"binSize": "=Decimal", "anchorValue": "=Decimal"}},
	"ClinicalDataBinFilter": {tolerant: true, props: map[string]string{
		"disableLogScale": "=Boolean", "customBins": "=Decimals", "start": "=Decimal", "end": "=Decimal",
		"binMethod": "=BinMethod", "binsGeneratorConfig": "BinsGeneratorConfig",
	}},
	"GenomicDataBinFilter": {props: map[string]string{
		"disableLogScale": "=Boolean", "customBins": "=Decimals", "start": "=Decimal", "end": "=Decimal", "binMethod": "=BinMethod",
		"binsGeneratorConfig": "BinsGeneratorConfig", "hugoGeneSymbol": "", "profileType": "",
	}},
	"GenericAssayDataBinFilter": {props: map[string]string{
		"disableLogScale": "=Boolean", "customBins": "=Decimals", "start": "=Decimal", "end": "=Decimal", "binMethod": "=BinMethod",
		"binsGeneratorConfig": "BinsGeneratorConfig", "stableId": "", "profileType": "",
	}},
	"ClinicalDataCountFilter": {props: map[string]string{
		"attributes": "[]ClinicalDataFilter", "studyViewFilter": "StudyViewFilter",
	}},
	"ClinicalDataBinCountFilter": {props: map[string]string{
		"attributes": "[]ClinicalDataBinFilter", "studyViewFilter": "StudyViewFilter",
	}},
	"GenomicDataCountFilter": {props: map[string]string{
		"genomicDataFilters": "[]GenomicDataFilter", "studyViewFilter": "StudyViewFilter",
	}},
	"GenericAssayDataCountFilter": {props: map[string]string{
		"genericAssayDataFilters": "[]GenericAssayDataFilter", "profileType": "", "studyViewFilter": "StudyViewFilter",
	}},
	"GenomicDataBinCountFilter": {props: map[string]string{
		"genomicDataBinFilters": "[]GenomicDataBinFilter", "studyViewFilter": "StudyViewFilter",
	}},
	"GenericAssayDataBinCountFilter": {props: map[string]string{
		"genericAssayDataBinFilters": "[]GenericAssayDataBinFilter", "studyViewFilter": "StudyViewFilter",
	}},
}

// javaEnums are the constants of the enums that request bodies name, in
// declaration order: Jackson reads a name exactly (after trimming) or an
// ordinal number.
var javaEnums = map[string][]string{
	"BinMethod": {"MEDIAN", "QUARTILE", "CUSTOM", "GENERATE"},
}

// JavaEnumConstant reads a JSON value as Jackson reads an enum of constants:
// null is absent (ok, empty), a string must name a constant exactly once
// trimmed, and a whole number is an ordinal. Anything else is not ok.
func JavaEnumConstant(v any, constants []string) (name string, ok bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case string:
		x = strings.TrimSpace(x)
		for _, c := range constants {
			if c == x {
				return c, true
			}
		}
	case json.Number:
		if n, err := strconv.Atoi(x.String()); err == nil && n >= 0 && n < len(constants) {
			return constants[n], true
		}
	}
	return "", false
}

// JavaBinMethod is the BinMethod constant a bin filter's binMethod value
// names; ok is false when Java rejects the value, and name is empty for null.
func JavaBinMethod(raw []byte) (name string, ok bool) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return "", false
	}
	return JavaEnumConstant(v, javaEnums["BinMethod"])
}

// javaDecimal reports whether Jackson reads v as a BigDecimal: null, a JSON
// number, or a string that is empty (null) or a decimal.
func javaDecimal(v any) bool {
	switch x := v.(type) {
	case nil, json.Number:
		return true
	case string:
		x = strings.TrimSpace(x)
		if x == "" {
			return true
		}
		_, err := databin.ParseDecimal(x)
		return err == nil
	}
	return false
}

// javaBoolean reports whether Jackson reads v as a Boolean: null, a boolean,
// a number, or the string "true" or "false" in any case (or an empty one).
func javaBoolean(v any) bool {
	switch x := v.(type) {
	case nil, bool, json.Number:
		return true
	case string:
		x = strings.ToLower(strings.TrimSpace(x))
		return x == "" || x == "true" || x == "false"
	}
	return false
}

// javaRequestClasses are the request classes of the column-store study view
// endpoints (ColumnarStoreStudyViewController), by path.
var javaRequestClasses = func() map[string]string {
	m := map[string]string{
		"/api/clinical-data-counts/fetch":          "ClinicalDataCountFilter",
		"/api/clinical-data-bin-counts/fetch":      "ClinicalDataBinCountFilter",
		"/api/custom-data-bin-counts/fetch":        "ClinicalDataBinCountFilter",
		"/api/genomic-data-counts/fetch":           "GenomicDataCountFilter",
		"/api/mutation-data-counts/fetch":          "GenomicDataCountFilter",
		"/api/generic-assay-data-counts/fetch":     "GenericAssayDataCountFilter",
		"/api/genomic-data-bin-counts/fetch":       "GenomicDataBinCountFilter",
		"/api/generic-assay-data-bin-counts/fetch": "GenericAssayDataBinCountFilter",
	}
	for _, p := range []string{
		"filtered-samples", "mutated-genes", "molecular-profile-sample-counts", "cna-genes", "structuralvariant-genes",
		"sample-lists-counts", "clinical-data-density-plot", "clinical-data-violin-plots", "clinical-event-type-counts",
		"treatments/patient-counts", "treatments/sample-counts",
	} {
		m["/api/"+p+"/fetch"] = "StudyViewFilter"
	}
	return m
}()

// javaRejectsBody reports whether the body has a property that a strict Java
// request class on the way does not have, or an enum value that is no
// constant. Values of an unexpected shape are left to the decoder.
func javaRejectsBody(raw []byte, class string) bool {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return false
	}
	return unknownIn(v, class)
}

func unknownIn(v any, spec string) bool {
	if spec == "" {
		return false
	}
	switch spec {
	case "=Decimal":
		return !javaDecimal(v)
	case "=Decimals":
		if list, isList := v.([]any); isList {
			for _, e := range list {
				if !javaDecimal(e) {
					return true
				}
			}
			return false
		}
		return v != nil
	case "=Boolean":
		return !javaBoolean(v)
	}
	if enum, ok := strings.CutPrefix(spec, "="); ok {
		_, valid := JavaEnumConstant(v, javaEnums[enum])
		return !valid
	}
	if rest, ok := strings.CutPrefix(spec, "[]"); ok {
		list, isList := v.([]any)
		if !isList {
			return false
		}
		for _, e := range list {
			if unknownIn(e, rest) {
				return true
			}
		}
		return false
	}
	obj, isObj := v.(map[string]any)
	class, known := javaClasses[spec]
	if !isObj || !known {
		return false
	}
	for k, child := range obj {
		childSpec, has := class.props[k]
		if !has {
			if !class.tolerant {
				return true
			}
			continue
		}
		if unknownIn(child, childSpec) {
			return true
		}
	}
	return false
}
