package javaschema

import (
	"strings"
	"testing"
)

func TestOptionalText(t *testing.T) {
	got := optionalText("s.metadata")
	for _, want := range []string{"trimBoth(s.metadata) = ''", "'NOT_AVAILABLE'", "'NA'", "CAST(NULL AS Nullable(String))"} {
		if !strings.Contains(got, want) {
			t.Errorf("optionalText = %s, want it to contain %s", got, want)
		}
	}
}
