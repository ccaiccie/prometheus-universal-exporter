package decode

import (
	"bytes"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// sameFloat reports whether two floats are the same bit for bit, so that a
// NaN is itself and -0 is not 0.
func sameFloat(a, b float64) bool { return math.Float64bits(a) == math.Float64bits(b) }

// sameMetrics says where two parses differ, or nothing when they do not:
// old is the series expected and got the series read.
func sameMetrics(old, got []model.Metric) string {
	if len(old) != len(got) || (old == nil) != (got == nil) {
		return fmt.Sprintf("%d series (nil: %v), were %d (nil: %v)", len(got), got == nil, len(old), old == nil)
	}
	for i := range old {
		a, b := old[i], got[i]
		where := fmt.Sprintf("series %d, %s%v", i, a.Name, a.Labels)
		switch {
		case a.Name != b.Name || a.Help != b.Help || a.Type != b.Type:
			return fmt.Sprintf("%s: is %s %q (%q), was %s %q (%q)", where, b.Type, b.Name, b.Help, a.Type, a.Name, a.Help)
		case !reflect.DeepEqual(a.Labels, b.Labels):
			// A series without labels has an empty map, not none.
			return fmt.Sprintf("%s: labels %#v, were %#v", where, b.Labels, a.Labels)
		case !sameFloat(a.Value, b.Value):
			return fmt.Sprintf("%s: value %v, was %v", where, b.Value, a.Value)
		case (a.Timestamp == nil) != (b.Timestamp == nil) || a.Timestamp != nil && *a.Timestamp != *b.Timestamp:
			return fmt.Sprintf("%s: timestamp %v, was %v", where, describeTime(b.Timestamp), describeTime(a.Timestamp))
		case (a.Histogram == nil) != (b.Histogram == nil) || (a.Summary == nil) != (b.Summary == nil):
			return fmt.Sprintf("%s: histogram %v, summary %v, were %v and %v", where, b.Histogram, b.Summary, a.Histogram, a.Summary)
		}
		if h, g := a.Histogram, b.Histogram; h != nil {
			if len(h.Buckets) != len(g.Buckets) || !sameFloat(h.Sum, g.Sum) || h.Count != g.Count || h.NoSum != g.NoSum || h.NoCount != g.NoCount {
				return fmt.Sprintf("%s: histogram %+v, was %+v", where, *g, *h)
			}
			for j := range h.Buckets {
				if !sameFloat(h.Buckets[j].UpperBound, g.Buckets[j].UpperBound) || h.Buckets[j].CumulativeCount != g.Buckets[j].CumulativeCount {
					return fmt.Sprintf("%s: bucket %d is %+v, was %+v", where, j, g.Buckets[j], h.Buckets[j])
				}
			}
		}
		if s, g := a.Summary, b.Summary; s != nil {
			if len(s.Quantiles) != len(g.Quantiles) || !sameFloat(s.Sum, g.Sum) || s.Count != g.Count || s.NoSum != g.NoSum || s.NoCount != g.NoCount {
				return fmt.Sprintf("%s: summary %+v, was %+v", where, *g, *s)
			}
			for j := range s.Quantiles {
				if !sameFloat(s.Quantiles[j].Quantile, g.Quantiles[j].Quantile) || !sameFloat(s.Quantiles[j].Value, g.Quantiles[j].Value) {
					return fmt.Sprintf("%s: quantile %d is %+v, was %+v", where, j, g.Quantiles[j], s.Quantiles[j])
				}
			}
		}
	}
	return ""
}

func describeTime(at *int64) string {
	if at == nil {
		return "none"
	}
	return strconv.FormatInt(*at, 10)
}

// promReading is a way to read an exposition: as OpenMetrics or not, keeping
// every family or those whose names have an a in them, and with a limit on
// the series kept or without one.
type promReading struct {
	openMetrics bool
	filtered    bool
	limit       int
}

func (r promReading) String() string {
	return fmt.Sprintf("openMetrics=%v filtered=%v limit=%d", r.openMetrics, r.filtered, r.limit)
}

// options are the reading as the parser's options. asked collects the
// names the filter is asked about, in order: the parser asks once for each
// family, at its first sample.
func (r promReading) options(asked *[]string) promOptions {
	options := promOptions{openMetrics: r.openMetrics, limit: r.limit}
	if r.filtered {
		options.keep = func(name string) bool {
			*asked = append(*asked, name)
			return strings.Contains(name, "a")
		}
	}
	return options
}

// mayHoldAnEmptyLabel reports whether body may have a label with an empty
// value: one is written name="", so a body without two quotes side by side
// has none. Other things are written so too, an empty quoted name and a
// quote escaped before a value's end.
func mayHoldAnEmptyLabel(body []byte) bool { return bytes.Contains(body, []byte(`""`)) }

// promReadings are the ways every body of the table is read.
var promReadings = []promReading{{}, {openMetrics: true}, {filtered: true}, {openMetrics: true, filtered: true}, {limit: 1}, {limit: 3}, {openMetrics: true, limit: 2}, {filtered: true, limit: 2}}
