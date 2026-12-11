package javaschema

import (
	"reflect"
	"testing"
)

func TestColumnHeaders(t *testing.T) {
	cols := []string{"center", "neoantigen_hla_allele", "neoantigen_peptide", "ascn_method", "neoantigen_"}
	got := columnHeaders([]string{"Neoantigen", " ASCN"}, cols)
	want := []string{"Neoantigen.hla_allele", "Neoantigen.peptide", "ASCN.method"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("columnHeaders = %v, want %v", got, want)
	}
}

// A file with no recorded header gets the layout of the same keys as one
// whose header was recorded.
func TestNamespaceLayoutFromColumns(t *testing.T) {
	recorded := namespaceLayout([]string{"Neoantigen"}, []string{"Hugo_Symbol", "Neoantigen.peptide", "Neoantigen.hla_allele"})
	staged := namespaceLayout([]string{"Neoantigen"}, columnHeaders([]string{"Neoantigen"},
		[]string{"hla_allele", "hugo_symbol", "neoantigen_hla_allele", "neoantigen_peptide"}))
	if len(staged) != 1 || staged[0].name != "Neoantigen" || !reflect.DeepEqual(staged[0].keys, recorded[0].keys) {
		t.Fatalf("staged layout %v, recorded %v", staged, recorded)
	}
}
