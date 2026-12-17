package molecular

import (
	"strings"
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
)

// A structural variant request is held to the requested profiles by their
// stable id, whatever the profile is called, and unknown profiles select
// nothing.
func TestSVProfileScope(t *testing.T) {
	meta := func(id string) (core.ProfileMeta, bool) {
		if id == "study1_fusions" {
			return core.ProfileMeta{StudyID: "study1", StableID: "fusions"}, true
		}
		return core.ProfileMeta{}, false
	}
	list := func(core.Binder) string { return "(LIST)" }

	where, studies := svProfileScope(core.NewArgs(), svFilter{MolecularProfileIDs: []string{"study1_fusions", "nope"}}, meta, list)
	if !strings.Contains(where, "sv.profile_stable_id") || len(studies) != 1 || studies[0] != "study1" {
		t.Fatalf("where %q, studies %v", where, studies)
	}
	where, _ = svProfileScope(core.NewArgs(), svFilter{MolecularProfileIDs: []string{"study1_fusions"}, SampleListID: "l"}, meta, list)
	if !strings.HasSuffix(where, "sv.sample_id IN (LIST)") {
		t.Fatalf("sample list not applied: %q", where)
	}
	if _, studies = svProfileScope(core.NewArgs(), svFilter{MolecularProfileIDs: []string{"study1_structural_variants"}}, meta, list); len(studies) != 0 {
		t.Fatalf("unknown profile matched: %v", studies)
	}
}
