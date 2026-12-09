package jmx

import (
	"slices"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// jmx_exporter's names: without rules, jmx_exporter names a sample by its
// domain, the value of its MBean's first key property, the attribute and
// the keys within it, joined by _ and made safe, and labels it with the
// MBean's other key properties, in the order its name was registered with.
// kafka.server:type=BrokerTopicMetrics,name=MessagesInPerSec's Count is
// kafka_server_BrokerTopicMetrics_Count{name="MessagesInPerSec"}, and
// java.lang:type=Memory's HeapMemoryUsage's used
// java_lang_Memory_HeapMemoryUsage_used. jmxExposition writes the samples
// so, as Prometheus text of untyped series.

// jmxSeries is a sample as jmx_exporter names it.
type jmxSeries struct {
	name   string
	labels []fetch.Label // by name
	help   string
	value  float64
}

// jmxExposition writes doc's samples as Prometheus text, each family's
// series together, the families by name. A series named and labelled as
// one before it, as two MBeans whose properties differ only in characters
// a name cannot hold can be, is left out.
func jmxExposition(doc *jmxDocument) []byte {
	families := map[string][]jmxSeries{}
	seen := map[string]bool{}
	for _, s := range doc.Samples {
		series := jmxSeriesOf(s)
		var k strings.Builder
		k.WriteString(series.name)
		for _, label := range series.labels {
			k.WriteByte(0)
			k.WriteString(label.Name)
			k.WriteByte(0)
			k.WriteString(label.Value)
		}
		key := k.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		families[series.name] = append(families[series.name], series)
	}
	var b fetch.PromText
	for _, name := range model.SortedKeys(families) {
		family := families[name]
		b.Family(name, family[0].help, "untyped")
		for _, series := range family {
			b.Sample(name, series.labels, series.value, 0)
		}
	}
	return b.Bytes()
}

// jmxSeriesOf names and labels s as jmx_exporter does.
func jmxSeriesOf(s jmxSample) jmxSeries {
	parts := []string{s.Domain}
	if len(s.ordered) > 0 {
		parts = append(parts, s.ordered[0].Value)
	}
	parts = append(append(parts, s.Attribute), s.Path...)
	series := jmxSeries{
		name:  safeName(strings.Join(parts, "_")),
		help:  s.MBean + " " + strings.Join(append([]string{s.Attribute}, s.Path...), "."),
		value: s.Value,
	}
	if len(s.ordered) > 1 {
		names := map[string]bool{}
		for _, p := range s.ordered[1:] {
			name := safeName(p.Key)
			if names[name] {
				continue // the first of the properties a label name stands for
			}
			names[name] = true
			series.labels = append(series.labels, fetch.Label{Name: name, Value: p.Value})
		}
		slices.SortFunc(series.labels, func(a, b fetch.Label) int { return strings.Compare(a.Name, b.Name) })
	}
	return series
}

// safeName is jmx_exporter's: every character but a letter, a digit, : and
// _ turned into _, a run of _ made one, and _ before a leading digit.
func safeName(name string) string {
	var b strings.Builder
	underscore := false
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		b.WriteByte('_')
		underscore = true
	}
	for _, r := range name {
		legal := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == ':'
		if legal {
			b.WriteRune(r)
			underscore = false
			continue
		}
		if !underscore {
			b.WriteByte('_')
			underscore = true
		}
	}
	return b.String()
}
