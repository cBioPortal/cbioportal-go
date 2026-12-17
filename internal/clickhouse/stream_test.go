package clickhouse

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// failingReader yields data, then fails with err.
type failingReader struct {
	data []byte
	err  error
}

func (f *failingReader) Read(p []byte) (int, error) {
	if len(f.data) == 0 {
		return 0, f.err
	}
	n := copy(p, f.data)
	f.data = f.data[n:]
	return n, nil
}

// A stream that fails at a row boundary is not a clean end: More stops, and
// Err says why.
func TestRowBinaryReaderErrAtRowBoundary(t *testing.T) {
	boom := errors.New("connection reset")
	rb := NewRowBinaryReader(&failingReader{data: []byte{1, 'a'}, err: boom})
	if !rb.More() {
		t.Fatal("More = false with a row available")
	}
	if s, err := rb.String(nil); err != nil || string(s) != "a" {
		t.Fatalf("String = %q, %v", s, err)
	}
	if rb.More() {
		t.Fatal("More = true after the stream failed")
	}
	if !errors.Is(rb.Err(), boom) {
		t.Errorf("Err = %v, want the read error", rb.Err())
	}

	clean := NewRowBinaryReader(bytes.NewReader(nil))
	if clean.More() || clean.Err() != nil {
		t.Errorf("clean end: Err = %v", clean.Err())
	}
}

func TestRowBinaryReaderStringCap(t *testing.T) {
	// A length of 1<<25 as a uvarint.
	rb := NewRowBinaryReader(bytes.NewReader([]byte{0x80, 0x80, 0x80, 0x10}))
	if _, err := rb.String(nil); err == nil || !strings.Contains(err.Error(), "string length") {
		t.Errorf("oversized string: %v", err)
	}
}

// A 2xx response whose body breaks off is a transport error, which
// Overloaded retries, not an empty success.
func TestPostReportsBodyReadError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("short"))
	}))
	defer srv.Close()
	_, err := New(srv.URL, "db").Execute("SELECT 1")
	if err == nil || !strings.Contains(err.Error(), "clickhouse transport:") || !Overloaded(err) {
		t.Errorf("Execute with a truncated body: %v", err)
	}
}

func TestDriverSettingsIncludeProcessSettings(t *testing.T) {
	old := processSettings
	processSettings = map[string]string{"select_sequential_consistency": "1", "alter_sync": "2"}
	defer func() { processSettings = old }()
	c := New("http://localhost:1", "db").WithSettings(map[string]string{"alter_sync": "1"})
	got := c.driverSettings(map[string]any{"max_block_size": 8192})
	if got["select_sequential_consistency"] != "1" || got["alter_sync"] != "1" || got["max_block_size"] != 8192 {
		t.Errorf("driverSettings = %v", got)
	}
}

func TestDerivedClientsHaveOwnDriverPool(t *testing.T) {
	c := New("http://localhost:1", "db")
	if c.WithDatabase("other").drv == c.drv {
		t.Error("WithDatabase shares the driver pool")
	}
	if c.WithContext(t.Context()).drv != c.drv {
		t.Error("WithContext should keep the driver pool")
	}
}
