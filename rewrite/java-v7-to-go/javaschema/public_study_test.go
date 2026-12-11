package javaschema

import "testing"

func TestPublicStudySQL(t *testing.T) {
	if got, want := publicStudySQL([]string{"study_id", "study_access"}), "toUInt8(trimBoth(r.study_access) != 'private')"; got != want {
		t.Errorf("with study_access: %s, want %s", got, want)
	}
	if got := publicStudySQL([]string{"study_id", "groups"}); got != "1" {
		t.Errorf("without study_access: %s, want 1", got)
	}
	if got := publicStudySQL(nil); got != "1" {
		t.Errorf("without a raw table: %s, want 1", got)
	}
}
