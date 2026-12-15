package exporter

import (
	"fmt"
	"maps"
	"math"
	"math/rand"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/decode"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/transform"
)

// Every answer the exporter writes, for any series a target, a script or a
// rule can give it, is one a strict parser reads back as those series: in the
// text format and in OpenMetrics, with UTF-8 names as each escaping asks.
// These tests make metric sets of hostile names, label names, label values,
// help and values, keep those the exporter's validation lets through, render
// them as /probe does, and read each answer with the exporter's own parser,
// which holds to the reference parser's rules.

// hostileAnswerFormats are the formats a set is answered in: without an
// escaping for classic names, and under each escaping for others.
func hostileAnswerFormats(set *model.MetricSet) []expositionFormat {
	escapings := []string{""}
	if hasUTF8Names(set) {
		escapings = []string{transform.NameEscapingAllowUTF8, transform.NameEscapingUnderscores, transform.NameEscapingDots, transform.NameEscapingValues}
	}
	var formats []expositionFormat
	for _, openMetrics := range []bool{false, true} {
		for _, escaping := range escapings {
			formats = append(formats, expositionFormat{openMetrics: openMetrics, version: openMetricsVersion, escaping: escaping})
		}
	}
	return formats
}

// readHostileAnswer reads an answer with the exporter's parser for its format.
func readHostileAnswer(f expositionFormat, answer []byte) ([]model.Metric, error) {
	r := &fetch.HTTPResponse{StatusCode: http.StatusOK, Body: answer, Headers: http.Header{"Content-Type": {f.contentType()}}}
	d, err := decode.Decode(r, &model.Collector{Decoder: model.DecoderConfig{Type: "prometheus"}})
	if err != nil {
		return nil, err
	}
	return d.Data.(model.MetricSet).Metrics, nil
}

// escapedNamesFailure is why an answer under an escaping other than
// allow-utf-8 has a name a classic scraper cannot take: a metric or label
// name that is not classic, or a label name starting with __, which
// Prometheus reserves; "" for none.
func escapedNamesFailure(metrics []model.Metric) string {
	for _, m := range metrics {
		if !model.ValidMetricName(m.Name) {
			return fmt.Sprintf("metric name %q is not classic", m.Name)
		}
		for k := range m.Labels {
			if !model.ValidLabelName(k) || model.ReservedLabelName(k) {
				return fmt.Sprintf("metric %q has the label name %q", m.Name, k)
			}
		}
	}
	return ""
}

// plainSeries is a set of gauges and untyped series as text: name, labels
// with a value, value and timestamp, in order. 0 and -0 are one value to
// every parser, and NaN is written NaN.
func plainSeries(metrics []model.Metric) []string {
	var out []string
	for _, m := range metrics {
		var b strings.Builder
		fmt.Fprintf(&b, "%q", m.Name)
		for _, k := range model.SortedKeys(m.Labels) {
			if m.Labels[k] != "" {
				fmt.Fprintf(&b, " %q=%q", k, m.Labels[k])
			}
		}
		value := m.Value
		if value == 0 {
			value = 0
		}
		fmt.Fprintf(&b, " %v", value)
		if m.Timestamp != nil {
			fmt.Fprintf(&b, " @%d", *m.Timestamp)
		}
		out = append(out, b.String())
	}
	slices.Sort(out)
	return out
}

// A label name that is not classic is never escaped to one that starts with
// __. Under underscores, é_name__ became __name__, which every parser refuses
// and Prometheus would read as the series' name, and _é became __; under
// dots, é became __. Such a name is written as values escapes it, U__ first,
// with its value; a name that escapes to a classic name is written as the
// scheme escapes it.
func TestEscapedLabelNamesNeverStartWithTwoUnderscores(t *testing.T) {
	set := &model.MetricSet{Metrics: []model.Metric{{
		Name: "up", Type: model.GaugeMetricType, Value: 1,
		Labels: map[string]string{"é_name__": "a", "_é": "b", "é": "c", "x.y": "d"},
	}}}
	if err := set.ValidateNames(model.Limits{}, true); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{
		transform.NameEscapingUnderscores: {"U___e9___name____": "a", "U_____e9_": "b", "_": "c", "x_y": "d"},
		transform.NameEscapingDots:        {"U___e9___name____": "a", "U_____e9_": "b", "U___e9_": "c", "x_dot_y": "d"},
		transform.NameEscapingValues:      {"U___e9___name____": "a", "U_____e9_": "b", "U___e9_": "c", "U__x_2e_y": "d"},
	}
	for _, f := range hostileAnswerFormats(set) {
		if f.escaping == transform.NameEscapingAllowUTF8 {
			continue
		}
		answer := f.appendMetricSet(nil, set)
		metrics, err := readHostileAnswer(f, answer)
		if err != nil {
			t.Errorf("%s: %v\n%s", f.contentType(), err, answer)
			continue
		}
		if failure := escapedNamesFailure(metrics); failure != "" {
			t.Errorf("%s: %s\n%s", f.contentType(), failure, answer)
		}
		if len(metrics) != 1 || !maps.Equal(metrics[0].Labels, want[f.escaping]) {
			t.Errorf("%s: read %v, want the labels %v\n%s", f.contentType(), metrics, want[f.escaping], answer)
		}
	}
}

