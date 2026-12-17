package mirror

import (
	"context"
	"strings"
	"testing"
)

// liveExec answers a run's statements about production's status, the live
// color's tables and the snapshot the served copy was built from.
type liveExec struct {
	built     string // the live color's last table change
	builtFrom string // the served copy's recorded snapshot
}

func (e liveExec) ExecuteServerwide(sql string) (string, error) {
	switch {
	case strings.Contains(sql, "update_status"):
		return "green\tcomplete\t2026-11-24 08:32:30\n", nil
	case strings.Contains(sql, "max(metadata_modification_time)"):
		return e.built + "\n", nil
	case strings.Contains(sql, "name = '_go_mirror_source'"):
		return "1\n", nil
	case strings.Contains(sql, "argMax(snapshot, built_at)"):
		return e.builtFrom + "\n", nil
	}
	return "", nil
}

func liveRunner(t *testing.T, e liveExec) *Runner {
	return &Runner{
		Cfg:  Config{Prefix: "go", ActiveDB: "go_green", Workdir: t.TempDir(), MgmtDB: "m", SrcPrefix: "p_", PortalDatabase: "public", LiveColor: "blue"},
		C:    e,
		Logf: func(string, ...any) {},
	}
}

// A copy built from an earlier build of the live color is rebuilt, even
// while production imports into the other color.
func TestRunFollowsLiveColorBuild(t *testing.T) {
	for _, tc := range []struct {
		name, builtFrom string
		rebuild         bool
	}{
		{"the live build", "blue 2026-11-20 10:00:00 (live)", false},
		{"an earlier build of the same color", "blue 2026-10-01 09:00:00", true},
		{"an earlier build, also of the live color", "blue 2026-10-01 09:00:00 (live)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := liveRunner(t, liveExec{built: "2026-11-20 10:00:00", builtFrom: tc.builtFrom})
			plan, err := r.Run(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			// A rebuild is planned and then stops at the lock, which the
			// fake never grants.
			if got := !strings.HasPrefix(plan.Reason, "already built"); got != tc.rebuild {
				t.Errorf("planned a rebuild = %v, want %v (%s)", got, tc.rebuild, plan.Reason)
			}
		})
	}
}

func TestRunNeedsLiveColorBuildTime(t *testing.T) {
	r := liveRunner(t, liveExec{})
	if _, err := r.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "cannot tell when the live color") {
		t.Errorf("live build time unknown: %v", err)
	}
}
