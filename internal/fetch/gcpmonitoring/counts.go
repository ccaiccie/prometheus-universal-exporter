package gcpmonitoring

import (
	"sync"
	"sync/atomic"
)

// collectorCounts are a collector's counts, for its self-metrics.
type collectorCounts struct {
	calls, refused, series, duplicates, dropped atomic.Int64
}

var counts = struct {
	mu   sync.Mutex
	byOf map[string]*collectorCounts
}{byOf: map[string]*collectorCounts{}}

// countsOf is a collector's counts.
func countsOf(collector string) *collectorCounts {
	counts.mu.Lock()
	defer counts.mu.Unlock()
	c := counts.byOf[collector]
	if c == nil {
		c = &collectorCounts{}
		counts.byOf[collector] = c
	}
	return c
}

// keepCounts drops the counts of the collectors keep does not keep.
func keepCounts(keep func(collector string) bool) {
	counts.mu.Lock()
	defer counts.mu.Unlock()
	for name := range counts.byOf {
		if !keep(name) {
			delete(counts.byOf, name)
		}
	}
}

// collectorCount is the count of a family of a collector
// (fetch.RequestType.Counts).
func collectorCount(collector, family string) float64 {
	counts.mu.Lock()
	c := counts.byOf[collector]
	counts.mu.Unlock()
	if c == nil {
		return 0
	}
	switch family {
	case "http_exporter_gcpmonitoring_calls_total":
		return float64(c.calls.Load())
	case "http_exporter_gcpmonitoring_refused_calls_total":
		return float64(c.refused.Load())
	case "http_exporter_gcpmonitoring_series_returned_total":
		return float64(c.series.Load())
	case "http_exporter_gcpmonitoring_duplicate_series_total":
		return float64(c.duplicates.Load())
	case "http_exporter_gcpmonitoring_dropped_series_total":
		return float64(c.dropped.Load())
	}
	return 0
}
