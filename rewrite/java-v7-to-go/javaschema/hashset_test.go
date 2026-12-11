package javaschema

import (
	"fmt"
	"reflect"
	"testing"
)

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

func TestColumnCounts(t *testing.T) {
	got, err := columnCounts("[2,3,3,5]")
	if err != nil || fmt.Sprint(got) != "[0 1 2 0 1]" {
		t.Fatalf("columnCounts = %v, %v", got, err)
	}
	if _, err := columnCounts("[3,2]"); err == nil {
		t.Fatal("columnCounts accepted a list out of order")
	}
}
