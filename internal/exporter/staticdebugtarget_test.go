package exporter

import (
	"fmt"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// The debug scrape of a static target, /static-targets?debug=<name>, finds
// the target by going through the file's targets by index and its
// collector where the configuration followed keeps its place
// (staticDebugTarget), where it went through the targets by value, copying
// each on the heap, and then through the collectors. The tests here hold
// that it finds what it found, and that the finding costs nothing that grows
// with the file.

// Finding the target and the collector of a debug scrape allocates nothing,
// with the target last of 2,000 and of 10,000 (1,000 and 2,000 under the
// race detector, where nothing is measured) of a configuration followed. It
// allocated once for every target before the one found, a copy of 416 bytes
// of each.
func TestFindingTheTargetOfADebugScrapeAllocatesNothingThatGrowsWithTheFile(t *testing.T) {
	cfg := &model.Config{Collectors: []model.Collector{testutil.Collector("a", "text"), testutil.Collector("b", "text")}}
	for _, count := range []int{alloctest.UnlessRaced(2000, 1000), alloctest.UnlessRaced(10000, 2000)} {
		file := &model.StaticTargetFile{}
		for i := range count {
			file.Targets = append(file.Targets, model.StaticTarget{Name: fmt.Sprintf("t%d", i), Collector: cfg.Collectors[i%2].Name, Target: "http://127.0.0.1:9/"})
		}
		followed := planFollowing(nil, cfg, file, &fingerprintMemo{}).next
		last := file.Targets[count-1].Name
		find := func() {
			if target, c := staticDebugTarget(followed, last); target == nil || c == nil {
				t.Fatalf("the last of %d targets or its collector is not found", count)
			}
		}
		find()
		if alloctest.RaceDetector {
			// The race detector changes what is allocated.
			continue
		}
		if allocs := alloctest.AllocsAtMost(10, 0, find); allocs > 0 {
			t.Errorf("finding the last of %d static targets for a debug scrape makes %v allocations, want none", count, allocs)
		}
	}
}
