package javaorder

import (
	"reflect"
	"testing"
)

func TestJavaStringHash(t *testing.T) {
	// Values from Java's "…".hashCode().
	for s, want := range map[string]int32{"": 0, "a": 97, "PUBLIC": -1924094359, "hello world": 1794106052} {
		if got := StringHash(s); got != want {
			t.Errorf("StringHash(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestJavaHashSetOrder(t *testing.T) {
	// cbioportal-core stored study_es_0's "PUBLIC;GDAC;SU2C-PI3K" so.
	got := HashSetOrder([]string{"PUBLIC", "GDAC", "SU2C-PI3K"})
	if want := []string{"SU2C-PI3K", "PUBLIC", "GDAC"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := HashSetOrder([]string{"A", "A"}); !reflect.DeepEqual(got, []string{"A"}) {
		t.Errorf("duplicates: got %v", got)
	}
}

func TestJavaHashSetIteration(t *testing.T) {
	// Items in one bucket keep their insertion order; 13 items need 32
	// buckets.
	items := []int32{16, 0, 32, 1}
	got := HashSetIteration(items, func(h int32) int32 { return h })
	if want := []int32{16, 0, 32, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("16 buckets: got %v, want %v", got, want)
	}
	many := []int32{17, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	got = HashSetIteration(many, func(h int32) int32 { return h })
	if got[0] != 1 || got[len(got)-1] != 17 {
		t.Errorf("32 buckets: got %v", got)
	}
}

func TestStudyGroups(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "",
		"COMPONC;SOLITD;PUBLIC": "SOLITD;COMPONC;PUBLIC",
		"PUBLIC;GDAC;SU2C-PI3K": "SU2C-PI3K;PUBLIC;GDAC",
		"public":                "PUBLIC",
		"a;A;b":                 "A;B",
		"PUBLIC;PUBLIC;":        "PUBLIC",
	} {
		if got := StudyGroups(in); got != want {
			t.Errorf("StudyGroups(%q) = %q, want %q", in, got, want)
		}
	}
}