// hostileSet is a random set of one to four series of hostile names, label
// names, label values, help, values and timestamps, of every type.
func hostileSet(r *rand.Rand) *model.MetricSet {
	pick := func(from []string) string { return from[r.Intn(len(from))] }
	names := []string{"a", "a_total", "_total", "a_count", "a_sum", "a_bucket", "a_created", "a_info", "x:y", "a.b", "a-b", "a_b", "é", "1a", "a b", `"q"`, `back\slash`, "a\nb", "_", "U__a", "a_seconds", "_é", "é_up"}
	labelNames := []string{"l", "le", "quantile", "x.y", "x_y", "é_name__", "ée", "a b", `"`, `\`, "n\nl", "_", "_é", "é", "a.b", "1x"}
	values := []string{"", "v", `"`, `\`, "\n", `\n`, "\xff", "é", "a\"b\\c\nd", "}", ",", "=", "\t", "\r", " ", "#", " # {a=\"b\"} 1", strings.Repeat("long", 4096)}
	helps := []string{"", "h", `a\b`, "a\nb", `"q"`, "\xff", `trailing\`, "# EOF", "x\r"}
	floats := []float64{0, math.Copysign(0, -1), 1, -1, math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64, math.SmallestNonzeroFloat64, 1e21, 123456789012345678, 0.1, -1e-300}
	times := []int64{0, 1, -1, 1700000000123, 1 << 53}
	types := []model.MetricType{model.GaugeMetricType, model.CounterMetricType, model.UntypedMetricType, model.HistogramMetricType, model.SummaryMetricType}
	set := &model.MetricSet{}
	for range 1 + r.Intn(4) {
		m := model.Metric{Name: pick(names), Type: types[r.Intn(len(types))], Help: pick(helps), Value: floats[r.Intn(len(floats))]}
		if r.Intn(4) == 0 {
			m.Timestamp = &times[r.Intn(len(times))]
		}
		if n := r.Intn(3); n > 0 {
			m.Labels = map[string]string{}
			for range n {
				m.Labels[pick(labelNames)] = pick(values)
			}
		}
		switch m.Type {
		case model.HistogramMetricType:
			h := &model.Histogram{Sum: floats[r.Intn(len(floats))], Count: uint64(r.Intn(5)), NoSum: r.Intn(4) == 0, NoCount: r.Intn(4) == 0}
			for range r.Intn(4) {
				h.Buckets = append(h.Buckets, model.Bucket{UpperBound: floats[r.Intn(len(floats))], CumulativeCount: uint64(r.Intn(5))})
			}
			if h.Settle() != nil {
				continue
			}
			m.Histogram = h
		case model.SummaryMetricType:
			s := &model.Summary{Sum: floats[r.Intn(len(floats))], Count: uint64(r.Intn(5))}
			for range r.Intn(3) {
				s.Quantiles = append(s.Quantiles, model.Quantile{Quantile: floats[r.Intn(len(floats))], Value: floats[r.Intn(len(floats))]})
			}
			if s.Settle() != nil {
				continue
			}
			m.Summary = s
		}
		set.Metrics = append(set.Metrics, m)
	}
	return set
}

// escapingMerges reports whether an escaping makes two names of a set one:
// two metric names, or a histogram's or a summary's series beside a metric of
// that name, two label names of a series, or so two series.
func escapingMerges(set *model.MetricSet, scheme string) bool {
	owner := map[string]string{}
	series := map[string]bool{}
	claim := func(name, by string) bool {
		if other, ok := owner[name]; ok && other != by {
			return true
		}
		owner[name] = by
		return false
	}
	for _, m := range set.Metrics {
		name := transform.EscapeName(m.Name, scheme, true)
		suffixes := []string{""}
		switch {
		case m.Histogram != nil:
			suffixes = []string{"", "_bucket", "_sum", "_count"}
		case m.Summary != nil:
			suffixes = []string{"", "_sum", "_count"}
		}
		for _, suffix := range suffixes {
			if claim(name+suffix, m.Name) {
				return true
			}
		}
		labels := escapedLabels(m.Labels, scheme)
		if len(labels) != len(m.Labels) {
			return true
		}
		key := plainSeries([]model.Metric{{Name: name, Labels: labels}})[0]
		if series[key] {
			return true
		}
		series[key] = true
	}
	return false
}

// Every answer of a set the exporter lets through is read by the parser, and
// an escaped answer has only names a classic scraper takes. A set of gauges
// and untyped series is read back as itself, names, labels, values and
// timestamps, in either format, with its names as they are under allow-utf-8.
//
// Escaping can make two names one (a.b and a_b under underscores), which
// METRICS.md documents as reaching the scraper as a duplicate series; such a
// set is left out of the escaped answers.
func TestHostileMetricSetsAreReadBackFromEveryAnswer(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	checked := 0
	for range 4000 {
		set := hostileSet(r)
		utf8Names := r.Intn(2) == 0
		model.SanitizeUTF8(set)
		if set.ValidateNames(model.Limits{}, utf8Names) != nil {
			continue
		}
		plain := !slices.ContainsFunc(set.Metrics, func(m model.Metric) bool {
			return m.Type != model.GaugeMetricType && m.Type != model.UntypedMetricType
		})
		for _, f := range hostileAnswerFormats(set) {
			escaped := f.escaping != "" && f.escaping != transform.NameEscapingAllowUTF8
			if escaped && escapingMerges(set, f.escaping) {
				continue
			}
			answer := f.appendMetricSet(nil, set)
			metrics, err := readHostileAnswer(f, answer)
			if err != nil {
				t.Fatalf("%s: %v\n%s", f.contentType(), err, answer)
			}
			if escaped {
				if failure := escapedNamesFailure(metrics); failure != "" {
					t.Fatalf("%s: %s\n%s", f.contentType(), failure, answer)
				}
				continue
			}
			if plain {
				if got, want := plainSeries(metrics), plainSeries(set.Metrics); !slices.Equal(got, want) {
					t.Fatalf("%s: read\n%q\nwant\n%q\nfrom\n%s", f.contentType(), got, want, answer)
				}
			}
			checked++
		}
	}
	if checked < 1000 {
		t.Fatalf("only %d answers checked", checked)
	}
}
