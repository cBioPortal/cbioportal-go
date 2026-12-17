package parser

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// A discrete copy-number partial deletion (-1.5) is stored as a deep
// deletion (-2), as ImportTabDelimData and CnaUtil store it.
func TestMatrixUnpivotStoresPartialDeletionAsDeep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data_cna.txt")
	os.WriteFile(path, []byte("Hugo_Symbol\tS1\tS2\tS3\nTP53\t-1.5\t -1.5 \t-1\nEGFR\t1.5\t-1.55\t2\n"), 0o644)
	read := func(discrete bool) []string {
		h, _ := ReadHeader(path)
		r, err := OpenMatrix(path, Shape(h.Columns), nil)
		if err != nil {
			t.Fatal(err)
		}
		r.DiscreteCNA = discrete
		out, _ := io.ReadAll(r)
		return splitLines(string(out))
	}
	want := []string{"1\tTP53\tS1\t-2", "2\tTP53\tS2\t-2", "3\tTP53\tS3\t-1",
		"4\tEGFR\tS1\t1.5", "5\tEGFR\tS2\t-1.55", "6\tEGFR\tS3\t2"}
	if got := read(true); !reflect.DeepEqual(got, want) {
		t.Errorf("discrete: got %q want %q", got, want)
	}
	// Other matrices (log2 copy number, expression) keep their values.
	want[0], want[1] = "1\tTP53\tS1\t-1.5", "2\tTP53\tS2\t -1.5 "
	if got := read(false); !reflect.DeepEqual(got, want) {
		t.Errorf("continuous: got %q want %q", got, want)
	}
}

func TestBodyReaderStoresLongPartialDeletionAsDeep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data_cna_long.txt")
	os.WriteFile(path, []byte("Hugo_Symbol\tSample_Id\tValue\tAnnotation\n"+
		"TP53\tS1\t-1.5\tnote -1.5\nTP53\tS2\t-2\t-1.5\nEGFR\tS1\t-1.5\nEGFR\tS2"), 0o644)
	r, err := OpenBody(path, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Edit = DiscreteCNAColumn(2)
	out, _ := io.ReadAll(r)
	want := []string{"1\tTP53\tS1\t-2\tnote -1.5", "2\tTP53\tS2\t-2\t-1.5", "3\tEGFR\tS1\t-2", "4\tEGFR\tS2"}
	if got := splitLines(string(out)); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestIsDiscreteCNAMatrix(t *testing.T) {
	for _, c := range []struct {
		slug, datatype string
		want           bool
	}{
		{"cna_matrix", "DISCRETE", true},
		{"cna_matrix", "LOG2-VALUE", false},
		{"cna_matrix", "CONTINUOUS", false},
		{"mrna_expression_matrix", "DISCRETE", false},
	} {
		f := &DataFile{StageSlug: c.slug, Datatype: c.datatype}
		if got := f.IsDiscreteCNAMatrix(); got != c.want {
			t.Errorf("%s %s: got %v want %v", c.slug, c.datatype, got, c.want)
		}
	}
}
