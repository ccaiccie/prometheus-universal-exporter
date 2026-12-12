package fetch

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"sync"
)

// A request type counts what its requests did in self-metric families of its
// own, http_exporter_<type>_<suffix>, which it declares in its registration
// (RequestType.Counters): a trip counts in the context's TypeCounts with
// CountType, and the exporter adds them to the collector's statistics once
// the trip ends, as it adds the retries (RetryCounts). A trip with no
// TypeCounts, as a debug run's, counts nothing.

// TypeCounter is a counter family of a request type's own: the suffix of
// its name after http_exporter_<type>_, its help, and the label its series
// are told apart by with the values it takes, a series of each from zero;
// no label for one series.
type TypeCounter struct {
	Suffix string
	Help   string
	Label  string
	Values []string
}

// TypeCount is one series of a TypeCounter: its suffix and its label's
// value, "" without a label.
type TypeCount struct {
	Suffix, Value string
}

// TypeCounts are what one trip counted in its type's counter families.
type TypeCounts struct {
	mu     sync.Mutex
	counts map[TypeCount]uint64
}

type typeCountsKey struct{}

// WithTypeCounts is ctx whose trip counts in counts.
func WithTypeCounts(ctx context.Context, counts *TypeCounts) context.Context {
	return context.WithValue(ctx, typeCountsKey{}, counts)
}

// CountType adds n to the series of the family suffix with the label value
// value ("" without a label), in ctx's TypeCounts; without, nothing.
func CountType(ctx context.Context, suffix, value string, n uint64) {
	counts, _ := ctx.Value(typeCountsKey{}).(*TypeCounts)
	if counts == nil || n == 0 {
		return
	}
	counts.mu.Lock()
	defer counts.mu.Unlock()
	if counts.counts == nil {
		counts.counts = map[TypeCount]uint64{}
	}
	counts.counts[TypeCount{suffix, value}] += n
}

// Counted is a copy of what was counted, nil for nothing: a request the
// trip left behind, as a read a stuck filesystem holds, may count on.
func (c *TypeCounts) Counted() map[TypeCount]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.counts)
}

// StatusClass is the class of an HTTP status, 2xx to 5xx, or "none" for a
// request that got no answer (0) or one outside them (StatusClassUpTo).
func StatusClass(status int) string { return StatusClassUpTo(status, 5) }

// StatusClassUpTo is the class of a final status, 2xx to the class highest,
// as 6xx for SIP's, or "none" for a request that got no answer (0) or one
// outside them.
func StatusClassUpTo(status, highest int) string {
	if status >= 200 && status < (highest+1)*100 {
		return strconv.Itoa(status/100) + "xx"
	}
	return "none"
}

// StatusClasses are the values of StatusClass.
var StatusClasses = []string{"2xx", "3xx", "4xx", "5xx", "none"}

// ResponsesCounter is the counter of the answers of a type that sends HTTP
// requests, by their status's class: each attempt's answer and each
// redirect's, and none for a request that got no answer.
var ResponsesCounter = TypeCounter{Suffix: "responses_total", Label: "class", Values: StatusClasses,
	Help: "Answers to this collector's HTTP requests, each attempt and redirect counted, by the class of their status: 2xx, 3xx, 4xx or 5xx, or none for a request that got no answer."}

// Declares reports whether count is a series of one of rt's Counters: its
// family's, with one of the values of its label, or "" for one without.
func (rt *RequestType) Declares(count TypeCount) bool {
	for _, c := range rt.Counters {
		if c.Suffix == count.Suffix {
			return c.Label == "" && count.Value == "" || slices.Contains(c.Values, count.Value)
		}
	}
	return false
}
