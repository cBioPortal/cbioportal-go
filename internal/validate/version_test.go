package validate

import (
	"os"
	"regexp"
	"testing"
)

// The Go validator matches the validateData.py the image ships: raising
// one without the other fails here.
func TestCoreRefMatchesDockerfile(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^ARG CBIOPORTAL_CORE_REF=(\S+)$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no CBIOPORTAL_CORE_REF in the Dockerfile")
	}
	if string(m[1]) != CoreRef {
		t.Errorf("the Dockerfile's CBIOPORTAL_CORE_REF is %s, validate.CoreRef is %s; raise both together (docs/validator.md)", m[1], CoreRef)
	}
}
