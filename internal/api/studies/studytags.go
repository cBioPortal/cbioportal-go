package studies

import (
	"encoding/json"
	"net/http"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// routeStudyTags registers the study-tags endpoints (StudyController), served
// from the cancer_study_tags view (the study's tags_file YAML stored as JSON).
func (s Server) routeStudyTags(mux *http.ServeMux) {
	core.Handle(mux, "GET /api/studies/{studyId}/tags", s, Server.studyTagsGet)
	core.Handle(mux, "POST /api/studies/tags/fetch", s, Server.studyTagsFetch)
}

// CancerStudyTags is the CancerStudyTags model: tags is the JSON document as a
// string. cancerStudyId is the study's internal id, absent where the database
// carries none.
type CancerStudyTags struct {
	CancerStudyID *uint64 `json:"cancerStudyId,omitempty"`
	StudyID       string  `json:"studyId"`
	Tags          string  `json:"tags"`
}

type studyTagsRow struct {
	StudyID string `json:"studyId"`
	Tags    string `json:"tags"`
}

// studyTagsGet — GET /api/studies/{studyId}/tags: the tags as a JSON object,
// or {} when the study has none.
func (s Server) studyTagsGet(w http.ResponseWriter, r *http.Request) {
	rows, err := QueryView[studyTagsRow](s.CH,
		"SELECT study_id AS studyId, tags FROM cancer_study_tags WHERE study_id = {study:String} LIMIT 1",
		ch.Params{"study": r.PathValue("studyId")})
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	if len(rows) == 0 || !json.Valid([]byte(rows[0].Tags)) {
		core.WriteJSON(w, map[string]any{})
		return
	}
	core.WriteJSON(w, json.RawMessage(rows[0].Tags))
}

// studyTagsFetch — POST /api/studies/tags/fetch (body: study ids). Studies
// without tags are absent. A body that is missing or null is Java's
// malformed-payload 400 (the list is a required @RequestBody), and an empty
// list answers an empty list: StudyMyBatisRepository returns before it
// queries.
func (s Server) studyTagsFetch(w http.ResponseWriter, r *http.Request) {
	var ids []string
	core.ReadBody(r, &ids)
	if ids == nil {
		core.WriteError(w, http.StatusBadRequest, core.MsgBadJSON)
		return
	}
	if len(ids) == 0 {
		core.WriteJSON(w, []CancerStudyTags{})
		return
	}
	rows, err := QueryView[studyTagsRow](s.CH,
		"SELECT study_id AS studyId, tags FROM cancer_study_tags WHERE study_id IN {ids:Array(String)} ORDER BY study_id",
		ch.Params{"ids": ids})
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	ranks := s.StudyRanks()
	out := make([]CancerStudyTags, len(rows))
	for i, row := range rows {
		out[i] = CancerStudyTags{StudyID: row.StudyID, Tags: row.Tags}
		if id, ok := ranks[row.StudyID]; ok {
			out[i].CancerStudyID = &id
		}
	}
	core.WriteJSON(w, out)
}
