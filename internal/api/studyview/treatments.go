package studyview

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// routeTreatments registers the study-view treatment and clinical-event-type
// charts, all computed from clinical_event_data_derived over the filtered
// samples/patients.
func (s Server) routeTreatments(mux router) {
	core.Handle(mux, "POST /api/treatments/patient-counts/fetch", s, Server.patientTreatmentCountsFetch)
	core.Handle(mux, "POST /api/treatments/sample-counts/fetch", s, Server.sampleTreatmentCountsFetch)
	core.Handle(mux, "POST /api/treatments/patient", s, Server.treatmentsPatient)
	core.Handle(mux, "POST /api/treatments/sample", s, Server.treatmentsSample)
	core.Handle(mux, "POST /api/clinical-event-type-counts/fetch", s, Server.clinicalEventTypeCountsFetch)
	core.Handle(mux, "POST /api/treatments/display-patient", s, Server.treatmentsDisplayPatient)
	core.Handle(mux, "POST /api/treatments/display-sample", s, Server.treatmentsDisplaySample)
}

// treatmentTierKey maps the tier query param (ClinicalEventKeyCode) to the
// clinical event key it reads; Agent is the default.
func treatmentTierKey(r *http.Request) string {
	switch r.URL.Query().Get("tier") {
	case "AgentClass":
		return "AGENT_CLASS"
	case "AgentTarget":
		return "AGENT_TARGET"
	}
	return "AGENT"
}

// studiesWithTreatments returns the studies (of studyIDs) having treatment
// events with the given key.
func (s Server) studiesWithTreatments(studyIDs []string, key string) ([]string, error) {
	type row struct {
		Study string `json:"study"`
	}
	p := ch.Params{"key": key}
	rows, err := ch.QueryP[row](s.CH,
		"SELECT DISTINCT cancer_study_identifier AS study FROM "+core.ByStudies(studyIDs).From(core.ParamsBinder(p), core.TClinicalEventDataDerived)+
			" AND lower(event_type) = 'treatment' AND lower(key) = lower({key:String})", p)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Study
	}
	return out, nil
}

// treatmentsDisplayPatient serves POST /api/treatments/display-patient (body:
// study ids): whether any of the studies has treatment data for the tier.
func (s Server) treatmentsDisplayPatient(w http.ResponseWriter, r *http.Request) {
	var studyIDs []string
	core.ReadBody(r, &studyIDs)
	treated, err := s.studiesWithTreatments(studyIDs, treatmentTierKey(r))
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	core.WriteJSON(w, len(treated) > 0)
}

// treatmentsDisplaySample serves POST /api/treatments/display-sample (body:
// study ids): whether the studies with treatment data also have sample
// acquisition timeline events.
func (s Server) treatmentsDisplaySample(w http.ResponseWriter, r *http.Request) {
	var studyIDs []string
	core.ReadBody(r, &studyIDs)
	treated, err := s.studiesWithTreatments(studyIDs, treatmentTierKey(r))
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	if len(treated) == 0 {
		core.WriteJSON(w, false)
		return
	}
	p := ch.Params{}
	ok, err := s.ExistsIn(
		"SELECT count() AS n FROM "+core.ByStudies(treated).From(core.ParamsBinder(p), core.TClinicalEventDataDerived)+
			" AND lower(key) = 'sample_id' AND (event_type ILIKE 'Sample Acquisition' OR event_type ILIKE 'SPECIMEN')", p)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	core.WriteJSON(w, ok)
}

type PatientTreatment struct {
	Treatment string `json:"treatment"`
	Count     int    `json:"count"`
}

type PatientTreatmentReport struct {
	TotalPatients     int                `json:"totalPatients"`
	TotalSamples      int                `json:"totalSamples"`
	PatientTreatments []PatientTreatment `json:"patientTreatments"`
}

type ClinicalEventSample struct {
	PatientID string `json:"patientId"`
	SampleID  string `json:"sampleId"`
	StudyID   string `json:"studyId"`
	TimeTaken *int   `json:"timeTaken,omitempty"`
}

type SampleTreatmentRow struct {
	Time      string                `json:"time"`
	Treatment string                `json:"treatment"`
	Count     int                   `json:"count"`
	Samples   []ClinicalEventSample `json:"samples"`
}

