//go:build !select_request_types || request_type_http

package exporter

import (
	"fmt"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// newTwin is a server whose configuration in force is cfg.
func newTwin(t *testing.T, cfg *model.Config) *Server {
	t.Helper()
	server := verboseServer(t, false, testutil.Collector("first", "text"))
	server.logger = testutil.QuietLogger(t)
	installConfig(server, cfg)
	return server
}

// One read of the statistics of 500 collectors, each of which has its own,
// makes what it returns and no more: at most 515 allocations and 242,000
// bytes, where it makes 510 of 226,992 - the copy of each collector's
// counters, the two maps and the slices at their size, and the sort - and
// where it made 531 of 260,560 while the map of the statistics and the slice
// of the names grew as they were filled, with the statistics lock held. The
// read as it was is measured beside it, and is past both bounds.
func TestReadingTheStatisticsAllocatesNothingThatGrows(t *testing.T) {
	if alloctest.RaceDetector {
		// The race detector changes what is allocated.
		return
	}
	const collectors, mostAllocs, mostBytes = 500, 515, 242_000
	cfg := &model.Config{}
	for i := range collectors {
		cfg.Collectors = append(cfg.Collectors, testutil.Collector(fmt.Sprintf("c%d", i), "text"))
	}
	server := newTwin(t, cfg)
	if names, _, _ := server.collectorStats(); len(names) != collectors {
		t.Fatalf("%d collectors were read, want %d", len(names), collectors)
	}
	if allocs := alloctest.AllocsAtMost(10, mostAllocs, func() { server.collectorStats() }); allocs > mostAllocs {
		t.Errorf("a read of the statistics of %d collectors makes %v allocations, want at most %d", collectors, allocs, mostAllocs)
	}
	if bytes := alloctest.BytesAtMost(10, mostBytes, func() { server.collectorStats() }); bytes > mostBytes {
		t.Errorf("a read of the statistics of %d collectors allocates %d bytes, want at most %d", collectors, bytes, mostBytes)
	}
}
