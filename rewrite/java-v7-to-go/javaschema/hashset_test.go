package javaschema

import (
	"fmt"
	"reflect"
	"testing"
)

func TestJavaStringHash(t *testing.T) {
	// Values from Java's "…".hashCode().
	for s, want := range map[string]int32{"": 0, "a": 97, "PUBLIC": -1924094359, "hello world": 1794106052} {
		if got := javaStringHash(s); got != want {
			t.Errorf("javaStringHash(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestJavaHashSetOrder(t *testing.T) {
	// cbioportal-core stored study_es_0's "PUBLIC;GDAC;SU2C-PI3K" so.
	got := javaHashSetOrder([]string{"PUBLIC", "GDAC", "SU2C-PI3K"})
	if want := []string{"SU2C-PI3K", "PUBLIC", "GDAC"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := javaHashSetOrder([]string{"A", "A"}); !reflect.DeepEqual(got, []string{"A"}) {
		t.Errorf("duplicates: got %v", got)
	}
}

func TestNamespaceLayout(t *testing.T) {
	// study_es_0's long copy-number file, as cbioportal-core stored it:
	// {"MyNamespace2":{"blarp":…},"MyNamespace":{"column1":…,"column2":…}}.
	got := namespaceLayout([]string{"MyNamespace", " MyNamespace2", "ASCN"},
		[]string{"Hugo_Symbol", "MyNamespace.column1", "MyNamespace.column2", "MyNamespace2.blarp", "ASCN.clonal"})
	want := []namespaceKeys{{"MyNamespace2", []string{"blarp"}}, {"MyNamespace", []string{"column1", "column2"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := namespaceLayout([]string{"Other"}, []string{"MyNamespace.column1"}); len(got) != 0 {
		t.Errorf("no matching columns: got %v", got)
	}
}

func TestJavaHashSetIteration(t *testing.T) {
	// Items in one bucket keep their insertion order; 13 items need 32
	// buckets.
	items := []int32{16, 0, 32, 1}
	got := javaHashSetIteration(items, func(h int32) int32 { return h })
	if want := []int32{16, 0, 32, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("16 buckets: got %v, want %v", got, want)
	}
	many := []int32{17, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	got = javaHashSetIteration(many, func(h int32) int32 { return h })
	if got[0] != 1 || got[len(got)-1] != 17 {
		t.Errorf("32 buckets: got %v", got)
	}
}

func TestColumnCounts(t *testing.T) {
	got, err := columnCounts("[2,3,3,5]")
	if err != nil || fmt.Sprint(got) != "[0 1 2 0 1]" {
		t.Fatalf("columnCounts = %v, %v", got, err)
	}
	if _, err := columnCounts("[3,2]"); err == nil {
		t.Fatal("columnCounts accepted a list out of order")
	}
}