type SampleTreatmentReport struct {
	TotalSamples int                  `json:"totalSamples"`
	Treatments   []SampleTreatmentRow `json:"treatments"`
}

// treatmentEvents selects the AGENT treatment events of the filtered patients.
func (s Server) treatmentEvents(a *core.SQLArgs, f studyViewFilter) string {
	return s.treatmentEventsByTier(a, f, treatmentTiers["Agent"])
}

// treatmentTier is a ClinicalEventKeyCode: the event key a treatment tier
// reads, and the pattern its values are split on (AgentTarget lists several
// targets per event).
type treatmentTier struct{ key, split string }

var treatmentTiers = map[string]treatmentTier{
	"Agent":       {key: "AGENT"},
	"AgentClass":  {key: "AGENT_CLASS"},
	"AgentTarget": {key: "AGENT_TARGET", split: ", *"},
}

// tierParam reads the `tier` request parameter (default Agent); an unknown
// tier is Spring's 400 type mismatch.
func tierParam(w http.ResponseWriter, r *http.Request) (treatmentTier, bool) {
	name := r.URL.Query().Get("tier")
	if name == "" {
		name = "Agent"
	}
	t, ok := treatmentTiers[name]
	if !ok {
		core.ReadBody(r, nil)
		core.WriteError(w, http.StatusBadRequest, core.MsgEnumMismatch("org.cbioportal.legacy.model.ClinicalEventKeyCode", name))
	}
	return t, ok
}

// treatmentEventsByTier selects the treatment events of the filtered
// patients for one tier, one row per (split) treatment value.
func (s Server) treatmentEventsByTier(a *core.SQLArgs, f studyViewFilter, tier treatmentTier) string {
	value := "value"
	if tier.split != "" {
		value = fmt.Sprintf("arrayJoin(splitByRegexp(%s, value))", a.Str(tier.split))
	}
	return fmt.Sprintf(
		"SELECT patient_unique_id, %s AS value, start_date FROM %s "+
			"AND lower(event_type) = 'treatment' AND key = %s "+
			"AND patient_unique_id IN (SELECT patient_unique_id FROM %s)",
		value, core.ByStudies(f.studyIDs()).From(a, core.TClinicalEventDataDerived), a.Str(tier.key), s.filterFrom(a, f))
}

func (s Server) patientTreatments(f studyViewFilter) ([]PatientTreatment, int, error) {
	type row struct {
		Treatment string `json:"treatment"`
		Count     int    `json:"count"`
	}
	args := core.NewArgs()
	rows, err := core.QueryA[row](s.CH, fmt.Sprintf(
		"SELECT value AS treatment, toInt64(uniqExact(patient_unique_id)) AS count FROM (%s) GROUP BY value ORDER BY value",
		s.treatmentEvents(args, f)), args)
	if err != nil {
		return nil, 0, err
	}
	out := make([]PatientTreatment, len(rows))
	for i, r := range rows {
		out[i] = PatientTreatment{Treatment: r.Treatment, Count: r.Count}
	}
	type total struct {
		N int `json:"n"`
	}
	t, err := core.QueryA[total](s.CH, fmt.Sprintf(
		"SELECT toInt64(uniqExact(patient_unique_id)) AS n FROM (%s)", s.treatmentEvents(args, f)), args)
	if err != nil {
		return nil, 0, err
	}
	n := 0
	if len(t) > 0 {
		n = t[0].N
	}
	return out, n, nil
}

func (s Server) patientTreatmentCountsFetch(w http.ResponseWriter, r *http.Request) {
	var f studyViewFilter
	core.ReadBody(r, &f)
	treatments, total, err := s.patientTreatments(f)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	core.WriteJSON(w, PatientTreatmentReport{TotalPatients: total, PatientTreatments: treatments})
}

