package core

import "testing"

// SurvivalRequest and ClinicalEventAttributeRequest: a patient list that is
// present holds at least one identifier, and a survival request names an
// attributeIdPrefix.
func TestReadSurvivalRequests(t *testing.T) {
	const size = "size must be between 1 and 10000000"
	patient := `[{"studyId":"s","patientId":"p"}]`
	for _, c := range []struct {
		name string
		fs   *filterSchema
		body string
		prop string
		viol string
	}{
		{"survival", survivalRequestSchema, `{"attributeIdPrefix":"OS","patientIdentifiers":` + patient + `}`, "", ""},
		{"survival empty prefix", survivalRequestSchema, `{"attributeIdPrefix":"","patientIdentifiers":` + patient + `}`, "", ""},
		{"survival empty list", survivalRequestSchema, `{"attributeIdPrefix":"OS","patientIdentifiers":[]}`, "patientIdentifiers", size},
		{"survival no prefix", survivalRequestSchema, `{"patientIdentifiers":` + patient + `}`, "attributeIdPrefix", "must not be null"},
		{"survival null prefix", survivalRequestSchema, `{"attributeIdPrefix":null,"patientIdentifiers":` + patient + `}`, "attributeIdPrefix", "must not be null"},
		{"survival nothing", survivalRequestSchema, `{}`, "attributeIdPrefix", "must not be null"},
		{"survival no list", survivalRequestSchema, `{"attributeIdPrefix":"OS"}`, "", ""},
		{"events", clinicalEventAttributeRequestSchema, `{"patientIdentifiers":` + patient + `}`, "", ""},
		{"events empty list", clinicalEventAttributeRequestSchema, `{"patientIdentifiers":[]}`, "patientIdentifiers", size},
		{"events no list", clinicalEventAttributeRequestSchema, `{}`, "", ""},
	} {
		ok, prop, viol := c.fs.readFilter([]byte(c.body), false)
		if !ok || prop != c.prop || viol != c.viol {
			t.Errorf("%s: ok=%v %q %q, want %q %q", c.name, ok, prop, viol, c.prop, c.viol)
		}
	}
}
