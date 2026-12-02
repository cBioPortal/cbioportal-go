package validate

import (
	"math"
	"testing"
)

// The expected strings are what Python 3 prints for str(float) and repr().
func TestPyFloatStr(t *testing.T) {
	for _, tt := range []struct {
		f    float64
		want string
	}{
		{123, "123.0"},
		{-5, "-5.0"},
		{0.5, "0.5"},
		{1e16, "1e+16"},
		{1234567890123456, "1234567890123456.0"},
		{0.0001, "0.0001"},
		{0.00001, "1e-05"},
		{1.5e-7, "1.5e-07"},
		{2.5e20, "2.5e+20"},
		{math.Inf(1), "inf"},
		{math.NaN(), "nan"},
	} {
		if got := pyFloatStr(tt.f); got != tt.want {
			t.Errorf("pyFloatStr(%v) = %q, want %q", tt.f, got, tt.want)
		}
	}
}

func TestPyRepr(t *testing.T) {
	for _, tt := range []struct{ s, want string }{
		{"abc", `'abc'`},
		{"it's", `"it's"`},
		{`say "x" it's`, `'say "x" it\'s'`},
		{`a\b`, `'a\\b'`},
		{"\x01é", `'\x01é'`},
		{" ", `'\xa0'`},
		{"", `''`},
	} {
		if got := pyRepr(tt.s); got != tt.want {
			t.Errorf("pyRepr(%q) = %s, want %s", tt.s, got, tt.want)
		}
	}
	if got := pyTuple([]string{"1", "TP53"}); got != `('1', 'TP53')` {
		t.Errorf("pyTuple: %s", got)
	}
}