// sampleTreatmentRows pairs every filtered sample's acquisition time with the
// first dose of each treatment its patient received: Pre when the sample was
// taken on or before that dose, Post otherwise.
func (s Server) sampleTreatmentRows(f studyViewFilter, detailed bool, tier treatmentTier) ([]SampleTreatmentRow, error) {
	args := core.NewArgs()
	events := core.ByStudies(f.studyIDs()).From(args, core.TClinicalEventDataDerived)
	value := "value"
	if tier.split != "" {
		value = fmt.Sprintf("arrayJoin(splitByRegexp(%s, value))", args.Str(tier.split))
	}
	type row struct {
		Treatment string `json:"treatment"`
		SampleID  string `json:"sampleId"`
		Patient   string `json:"patient"`
		Study     string `json:"study"`
		Time      int    `json:"time"`
		Pre       uint8  `json:"pre"`
	}
	rows, err := core.QueryA[row](s.CH, fmt.Sprintf(
		"SELECT t.treatment AS treatment, ced.sample_id AS sampleId, ced.patient_unique_id AS patient, "+
			"ced.cancer_study_identifier AS study, toInt64(ced.time_taken) AS time, toUInt8(ced.time_taken <= t.treatment_time_taken) AS pre "+
			"FROM (SELECT value AS sample_id, patient_unique_id, min(start_date) AS time_taken, cancer_study_identifier "+
			"FROM %[1]s "+
			"AND (event_type ILIKE 'Sample Acquisition' OR event_type ILIKE 'SPECIMEN') AND key = 'SAMPLE_ID' "+
			"GROUP BY patient_unique_id, value, cancer_study_identifier) ced "+
			"INNER JOIN (SELECT patient_unique_id, treatment, min(start_date) AS treatment_time_taken "+
			"FROM (SELECT patient_unique_id, %[3]s AS treatment, start_date FROM %[1]s "+
			"AND lower(event_type) = 'treatment' AND key = %[4]s) "+
			"GROUP BY patient_unique_id, treatment) t "+
			"ON t.patient_unique_id = ced.patient_unique_id "+
			"WHERE concat(ced.cancer_study_identifier, '_', ced.sample_id) IN (%[2]s)",
		events, s.filterSQL(args, f), value, args.Str(tier.key)), args)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*SampleTreatmentRow{}
	for _, r := range rows {
		time := "Post"
		if r.Pre == 1 {
			time = "Pre"
		}
		k := r.Treatment + time
		row, ok := byKey[k]
		if !ok {
			row = &SampleTreatmentRow{Time: time, Treatment: r.Treatment, Samples: []ClinicalEventSample{}}
			byKey[k] = row
		}
		row.Count++
		if detailed {
			t := r.Time
			row.Samples = append(row.Samples, ClinicalEventSample{
				PatientID: strings.TrimPrefix(r.Patient, r.Study+"_"), SampleID: r.SampleID, StudyID: r.Study, TimeTaken: &t,
			})
		}
	}
	out := make([]SampleTreatmentRow, 0, len(byKey))
	for _, k := range core.SortedKeys(byKey) {
		out = append(out, *byKey[k])
	}
	// Per treatment, the Pre row before the Post row.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Treatment != out[j].Treatment {
			return out[i].Treatment < out[j].Treatment
		}
		return out[i].Time == "Pre" && out[j].Time == "Post"
	})
	return out, nil
}

func (s Server) sampleTreatmentCountsFetch(w http.ResponseWriter, r *http.Request) {
	var f studyViewFilter
	core.ReadBody(r, &f)
	detailed := strings.EqualFold(r.URL.Query().Get("projection"), "DETAILED")
	rows, err := s.sampleTreatmentRows(f, detailed, treatmentTiers["Agent"])
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	type total struct {
		N int `json:"n"`
	}
	args := core.NewArgs()
	t, err := core.QueryA[total](s.CH, fmt.Sprintf(
		"SELECT toInt64(uniqExact(value)) AS n FROM %s "+
			"AND (event_type ILIKE 'Sample Acquisition' OR event_type ILIKE 'SPECIMEN') AND key = 'SAMPLE_ID' "+
			"AND concat(cancer_study_identifier, '_', value) IN (%s) "+
			"AND patient_unique_id IN (SELECT patient_unique_id FROM (%s))",
		core.ByStudies(f.studyIDs()).From(args, core.TClinicalEventDataDerived), s.filterSQL(args, f), s.treatmentEvents(args, f)), args)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	n := 0
	if len(t) > 0 {
		n = t[0].N
	}
	core.WriteJSON(w, SampleTreatmentReport{TotalSamples: n, Treatments: rows})
}

