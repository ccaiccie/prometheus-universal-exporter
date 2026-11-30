//go:build !select_request_types || request_type_http

package config

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// The check of a static target file against a configuration goes through
// the configuration's collectors once, to note where each is by its name
// (collectorsByName), whatever the targets are: for one target and for 400,
// each of its own collector or all of the last one, and for a file it
// refuses at its last target as for one it accepts. It went through them
// four times for every target.
func TestTheCheckOfATargetFileGoesThroughTheCollectorsOnce(t *testing.T) {
	for _, tc := range []struct {
		what                string
		collectors, targets int
		last                bool
		edit                func(f *model.StaticTargetFile)
		refused             string
	}{
		{what: "one target of one collector", collectors: 1, targets: 1},
		{what: "one target of 400 collectors", collectors: 400, targets: 1, last: true},
		{what: "400 targets, each of its own collector", collectors: 400, targets: 400},
		{what: "400 targets of the last collector", collectors: 400, targets: 400, last: true},
		{what: "400 targets, the last of no collector", collectors: 400, targets: 400, edit: func(f *model.StaticTargetFile) { f.Targets[399].Collector = "missing" }, refused: `target "target_00399" references unknown collector "missing"`},
		{what: "400 targets, the last without the param its collector needs", collectors: 400, targets: 400, edit: func(f *model.StaticTargetFile) { f.Targets[399].Params = map[string]string{"param_other": "x"} }, refused: `target "target_00399" uses collector "collector_00399", whose request.path needs param_tenant, a parameter without a default; a static target has no probe to supply it, so set it under the target's params, give the placeholder a default, or set request.path on the target`},
	} {
		file, cfg := targetCheckPair(t, tc.collectors, tc.targets, tc.last)
		if tc.edit != nil {
			tc.edit(file)
		}
		indexed := countCollectorIndexes(t)
		err := ValidateStaticTargetsAgainst(file, cfg)
		if got := indexed.Load(); got != 1 {
			t.Errorf("%s: the collectors were gone through %d times, want once", tc.what, got)
		}
		if tc.refused == "" && err != nil || tc.refused != "" && (err == nil || err.Error() != tc.refused) {
			t.Errorf("%s: the check says %v, want %q", tc.what, err, tc.refused)
		}
	}
}

// Checking the targets of one collector costs a few allocations for each
// target, and what the collector's placeholders cost once for the check:
// the targets of the last of three collectors, whose path has a placeholder
// that each target's params fill, allocate no more than five times for each
// target past a hundred. While the collector's placeholders were found
// anew for each target they allocated nine times. The race detector changes
// what is allocated, so under it the test does not count.
func TestCheckingTheTargetsOfACollectorAllocatesAFewTimesForEachTarget(t *testing.T) {
	if alloctest.RaceDetector {
		t.Skip("the race detector changes what is allocated")
	}
	const few, many, each = 100, 1100, 5
	check := func(targets int) func() {
		file, cfg := targetCheckPair(t, 3, targets, true)
		return func() {
			if err := ValidateStaticTargetsAgainst(file, cfg); err != nil {
				t.Fatal(err)
			}
		}
	}
	base, _ := alloctest.Allocations(5, check(few))
	most := base + each*(many-few)
	if got := alloctest.AllocsAtMost(5, most, check(many)); got > most {
		t.Errorf("checking %d targets of a collector allocates %.0f times and %d of them %.0f times: %.1f for each target past %d, want %d at most", many, got, few, base, (got-base)/(many-few), few, each)
	}
}
