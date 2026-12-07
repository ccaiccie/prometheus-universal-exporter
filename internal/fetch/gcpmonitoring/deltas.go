package gcpmonitoring

import (
	"slices"
	"strconv"
	"sync"
	"time"
)

// A DELTA type's point is the change over its interval, which Prometheus
// has no type for. With deltas counter, a scrape adds each point it has
// not added before, by its end time, to a counter kept by collector,
// target and series. So the counter grows by what was measured, whatever
// the window holds. A counter unseen for delta_ttl is dropped, and starts
// again from its next point, which Prometheus's rate() takes as a reset; so
// does one whose target moves to another instance.

// deltaPoint is one point of a DELTA series.
type deltaPoint struct {
	end   time.Time
	value float64
	hist  *histogram
}

// deltaPoints are a series' points, oldest first; the API gives them
// newest first.
func deltaPoints(points []point) []deltaPoint {
	out := make([]deltaPoint, 0, len(points))
	for _, p := range slices.Backward(points) {
		end, err := time.Parse(time.RFC3339Nano, p.Interval.EndTime)
		if err != nil {
			continue
		}
		dp := deltaPoint{end: end}
		v := p.Value
		switch {
		case v.DoubleValue != nil:
			dp.value = *v.DoubleValue
		case v.Int64Value != nil:
			n, err := strconv.ParseInt(*v.Int64Value, 10, 64)
			if err != nil {
				continue
			}
			dp.value = float64(n)
		case v.DistributionValue != nil:
			h, ok := histogramOf(v.DistributionValue)
			if !ok {
				continue
			}
			dp.hist, dp.value = h, h.Count
		default:
			continue
		}
		out = append(out, dp)
	}
	return out
}

// deltaState is a DELTA series' counter.
type deltaState struct {
	value float64
	hist  *histogram
	last  time.Time
	seen  time.Time
}

// deltaStore is the counters of one collector's target.
type deltaStore struct {
	mu     sync.Mutex
	ttl    time.Duration
	states map[string]*deltaState
	// used is when a scrape of the target last took the store, under
	// deltaStores.mu.
	used time.Time
}

// deltaStores are the stores by collector and target.
var deltaStores = struct {
	mu     sync.Mutex
	stores map[[2]string]*deltaStore
}{stores: map[[2]string]*deltaStore{}}

// deltaStoreOf is the store of a collector's target. The stores of the
// targets no scrape has taken for their delta_ttl go, as their counters
// would: a target that discovery no longer finds keeps none.
func deltaStoreOf(collector, target string, ttl time.Duration) *deltaStore {
	deltaStores.mu.Lock()
	defer deltaStores.mu.Unlock()
	now := scrapeNow()
	for key, store := range deltaStores.stores {
		if store.used.Before(now.Add(-store.ttl)) {
			delete(deltaStores.stores, key)
		}
	}
	key := [2]string{collector, target}
	store := deltaStores.stores[key]
	if store == nil {
		store = &deltaStore{states: map[string]*deltaState{}}
		deltaStores.stores[key] = store
	}
	store.ttl, store.used = ttl, now
	return store
}

// keepDeltas drops the stores of the collectors keep does not keep.
func keepDeltas(keep func(collector string) bool) {
	deltaStores.mu.Lock()
	defer deltaStores.mu.Unlock()
	for key := range deltaStores.stores {
		if !keep(key[0]) {
			delete(deltaStores.stores, key)
		}
	}
}

// add adds the series' points not added before to its counter, and gives
// the series the counter's value.
func (d *deltaStore) add(s *series) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := d.states[s.key]
	if st == nil {
		st = &deltaState{}
		d.states[s.key] = st
	}
	for _, p := range s.deltas {
		if !p.end.After(st.last) {
			continue
		}
		st.value += p.value
		st.hist = addHistogram(st.hist, p.hist)
		st.last = p.end
	}
	st.seen = scrapeNow()
	s.Value, s.EndTime = st.value, st.last
	if s.Distribution != nil && st.hist != nil {
		h := *st.hist
		h.Buckets = slices.Clone(st.hist.Buckets)
		s.Distribution = &h
	}
}

// prune drops the counters unseen for the store's ttl.
func (d *deltaStore) prune() {
	d.mu.Lock()
	defer d.mu.Unlock()
	cutoff := scrapeNow().Add(-d.ttl)
	for key, st := range d.states {
		if st.seen.Before(cutoff) {
			delete(d.states, key)
		}
	}
}

// addHistogram is sum plus h, bucket by bucket. A histogram whose buckets
// changed starts again from h.
func addHistogram(sum, h *histogram) *histogram {
	if h == nil {
		return sum
	}
	if sum == nil || len(sum.Buckets) != len(h.Buckets) {
		out := *h
		out.Buckets = slices.Clone(h.Buckets)
		return &out
	}
	for i := range sum.Buckets {
		if sum.Buckets[i].LE != h.Buckets[i].LE {
			out := *h
			out.Buckets = slices.Clone(h.Buckets)
			return &out
		}
	}
	out := &histogram{Count: sum.Count + h.Count, Sum: sum.Sum + h.Sum, Buckets: slices.Clone(sum.Buckets)}
	for i := range out.Buckets {
		out.Buckets[i].Count += h.Buckets[i].Count
	}
	return out
}