// treatmentsPatient serves the per-treatment patient rows (with the treated
// patients' filtered samples, without acquisition times) for POST
// /api/treatments/patient, in the order of TreatmentServiceImpl's HashMap
// keyed by treatment.
func (s Server) treatmentsPatient(w http.ResponseWriter, r *http.Request) {
	tier, ok := tierParam(w, r)
	if !ok {
		return
	}
	var f studyViewFilter
	core.ReadBody(r, &f)
	type row struct {
		Treatment string `json:"treatment"`
		Patient   string `json:"patient"`
		Study     string `json:"study"`
		SampleID  string `json:"sampleId"`
	}
	args := core.NewArgs()
	rows, err := core.QueryA[row](s.CH, fmt.Sprintf(
		"SELECT DISTINCT t.value AS treatment, sd.patient_stable_id AS patient, sd.cancer_study_identifier AS study, "+
			"sd.sample_stable_id AS sampleId FROM (%s) t JOIN (SELECT * FROM %s) sd ON sd.patient_unique_id = t.patient_unique_id "+
			"ORDER BY treatment, study, patient, sampleId",
		s.treatmentEventsByTier(args, f, tier), s.filterFrom(args, f)), args)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	type patientRow struct {
		Treatment string                `json:"treatment"`
		Count     int                   `json:"count"`
		Samples   []ClinicalEventSample `json:"samples"`
	}
	byTreatment := map[string]*patientRow{}
	patients := map[string]map[string]bool{}
	for _, r := range rows {
		pr, ok := byTreatment[r.Treatment]
		if !ok {
			pr = &patientRow{Treatment: r.Treatment, Samples: []ClinicalEventSample{}}
			byTreatment[r.Treatment] = pr
			patients[r.Treatment] = map[string]bool{}
		}
		if !patients[r.Treatment][core.CaseKey(r.Study, r.Patient)] {
			patients[r.Treatment][core.CaseKey(r.Study, r.Patient)] = true
			pr.Count++
		}
		pr.Samples = append(pr.Samples, ClinicalEventSample{PatientID: r.Patient, SampleID: r.SampleID, StudyID: r.Study})
	}
	out := make([]patientRow, 0, len(byTreatment))
	for _, k := range core.JavaHashMapOrder(core.SortedKeys(byTreatment)) {
		out = append(out, *byTreatment[k])
	}
	core.WriteJSON(w, out)
}

// treatmentsSample serves the Pre/Post sample rows for POST
// /api/treatments/sample, in the order of TreatmentServiceImpl's HashMap
// keyed by treatment + Pre/Post.
func (s Server) treatmentsSample(w http.ResponseWriter, r *http.Request) {
	tier, ok := tierParam(w, r)
	if !ok {
		return
	}
	var f studyViewFilter
	core.ReadBody(r, &f)
	rows, err := s.sampleTreatmentRows(f, true, tier)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	byKey := map[string]SampleTreatmentRow{}
	keys := make([]string, len(rows))
	for i, row := range rows {
		keys[i] = row.Treatment + row.Time
		byKey[keys[i]] = row
	}
	out := make([]SampleTreatmentRow, 0, len(rows))
	for _, k := range core.JavaHashMapOrder(keys) {
		out = append(out, byKey[k])
	}
	core.WriteJSON(w, out)
}

type ClinicalEventTypeCount struct {
	EventType string `json:"eventType"`
	Count     int    `json:"count"`
}

func (s Server) clinicalEventTypeCountsFetch(w http.ResponseWriter, r *http.Request) {
	var f studyViewFilter
	core.ReadBody(r, &f)
	type row struct {
		EventType string `json:"eventType"`
		Count     int    `json:"count"`
	}
	args := core.NewArgs()
	rows, err := core.QueryA[row](s.CH, fmt.Sprintf(
		"SELECT event_type AS eventType, toInt64(uniqExact(patient_unique_id)) AS count FROM %s "+
			"AND patient_unique_id IN (SELECT patient_unique_id FROM %s) GROUP BY event_type ORDER BY event_type",
		f.scope().From(args, core.TClinicalEventDataDerived), s.filterFrom(args, f)), args)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	out := make([]ClinicalEventTypeCount, len(rows))
	for i, r := range rows {
		out[i] = ClinicalEventTypeCount{EventType: r.EventType, Count: r.Count}
	}
	core.WriteJSON(w, out)
}
