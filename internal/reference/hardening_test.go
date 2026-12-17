package reference

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type failingReader struct {
	data string
	err  error
	done bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, r.err
	}
	r.done = true
	return copy(p, r.data), nil
}

func TestReadLinesReturnsReadError(t *testing.T) {
	boom := errors.New("unexpected EOF")
	r := bufio.NewReader(&failingReader{data: "one\ntwo\npart", err: boom})
	var seen []string
	err := readLines(r, func(l string) error { seen = append(seen, l); return nil })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the read error", err)
	}
	if strings.Join(seen, ",") != "one,two" {
		t.Errorf("visited %q, want only the complete lines", seen)
	}
}

func TestReadLinesKeepsLastLineWithoutNewline(t *testing.T) {
	var seen []string
	err := readLines(bufio.NewReader(strings.NewReader("a\r\nb")), func(l string) error { seen = append(seen, l); return nil })
	if err != nil || strings.Join(seen, ",") != "a,b" {
		t.Errorf("got %q, %v", seen, err)
	}
}

func TestLoadReferenceChecksSeedBeforeTruncating(t *testing.T) {
	var raw bytes.Buffer
	zw := gzip.NewWriter(&raw)
	if _, err := io.WriteString(zw, strings.Repeat("INSERT INTO `gene` VALUES (1,'A',1,'gene');\n", 5000)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "seed.sql.gz")
	if err := os.WriteFile(path, raw.Bytes()[:raw.Len()/2], 0o644); err != nil {
		t.Fatal(err)
	}
	// A nil client panics on first use: the damaged seed must be refused first.
	if _, _, err := LoadReference(nil, path); err == nil {
		t.Fatal("LoadReference accepted a truncated seed")
	}
}

func TestHierarchyTuplesNeedsLoadedGenesets(t *testing.T) {
	tree, err := parseGenesetTree("Top:\n  Sub:\n    Gene sets:\n      - GS1\n")
	if err != nil {
		t.Fatal(err)
	}
	var st GenesetStats
	if _, _, err := hierarchyTuples(tree, map[string]int{"OTHER": 0}, &st); err == nil {
		t.Fatal("a hierarchy naming an unknown gene set was accepted")
	}
	st = GenesetStats{}
	nodes, leaves, err := hierarchyTuples(tree, map[string]int{"GS1": 0}, &st)
	if err != nil {
		t.Fatal(err)
	}
	if nodes != "(1,'Top',0)(2,'Sub',1)" || leaves != "(2,1)" || st.Nodes != 2 || st.Leaves != 1 {
		t.Errorf("nodes %q, leaves %q, stats %+v", nodes, leaves, st)
	}
}
