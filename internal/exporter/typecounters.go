package exporter

import (
	"fmt"
	"maps"
	"slices"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A request type's own counter families (fetch.TypeCounter) are counted
// in the context of each trip (fetch.CountType), added to the statistics of
// the collector, and of its request with the per-request series, when the
// trip ends (pipeline.go), and published by collector here, each in its
// type's group.

// addTypeCounts adds counts to v's.
func (v *statsValues) addTypeCounts(counts map[fetch.TypeCount]uint64) {
	if len(counts) == 0 {
		return
	}
	if v.typeCounts == nil {
		v.typeCounts = make(map[fetch.TypeCount]uint64, len(counts))
	}
	for k, n := range counts {
		v.typeCounts[k] += n
	}
}

// typeCounterName is the name of the family suffix of requestType.
func typeCounterName(requestType, suffix string) string {
	return "http_exporter_" + requestType + "_" + suffix
}

// typeCounterMetrics are the counter families of the request types of the
// collectors names, whose types are requestTypes and counts values: a
// series of each value of each family for each collector of its type, from
// zero, the series of a family together. A count of no series its type
// declares cannot be published, and is a mistake (selfMetricMistake); a
// collector no longer configured has no type, and none of its series.
func typeCounterMetrics(names []string, values map[string]statsValues, requestTypes map[string]string) []model.Metric {
	for _, collector := range names {
		rt := fetch.RequestTypes[requestTypes[collector]]
		for count := range values[collector].typeCounts {
			if rt != nil && !rt.Declares(count) {
				selfMetricMistake.Get()(fmt.Sprintf("collector %q of request type %q counted in %s with value %q, which its type does not declare", collector, requestTypes[collector], count.Suffix, count.Value))
			}
		}
	}
	var out []model.Metric
	for _, requestType := range slices.Sorted(maps.Keys(fetch.RequestTypes)) {
		for _, counter := range fetch.RequestTypes[requestType].Counters {
			name := typeCounterName(requestType, counter.Suffix)
			labelValues := counter.Values
			if counter.Label == "" {
				labelValues = []string{""}
			}
			for _, collector := range names {
				if requestTypes[collector] != requestType {
					continue
				}
				v := values[collector]
				for _, value := range labelValues {
					labels := map[string]string{"collector": collector}
					if counter.Label != "" {
						labels[counter.Label] = value
					}
					out = append(out, model.Metric{
						Name: name, Help: counter.Help, Type: model.CounterMetricType, Labels: labels,
						Value: float64(v.typeCounts[fetch.TypeCount{Suffix: counter.Suffix, Value: value}]), Created: createdMillis(v.created),
					})
				}
			}
		}
	}
	return out
}
