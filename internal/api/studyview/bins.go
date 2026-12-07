package studyview

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
	"github.com/cbioportal/cbioportal-go/internal/databin"
)

// Study-view histogram endpoints. Values are gathered twice: over the study /
// sample-identifier scope only (bins come from this unfiltered data so a chart
// keeps its bins as filters change) and over the full filter minus the chart's
// own selection (which supplies the counts). Binning itself is the
// Java-equivalent databin package.

// binFilterOpts are the DataBinFilter fields shared by every bin request.
type binFilterOpts struct {
	DisableLogScale     bool                         `json:"disableLogScale"`
	CustomBins          []databin.Decimal            `json:"customBins"`
	BinMethod           *string                      `json:"binMethod"`
	BinsGeneratorConfig *databin.BinsGeneratorConfig `json:"binsGeneratorConfig"`
	Start               *databin.Decimal             `json:"start"`
	End                 *databin.Decimal             `json:"end"`
}

// binMethodField distinguishes an absent binMethod (CUSTOM) from JSON null (NONE).
type binMethodField struct {
	set   bool
	value *string
}

func (o binFilterOpts) options(method string, nonClinical bool, rawBinMethod binMethodField) databin.Options {
	opts := databin.Options{
		Method:              databin.Dynamic,
		CustomBins:          o.CustomBins,
		BinsGeneratorConfig: o.BinsGeneratorConfig,
		DisableLogScale:     o.DisableLogScale,
		Start:               o.Start,
		End:                 o.End,
		NonClinical:         nonClinical,
	}
	// Java's @RequestParam(defaultValue = "DYNAMIC"): a missing or empty
	// dataBinMethod bins dynamically.
	if strings.EqualFold(method, "STATIC") {
		opts.Method = databin.Static
	}
	switch {
	case rawBinMethod.set && rawBinMethod.value == nil:
		opts.BinMethod = databin.BinMethodNone
	case rawBinMethod.value != nil:
		opts.BinMethod = databin.BinMethod(strings.ToUpper(*rawBinMethod.value))
	}
	return opts
}

// rawBinMethods reports, per filter index, whether binMethod was present and
// its value (null included), which encoding/json cannot distinguish directly.
// A value is read as Jackson reads the enum: trimmed, or as an ordinal.
func rawBinMethods(filters []json.RawMessage) []binMethodField {
	out := make([]binMethodField, len(filters))
	for i, raw := range filters {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		v, ok := m["binMethod"]
		if !ok {
			continue
		}
		out[i].set = true
		if name, valid := core.JavaBinMethod(v); valid {
			if name != "" {
				out[i].value = &name
			}
			continue
		}
		var s *string
		json.Unmarshal(v, &s)
		out[i].value = s
	}
	return out
}

// partial keeps only the study / sample-identifier scope.
func (f studyViewFilter) partial() studyViewFilter {
	return studyViewFilter{StudyIDs: f.StudyIDs, SampleIdentifiers: f.SampleIdentifiers}
}

func toValues(counts []ClinicalDataCount) []databin.Value {
	out := make([]databin.Value, len(counts))
	for i, c := range counts {
		out[i] = databin.Value{Value: c.Value, Count: int(c.Count)}
	}
	return out
}

func countsByAttr(items []ClinicalDataCountItem) map[string][]databin.Value {
	out := map[string][]databin.Value{}
	for _, it := range items {
		out[it.AttributeID] = toValues(it.Counts)
	}
	return out
}

// decodeBinRequest decodes the body into v and returns the raw filter list
// under key so binMethod presence can be inspected.
func decodeBinRequest(r *http.Request, v any, key string) []json.RawMessage {
	var raw map[string]json.RawMessage
	body := json.RawMessage{}
	core.ReadBody(r, &body)
	core.DecodeJSON(body, v)
	json.Unmarshal(body, &raw)
	var filters []json.RawMessage
	json.Unmarshal(raw[key], &filters)
	return filters
}

// binRequest is the body of the clinical and custom data bin counts.
type binRequest struct {
	Attributes []struct {
		AttributeID string `json:"attributeId"`
		binFilterOpts
	} `json:"attributes"`
	StudyViewFilter studyViewFilter `json:"studyViewFilter"`
}

func (s Server) clinicalDataBinCountsFetch(w http.ResponseWriter, r *http.Request) {
	var f binRequest
	rawFilters := decodeBinRequest(r, &f, "attributes")
	s.clinicalBins(w, r, f, rawFilters)
}

