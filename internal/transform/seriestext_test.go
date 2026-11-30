package transform

import (
	"fmt"
	"math"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// seriesText writes a series out, every part of it: a float by its bits, so
// that NaN is itself, the labels in the order of their names, and whether
// there is a map of them at all.
func seriesText(m model.Metric) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q type=%q help=%q value=%x created=%d", m.Name, m.Type, m.Help, math.Float64bits(m.Value), m.Created)
	if m.Timestamp != nil {
		fmt.Fprintf(&b, " at=%d", *m.Timestamp)
	}
	if m.Labels != nil {
		b.WriteString(" labels:")
	}
	for _, name := range model.SortedKeys(m.Labels) {
		fmt.Fprintf(&b, " %q=%q", name, m.Labels[name])
	}
	if h := m.Histogram; h != nil {
		fmt.Fprintf(&b, " histogram sum=%x count=%d %v %v", math.Float64bits(h.Sum), h.Count, h.NoSum, h.NoCount)
		for _, bucket := range h.Buckets {
			fmt.Fprintf(&b, " %x:%d", math.Float64bits(bucket.UpperBound), bucket.CumulativeCount)
		}
	}
	if s := m.Summary; s != nil {
		fmt.Fprintf(&b, " summary sum=%x count=%d %v %v", math.Float64bits(s.Sum), s.Count, s.NoSum, s.NoCount)
		for _, quantile := range s.Quantiles {
			fmt.Fprintf(&b, " %x:%x", math.Float64bits(quantile.Quantile), math.Float64bits(quantile.Value))
		}
	}
	return b.String()
}

// setText is seriesText of every series of a set, a line each.
func setText(set []model.Metric) string {
	var b strings.Builder
	for _, m := range set {
		b.WriteString(seriesText(m))
		b.WriteByte('\n')
	}
	return b.String()
}
