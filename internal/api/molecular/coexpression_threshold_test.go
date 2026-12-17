package molecular

import (
	"math"
	"strings"
	"testing"
)

func TestThresholdPass(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{
		{0.3, "abs(sc) >= 0.3"},
		{math.NaN(), "0"},
		{math.Inf(1), "0"},
		{math.Inf(-1), "1"},
		{1e300, "abs(sc) >= 1e+300"},
	} {
		if got := thresholdPass("sc", c.in); got != c.want {
			t.Errorf("thresholdPass(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSpearmanSQLNeverWritesNaNOrInf(t *testing.T) {
	for _, th := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		q := spearmanSQL("SELECT 1", "1", th)
		for _, bad := range []string{"NaN", "Inf", "inf", "nan"} {
			if strings.Contains(q, bad) {
				t.Errorf("threshold %v: query contains %q: %s", th, bad, q)
			}
		}
	}
}
