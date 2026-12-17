package ingest

import (
	"slices"
	"strings"
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/parser"
)

func TestRawFieldRemovesTabsAndLineEnds(t *testing.T) {
	got := rawField.Replace("a\tb\nc\rd")
	if strings.ContainsAny(got, "\t\n\r") || got != "a b c d" {
		t.Errorf("got %q", got)
	}
}

func TestReservedColumnsCoverProvenance(t *testing.T) {
	for _, col := range append(provColumns[:], fileNumColumn, rowNumColumn) {
		if !slices.Contains(parser.ReservedColumns, col) {
			t.Errorf("%s is added to every staged row but data columns may take its name", col)
		}
	}
}