func (s Server) clinicalBins(w http.ResponseWriter, r *http.Request, f binRequest, rawFilters []json.RawMessage) {
	methods := rawBinMethods(rawFilters)
	svf := f.StudyViewFilter
	if len(f.Attributes) == 1 {
		svf = svf.withoutClinical(f.Attributes[0].AttributeID)
	}
	ids := make([]string, len(f.Attributes))
	for i, a := range f.Attributes {
		ids[i] = a.AttributeID
	}
	method := r.URL.Query().Get("dataBinMethod")
	unfilteredItems, err := s.clinicalDataCounts(svf.partial(), ids)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	filteredItems, err := s.clinicalDataCounts(svf, ids)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	unfiltered, filtered := countsByAttr(unfilteredItems), countsByAttr(filteredItems)
	out := []databin.Bin{}
	for i, a := range f.Attributes {
		if _, known := unfiltered[a.AttributeID]; !known {
			if _, known := filtered[a.AttributeID]; !known {
				continue
			}
		}
		bins, err := databin.Calculate(a.AttributeID, unfiltered[a.AttributeID], filtered[a.AttributeID],
			a.binFilterOpts.options(method, false, methods[i]))
		if err != nil {
			core.Fail(w, r, err)
			return
		}
		out = append(out, bins...)
	}
	core.WriteJSON(w, out)
}

// scopedValueCounts counts, for each (entity, profile type) key, the non-NA
// values of table t over two study-view scopes in one query, and adds each
// scope's remaining cases as NA.
// keyCol names the entity column and valueCol the value column; naSQL is the
// predicate that marks a value as NA; unit is the case column counted
// (sample_unique_id, or patient_unique_id for a patient-level profile).
func (s Server) scopedValueCounts(t core.KeyedTable, keyCol, valueCol, naSQL, unit string, keys [][2]string,
	unfilteredScope, filteredScope studyViewFilter) (unfiltered, filtered map[[2]string][]databin.Value, err error) {
	unfiltered, filtered = map[[2]string][]databin.Value{}, map[[2]string][]databin.Value{}
	if len(keys) == 0 {
		return
	}
	args := core.NewArgs()
	scopes := fmt.Sprintf("WITH unfiltered AS (%s), filtered AS (%s) ",
		s.filterSQL(args, unfilteredScope), s.filterSQL(args, filteredScope))
	// Both scopes' samples belong to their studies, the key range read.
	both := studyViewFilter{StudyIDs: append(unfilteredScope.scopeStudies(), filteredScope.scopeStudies()...)}.scope()
	type totalRow struct {
		U uint64 `json:"u"`
		F uint64 `json:"f"`
	}
	total := "SELECT (SELECT count() FROM unfiltered) AS u, (SELECT count() FROM filtered) AS f"
	if unit == "patient_unique_id" {
		samples := both.From(args, core.TSampleDerived)
		total = "SELECT (SELECT uniqExact(patient_unique_id) FROM " + samples + " AND sample_unique_id IN (SELECT sample_unique_id FROM unfiltered)) AS u, " +
			"(SELECT uniqExact(patient_unique_id) FROM " + samples + " AND sample_unique_id IN (SELECT sample_unique_id FROM filtered)) AS f"
	}
	totals, err := core.QueryA[totalRow](s.CH, scopes+total, args)
	if err != nil {
		return nil, nil, err
	}
	var totalU, totalF uint64
	if len(totals) > 0 {
		totalU, totalF = totals[0].U, totals[0].F
	}
	type row struct {
		Key         string `json:"key"`
		ProfileType string `json:"profileType"`
		Value       string `json:"value"`
		U           uint64 `json:"u"`
		F           uint64 `json:"f"`
	}
	// Rows are counted per sample; a patient-level profile counts patients.
	countIf := "countIf("
	if unit == "patient_unique_id" {
		countIf = "uniqExactIf(patient_unique_id, "
	}
	// Tables with a study column read the scopes' studies; the others
	// (generic_assay_data_derived) lead their key with the keys' columns.
	from := t.Name + " WHERE 1"
	if t.Study != "" {
		from = both.From(args, t)
	}
	rows, err := core.QueryA[row](s.CH, fmt.Sprintf(scopes+
		"SELECT %[1]s AS key, profile_type AS profileType, %[2]s AS value, "+
		"%[6]ssample_unique_id IN (SELECT sample_unique_id FROM unfiltered)) AS u, "+
		"%[6]ssample_unique_id IN (SELECT sample_unique_id FROM filtered)) AS f "+
		"FROM %[3]s AND (%[1]s, profile_type) IN %[4]s AND NOT %[5]s "+
		"AND (sample_unique_id IN (SELECT sample_unique_id FROM unfiltered) OR sample_unique_id IN (SELECT sample_unique_id FROM filtered)) "+
		"GROUP BY key, profileType, value",
		keyCol, valueCol, from, args.Pairs(keys), naSQL, countIf), args)
	if err != nil {
		return nil, nil, err
	}
	sumU, sumF := map[[2]string]uint64{}, map[[2]string]uint64{}
	for _, r := range rows {
		k := [2]string{r.Key, r.ProfileType}
		if r.U > 0 {
			unfiltered[k] = append(unfiltered[k], databin.Value{Value: r.Value, Count: int(r.U)})
			sumU[k] += r.U
		}
		if r.F > 0 {
			filtered[k] = append(filtered[k], databin.Value{Value: r.Value, Count: int(r.F)})
			sumF[k] += r.F
		}
	}
	seen := map[[2]string]bool{}
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		if totalU > sumU[k] {
			unfiltered[k] = append(unfiltered[k], databin.Value{Value: "NA", Count: int(totalU - sumU[k])})
		}
		if totalF > sumF[k] {
			filtered[k] = append(filtered[k], databin.Value{Value: "NA", Count: int(totalF - sumF[k])})
		}
	}
	return
}

