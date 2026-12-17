package databin

import (
	"errors"
	"fmt"
	"testing"
)

func countedValues(vals ...string) []Value {
	out := make([]Value, len(vals))
	for i, v := range vals {
		out[i] = Value{Value: v, Count: 1}
	}
	return out
}

func numberedValues(n int) []Value {
	out := make([]Value, n)
	for i := range out {
		out[i] = Value{Value: fmt.Sprint(i), Count: 1}
	}
	return out
}

func TestParseDecimalRejectsHugeScale(t *testing.T) {
	for _, s := range []string{"1e999999999", "1e-999999999", "1e10001", "1e-10001"} {
		if _, err := ParseDecimal(s); err == nil {
			t.Errorf("ParseDecimal(%q) accepted", s)
		}
	}
	for _, s := range []string{"1e10000", "1e-10000", "1e-400", "123.456"} {
		if _, err := ParseDecimal(s); err != nil {
			t.Errorf("ParseDecimal(%q): %v", s, err)
		}
	}
}

func TestCmpDecidesByMagnitudeWithoutAlignment(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1e9000", "2e-9000", 1},
		{"2e-9000", "1e9000", -1},
		{"-1e9000", "2e-9000", -1},
		{"-2e-9000", "-1e9000", 1},
		{"-1e9000", "-1e-9000", -1},
		{"1e9000", "1e9000", 0},
		{"1.5e9000", "1.4e9000", 1},
		{"1e100", "1e-100", 1},
	} {
		if got := MustParseDecimal(c.a).Cmp(MustParseDecimal(c.b)); got != c.want {
			t.Errorf("Cmp(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
	a, b := MustParseDecimal("1e9000"), MustParseDecimal("2e-9000")
	if n := testing.AllocsPerRun(20, func() { a.Cmp(b) }); n > 20 {
		t.Errorf("Cmp allocated %v times", n)
	}
}

func TestBinCountLimit(t *testing.T) {
	wide := make([]Value, 30)
	for i := range wide {
		wide[i] = Value{Value: fmt.Sprintf("%d0000000000", i), Count: 1}
	}
	for name, c := range map[string]struct {
		values []Value
		opts   Options
	}{
		"generate tiny binSize": {
			numberedValues(30),
			Options{BinMethod: BinMethodGenerate, BinsGeneratorConfig: &BinsGeneratorConfig{BinSize: MustDecPtr("1e-9"), AnchorValue: MustDecPtr("0")}},
		},
		"linear wide range": {wide, Options{DisableLogScale: true}},
	} {
		bins, err := Calculate("X", c.values, c.values, c.opts)
		var limit BinLimitError
		if !errors.As(err, &limit) {
			t.Errorf("%s: got %d bins, err %v; want a BinLimitError", name, len(bins), err)
		}
	}
}

func TestScientificBinsTerminateOnUnderflow(t *testing.T) {
	vals := []string{}
	for i := 0; i < 12; i++ {
		vals = append(vals, fmt.Sprintf("1.%de-%d", i, 400+i))
	}
	vals = append(vals, "5e-330", "7e-340")
	v := countedValues(vals...)
	for _, o := range []Options{{}, {DisableLogScale: true}, {Method: "DYNAMIC"}} {
		bins, err := Calculate("X", v, v, o)
		if err == nil && len(bins) > MaxBins {
			t.Errorf("%d bins", len(bins))
		}
	}
}

// MustDecPtr parses s into a pointer for option fields.
func MustDecPtr(s string) *Decimal {
	d := MustParseDecimal(s)
	return &d
}
