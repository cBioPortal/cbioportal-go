package core

import "testing"

func TestAnyUndecodableKey(t *testing.T) {
	for _, c := range []struct {
		keys []string
		want bool
	}{
		{nil, false},
		{[]string{""}, false},
		{[]string{"VENHQS1PUi1BNUox"}, false},
		{[]string{"VENHQS1PUi1BNUox=="}, false},
		{[]string{"Ym9ndXM"}, false},
		{[]string{"bogus"}, true},
		{[]string{"!!!!"}, true},
		{[]string{"VENHQS1PUi1BNUox", "bogus"}, true},
		{[]string{"ab-_"}, true},
	} {
		if got := AnyUndecodableKey(c.keys); got != c.want {
			t.Errorf("AnyUndecodableKey(%q) = %v, want %v", c.keys, got, c.want)
		}
	}
}
