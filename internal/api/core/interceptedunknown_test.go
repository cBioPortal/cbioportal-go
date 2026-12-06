package core

import "testing"

func TestInterceptedUnknownProperty(t *testing.T) {
	for _, c := range []struct {
		path, body   string
		found, known bool
	}{
		{"/api/mutations/fetch", `{"molecularProfileIds":["p"],"sampleListId":"l"}`, true, true},
		{"/api/legacy/mutations/fetch", `{"molecularProfileIds":["p"],"projection":"DETAILED"}`, true, true},
		{"/api/mutations/fetch", `{"molecularProfileIds":["p"]}`, false, true},
		{"/api/mutations/fetch", `{"molecularProfileIds":"p"}`, false, true},
		{"/api/mutations/fetch", `not json`, false, true},
		{"/api/mutations/fetch", `{"sampleMolecularIdentifiers":[{"sampleId":"s","bogus":1}]}`, true, true},
		{"/api/studies/fetch", `["s"]`, false, false},
	} {
		found, known := InterceptedUnknownProperty(c.path, []byte(c.body))
		if found != c.found || known != c.known {
			t.Errorf("%s %s: found %v known %v, want %v %v", c.path, c.body, found, known, c.found, c.known)
		}
	}
}