type GenomicDataBin struct {
	SpecialValue   *string          `json:"specialValue,omitempty"`
	Start          *databin.Decimal `json:"start,omitempty"`
	End            *databin.Decimal `json:"end,omitempty"`
	Count          int              `json:"count"`
	HugoGeneSymbol string           `json:"hugoGeneSymbol"`
	ProfileType    string           `json:"profileType"`
}

func (s Server) genomicDataBinCountsFetch(w http.ResponseWriter, r *http.Request) {
	var f struct {
		GenomicDataBinFilters []struct {
			HugoGeneSymbol string `json:"hugoGeneSymbol"`
			ProfileType    string `json:"profileType"`
			binFilterOpts
		} `json:"genomicDataBinFilters"`
		StudyViewFilter studyViewFilter `json:"studyViewFilter"`
	}
	methods := rawBinMethods(decodeBinRequest(r, &f, "genomicDataBinFilters"))
	svf := f.StudyViewFilter
	if len(f.GenomicDataBinFilters) == 1 {
		g := f.GenomicDataBinFilters[0]
		svf = svf.withoutGenomic(g.HugoGeneSymbol, g.ProfileType)
	}
	keys := make([][2]string, len(f.GenomicDataBinFilters))
	for i, g := range f.GenomicDataBinFilters {
		keys[i] = [2]string{g.HugoGeneSymbol, g.ProfileType}
	}
	unfiltered, filtered, err := s.scopedValueCounts(core.TGeneticAlterationDerived, "hugo_gene_symbol", "alteration_value",
		isNASQL("assumeNotNull(alteration_value)"), "sample_unique_id", keys, svf.partial(), svf)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	method := r.URL.Query().Get("dataBinMethod")
	out := []GenomicDataBin{}
	for i, g := range f.GenomicDataBinFilters {
		bins, err := databin.Calculate(g.HugoGeneSymbol+g.ProfileType, unfiltered[keys[i]], filtered[keys[i]],
			g.binFilterOpts.options(method, true, methods[i]))
		if err != nil {
			core.Fail(w, r, err)
			return
		}
		for _, b := range bins {
			out = append(out, GenomicDataBin{HugoGeneSymbol: g.HugoGeneSymbol, ProfileType: g.ProfileType,
				SpecialValue: b.SpecialValue, Start: b.Start, End: b.End, Count: b.Count})
		}
	}
	core.WriteJSON(w, out)
}

type GenericAssayDataBin struct {
	SpecialValue *string          `json:"specialValue,omitempty"`
	Start        *databin.Decimal `json:"start,omitempty"`
	End          *databin.Decimal `json:"end,omitempty"`
	Count        int              `json:"count"`
	StableID     string           `json:"stableId"`
	ProfileType  string           `json:"profileType"`
}

