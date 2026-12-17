package molecular

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// segmentRow is one RowBinary segment row: study, sample, patient and
// chromosome strings, then start, end, probes and the mean.
func segmentRow() []byte {
	var b bytes.Buffer
	for _, s := range []string{"st", "s1", "p1", "1"} {
		b.WriteByte(byte(len(s)))
		b.WriteString(s)
	}
	b.Write(make([]byte, 8*4))
	return b.Bytes()
}

type brokenAfter struct {
	data []byte
	err  error
}

func (r *brokenAfter) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

// A stream that breaks after a whole row is an error, not a shorter list.
func TestWriteSegmentsFailsOnStreamErrorAtRowBoundary(t *testing.T) {
	boom := errors.New("connection reset")
	var out strings.Builder
	err := writeSegments(&out, ch.NewRowBinaryReader(&brokenAfter{data: segmentRow(), err: boom}))
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the stream error", err)
	}
	if strings.HasSuffix(out.String(), "]\n") {
		t.Errorf("the array was closed: %q", out.String())
	}

	out.Reset()
	if err := writeSegments(&out, ch.NewRowBinaryReader(io.MultiReader(bytes.NewReader(segmentRow())))); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "[{") || !strings.HasSuffix(out.String(), "}]\n") {
		t.Errorf("clean end: %q", out.String())
	}
}
