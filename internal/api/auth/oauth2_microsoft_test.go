package auth

import (
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/config"
)

func TestCheckMicrosoftIdentity(t *testing.T) {
	const personal = "9188040d-6c67-4c5b-b112-36a304b66dad"
	const work = "11111111-2222-3333-4444-555555555555"
	iss := func(tid string) string { return "https://login.microsoftonline.com/" + tid + "/v2.0" }
	cases := []struct {
		name   string
		claims map[string]any
		ok     bool
	}{
		{"personal tenant", map[string]any{"tid": personal, "iss": iss(personal)}, true},
		{"work tenant, xms_edov true", map[string]any{"tid": work, "iss": iss(work), "xms_edov": true}, true},
		{"work tenant, xms_edov 1", map[string]any{"tid": work, "iss": iss(work), "xms_edov": "1"}, true},
		{"work tenant, no xms_edov", map[string]any{"tid": work, "iss": iss(work)}, false},
		{"work tenant, xms_edov false", map[string]any{"tid": work, "iss": iss(work), "xms_edov": false}, false},
		{"work tenant, xms_edov 0", map[string]any{"tid": work, "iss": iss(work), "xms_edov": "0"}, false},
		{"issuer of another tenant", map[string]any{"tid": personal, "iss": iss(work)}, false},
		{"common issuer", map[string]any{"tid": work, "iss": "https://login.microsoftonline.com/common/v2.0", "xms_edov": true}, false},
		{"no tid", map[string]any{"iss": iss(personal)}, false},
	}
	for _, c := range cases {
		reg := &oauth2Registration{ID: config.MicrosoftRegistration}
		if err := checkRegistrationIdentity(reg, c.claims); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

// Only the Microsoft registration is vetted: another provider's token with
// no tenant claims signs in.
func TestMicrosoftIdentityCheckOnlyForMicrosoft(t *testing.T) {
	claims := map[string]any{"iss": "https://idp.example.org", "email": "a@example.org"}
	for _, id := range []string{"keycloak", "google"} {
		if err := checkRegistrationIdentity(&oauth2Registration{ID: id}, claims); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
}
