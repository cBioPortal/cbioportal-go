package main

import (
	"fmt"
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
