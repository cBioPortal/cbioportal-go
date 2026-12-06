package core

import (
	"slices"
	"testing"
)

func TestDistinct(t *testing.T) {
	if got := Distinct([]string{"b", "a", "b", "c", "a"}); !slices.Equal(got, []string{"b", "a", "c"}) {
		t.Errorf("got %v", got)
	}
	if got := Distinct(nil); got == nil || len(got) != 0 {
		t.Errorf("nil input: got %#v, want an empty non-nil slice", got)
	}
}