func (s Server) genericAssayDataBinCountsFetch(w http.ResponseWriter, r *http.Request) {
	var f struct {
		GenericAssayDataBinFilters []struct {
			StableID    string `json:"stableId"`
			ProfileType string `json:"profileType"`
			binFilterOpts
		} `json:"genericAssayDataBinFilters"`
		StudyViewFilter studyViewFilter `json:"studyViewFilter"`
	}
	methods := rawBinMethods(decodeBinRequest(r, &f, "genericAssayDataBinFilters"))
	svf := f.StudyViewFilter
	if len(f.GenericAssayDataBinFilters) == 1 {
		svf = svf.withoutGenericAssay(f.GenericAssayDataBinFilters[0].StableID)
	}
	keys := make([][2]string, len(f.GenericAssayDataBinFilters))
	for i, g := range f.GenericAssayDataBinFilters {
		keys[i] = [2]string{g.StableID, g.ProfileType}
	}
	unit := "sample_unique_id"
	if len(f.GenericAssayDataBinFilters) > 0 {
		var err error
		if unit, err = s.GACountUnit(f.GenericAssayDataBinFilters[0].ProfileType); err != nil {
			core.Fail(w, r, err)
			return
		}
	}
	unfiltered, filtered, err := s.scopedValueCounts(core.TGenericAssayDataDerived, "entity_stable_id", "value",
		isNASQL("value"), unit, keys, svf.partial(), svf)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	method := r.URL.Query().Get("dataBinMethod")
	out := []GenericAssayDataBin{}
	for i, g := range f.GenericAssayDataBinFilters {
		bins, err := databin.Calculate(g.StableID+g.ProfileType, unfiltered[keys[i]], filtered[keys[i]],
			g.binFilterOpts.options(method, true, methods[i]))
		if err != nil {
			core.Fail(w, r, err)
			return
		}
		for _, b := range bins {
			out = append(out, GenericAssayDataBin{StableID: g.StableID, ProfileType: g.ProfileType,
				SpecialValue: b.SpecialValue, Start: b.Start, End: b.End, Count: b.Count})
		}
	}
	core.WriteJSON(w, out)
}

// anyCustomSession reports whether one of the attributes is a saved custom chart.
func (s Server) anyCustomSession(f binRequest) bool {
	for _, a := range f.Attributes {
		if _, ok := s.SessionData("custom_data", a.AttributeID); ok {
			return true
		}
	}
	return false
}

// customDataBinCountsFetch bins numeric custom-chart data (custom_data
// sessions) over the filtered samples.
func (s Server) customDataBinCountsFetch(w http.ResponseWriter, r *http.Request) {
	var f binRequest
	rawFilters := decodeBinRequest(r, &f, "attributes")
	// Java's not-ready-yet endpoint bins ids that are not custom charts as
	// clinical attributes.
	if core.IsNotReadyYetAlias(r) && !s.anyCustomSession(f) {
		s.clinicalBins(w, r, f, rawFilters)
		return
	}
	methods := rawBinMethods(rawFilters)
	svf := f.StudyViewFilter
	if len(f.Attributes) == 1 {
		svf = svf.withoutCustom(f.Attributes[0].AttributeID)
	}
	type sample struct {
		StudyID  string `json:"studyId"`
		SampleID string `json:"sampleId"`
	}
	inScope := func(scope studyViewFilter) (map[string]bool, error) {
		args := core.NewArgs()
		rows, err := core.QueryA[sample](s.CH,
			"SELECT cancer_study_identifier AS studyId, sample_stable_id AS sampleId FROM "+s.filterFrom(args, scope), args)
		if err != nil {
			return nil, err
		}
		m := map[string]bool{}
		for _, r := range rows {
			m[core.CaseKey(r.StudyID, r.SampleID)] = true
		}
		return m, nil
	}
	unfilteredSamples, err := inScope(svf.partial())
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	filteredSamples, err := inScope(svf)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	method := r.URL.Query().Get("dataBinMethod")
	out := []databin.Bin{}
	for i, a := range f.Attributes {
		raw, ok := s.SessionData("custom_data", a.AttributeID)
		if !ok {
			continue
		}
		var sess struct {
			Data []customDataSample `json:"data"`
		}
		if json.Unmarshal(raw, &sess) != nil {
			continue
		}
		values := func(samples map[string]bool) []databin.Value {
			var out []databin.Value
			// Every row is binned, as in Java, but NA counts the samples
			// without any row, so a sample listed twice is not taken off twice.
			withValue := map[string]bool{}
			for _, d := range sess.Data {
				k := core.CaseKey(d.StudyID, d.SampleID)
				if samples[k] {
					out = append(out, databin.Value{Value: d.Value, Count: 1})
					withValue[k] = true
				}
			}
			if len(samples) > len(withValue) {
				out = append(out, databin.Value{Value: "NA", Count: len(samples) - len(withValue)})
			}
			return out
		}
		bins, err := databin.Calculate(a.AttributeID, values(unfilteredSamples), values(filteredSamples),
			a.binFilterOpts.options(method, false, methods[i]))
		if err != nil {
			core.Fail(w, r, err)
			return
		}
		out = append(out, bins...)
	}
	core.WriteJSON(w, out)
}
