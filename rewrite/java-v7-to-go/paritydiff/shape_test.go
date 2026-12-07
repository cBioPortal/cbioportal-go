package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestKnownIfSameShapeAboveDecodeLimit forces every body over the decode and
// stream limits, so the shape is read token by token.
func TestKnownIfSameShapeAboveDecodeLimit(t *testing.T) {
	prevDecode, prevStream := decodeAbove, streamAbove
	defer func() { decodeAbove, streamAbove = prevDecode, prevStream }()
	decodeAbove, streamAbove = 1, 1
	rows := func(n int, prefix string) string {
		var sb strings.Builder
		sb.WriteString(`{"totalItems":3,"byUniqueSampleKey":{`)
		for i := range n {
			if i > 0 {
				sb.WriteString(",")
			}
			fmt.Fprintf(&sb, `"%s%d":[{"sampleId":"s%d","clinicalAttributeId":"AGE","value":"1"}]`, prefix, i, i)
		}
		sb.WriteString(`}}`)
		return sb.String()
	}
	for _, c := range []struct {
		name, a, b, want string
	}{
		{"other samples, same number", rows(50, "a"), rows(50, "b"), known},
		{"fewer samples", rows(50, "a"), rows(49, "a"), differs},
		{"another total", rows(5, "a"), strings.Replace(rows(5, "b"), `"totalItems":3`, `"totalItems":4`, 1), differs},
		{"list of other items", `[{"id":"a"},{"id":"b"}]`, `[{"id":"c"},{"id":"d"}]`, known},
		{"list of another length", `[{"id":"a"},{"id":"b"}]`, `[{"id":"c"}]`, differs},
		{"list with another field set", `[{"id":"a"}]`, `[{"name":"a"}]`, differs},
		{"not JSON", `{"a":`, `{"a":1`, differs},
	} {
		rq := request{Name: c.name, Opts: requestOptions{KnownIfSameShape: "x"}}
		ra, rb := response{Status: 200, Body: []byte(c.a)}, response{Status: 200, Body: []byte(c.b)}
		if r := compareResponses(rq, ra, rb, defaultOptions()); r.Outcome != c.want {
			t.Errorf("%s: %s %q, want %s", c.name, r.Outcome, r.Diffs, c.want)
		}
	}
}

func TestKnownIfSameShapeSparseFields(t *testing.T) {
	for _, c := range []struct {
		name, a, b, want string
	}{
		{"fields left out of some items", `[{"id":1,"keyword":"x"},{"id":2}]`, `[{"id":3},{"id":4,"keyword":"y"}]`, known},
		{"a field no item has", `[{"id":1,"keyword":"x"},{"id":2}]`, `[{"id":3},{"id":4}]`, differs},
		{"table values with sparse fields",
			`{"t":{"k1":[{"a":1,"b":2}],"k2":[{"a":1}]}}`, `{"t":{"k3":[{"a":1}],"k4":[{"a":1,"b":2}]}}`, known},
	} {
		rq := request{Name: c.name, Opts: requestOptions{KnownIfSameShape: "x"}}
		ra, rb := response{Status: 200, Body: []byte(c.a)}, response{Status: 200, Body: []byte(c.b)}
		if r := compareResponses(rq, ra, rb, defaultOptions()); r.Outcome != c.want {
			t.Errorf("%s: %s %q, want %s", c.name, r.Outcome, r.Diffs, c.want)
		}
	}
}

// TestSameShapeDumps checks a pair of dumped bodies named by SHAPE_DUMPS
// (the paths of the A and the B file, comma-separated). It is skipped when
// the variable is unset.
func TestSameShapeDumps(t *testing.T) {
	paths := os.Getenv("SHAPE_DUMPS")
	if paths == "" {
		t.Skip("SHAPE_DUMPS is not set")
	}
	a, b, _ := strings.Cut(paths, ",")
	fa, err := os.Open(a)
	if err != nil {
		t.Fatal(err)
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	if !sameShape(fa, fb) {
		t.Errorf("%s and %s do not have the same shape", a, b)
	}
}
