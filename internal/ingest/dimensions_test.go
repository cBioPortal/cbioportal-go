package ingest

import "testing"

func TestJavaGroups(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "",
		"COMPONC;SOLITD;PUBLIC": "SOLITD;COMPONC;PUBLIC",
		"public;gdac;su2c-pi3k": "SU2C-PI3K;PUBLIC;GDAC",
		"PUBLIC;PUBLIC":         "PUBLIC",
		"PUBLIC":                "PUBLIC",
	} {
		if got := javaGroups(in); got != want {
			t.Errorf("javaGroups(%q) = %q, want %q", in, got, want)
		}
	}
}
