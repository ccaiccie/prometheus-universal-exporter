package model

import (
	"fmt"
	"strings"
	"testing"
)

// limits.max_label_name_length holds every label name of every series to a
// length, as limits.max_metric_name_length holds a metric's name: a target or
// a script that wrote a label name of megabytes had it served, cached and
// exported whole.

// A label name one byte over the limit fails the set naming the metric, the
// label, the limit and its key, and the two ways out; one at the limit
// passes; the length is counted in bytes; a limit of 0 holds nothing back.
func TestALabelNameOverItsLimitFailsTheSetNamingTheLimit(t *testing.T) {
	limits := Limits{MaxLabelNameLength: 4}
	gauge := func(labels map[string]string) MetricSet {
		return MetricSet{Metrics: []Metric{{Name: "host_note", Type: GaugeMetricType, Value: 1, Labels: labels}}}
	}
	for _, test := range []struct {
		name   string
		labels map[string]string
		want   string
	}{
		{name: "one byte over", labels: map[string]string{"zones": "a"},
			want: `metric "host_note" label name "zones" is longer than limits.max_label_name_length 4; rename the label with transform.rename_labels, or raise limits.max_label_name_length`},
		{name: "at the limit", labels: map[string]string{"zone": "a"}},
		{name: "under the limit, with an empty value", labels: map[string]string{"z": ""}},
		{name: "the first of two by name", labels: map[string]string{"zones": "a", "notes": "b", "a": "c"},
			want: `metric "host_note" label name "notes" is longer than limits.max_label_name_length 4; rename the label with transform.rename_labels, or raise limits.max_label_name_length`},
	} {
		set := gauge(test.labels)
		err := set.Validate(limits)
		switch {
		case test.want == "" && err != nil:
			t.Errorf("%s: refused with %v, want accepted", test.name, err)
		case test.want != "" && (err == nil || err.Error() != test.want):
			t.Errorf("%s: the error is\n%v\nwant\n%s", test.name, err, test.want)
		}
	}
	long := gauge(map[string]string{strings.Repeat("l", 1<<16): "v"})
	if err := long.Validate(Limits{}); err != nil {
		t.Errorf("a limit of 0 refuses a long label name: %v", err)
	}
	if err := long.Validate(Limits{MaxLabelNameLength: 1 << 16}); err != nil {
		t.Errorf("a label name at a raised limit is refused: %v", err)
	}
}

// A label name of megabytes is shown in the error by its first 200 bytes and
// its length, as a metric name is, and the error is recognised without the
// length, so a name that grows from one scrape to the next is one failure to
// the log.
func TestAnEnormousLabelNameIsShownByItsStart(t *testing.T) {
	name := strings.Repeat("l", 10<<20)
	set := MetricSet{Metrics: []Metric{{Name: "m", Type: GaugeMetricType, Value: 1, Labels: map[string]string{name: "v"}}}}
	err := set.Validate(Limits{MaxLabelNameLength: 200})
	want := fmt.Sprintf(`metric "m" label name "%s"... (%d bytes) is longer than limits.max_label_name_length 200; rename the label with transform.rename_labels, or raise limits.max_label_name_length`, name[:200], len(name))
	if err == nil || err.Error() != want {
		t.Fatalf("the error is %.400v, want %.400s", err, want)
	}
	set.Metrics[0].Labels = map[string]string{name + "ll": "v"}
	if again := set.Validate(Limits{MaxLabelNameLength: 200}); SameFailureText(again) != SameFailureText(err) {
		t.Errorf("a longer name is recognised as %q, the first as %q", SameFailureText(again), SameFailureText(err))
	}
}

// The checks keep their order: a metric name that is no name or too long is
// named before any label; a label name that is no name is named as such,
// however long; a label name too long is named before its value, and before
// it starts with the __ Prometheus reserves.
func TestALabelNameTooLongIsCheckedInItsPlace(t *testing.T) {
	limits := Limits{MaxMetricNameLength: 5, MaxLabelNameLength: 5, MaxLabelValueLength: 2}
	for _, test := range []struct {
		name   string
		metric string
		labels map[string]string
		want   string
	}{
		{name: "a metric name too long beside", metric: "metric", labels: map[string]string{"labels": "v"},
			want: `invalid metric name "metric": longer than limits.max_metric_name_length 5`},
		{name: "a label name that is no name", metric: "m", labels: map[string]string{"lab-els": "v"},
			want: `metric "m" has label "lab-els", which is not a classic Prometheus label name`},
		{name: "a value too long beside", metric: "m", labels: map[string]string{"labels": "value"},
			want: `metric "m" label name "labels" is longer than limits.max_label_name_length 5`},
		{name: "a reserved name", metric: "m", labels: map[string]string{"__labels": "v"},
			want: `metric "m" label name "__labels" is longer than limits.max_label_name_length 5`},
		{name: "a value too long and a name too long after it", metric: "m", labels: map[string]string{"a": "value", "labels": "v"},
			want: `metric "m" label "a" value is 5 bytes, longer than limits.max_label_value_length 2`},
	} {
		set := MetricSet{Metrics: []Metric{{Name: test.metric, Type: GaugeMetricType, Value: 1, Labels: test.labels}}}
		if err := set.Validate(limits); err == nil || !strings.HasPrefix(err.Error(), test.want) {
			t.Errorf("%s: the error is %v, want it to start with %s", test.name, err, test.want)
		}
	}
}

// le and quantile, which a histogram's buckets and a summary's quantiles
// carry, are label names too: a histogram passes at any limit from 2 bytes
// and a summary from 8, and under that is refused naming the label.
func TestLeAndQuantileAreHeldToTheLabelNameLimit(t *testing.T) {
	histogram := Metric{Name: "h", Type: HistogramMetricType, Labels: map[string]string{"a": "1"}, Histogram: &Histogram{Buckets: []Bucket{{UpperBound: 1, CumulativeCount: 1}}, Count: 1}}
	summary := Metric{Name: "s", Type: SummaryMetricType, Labels: map[string]string{"a": "1"}, Summary: &Summary{Quantiles: []Quantile{{Quantile: 0.5, Value: 1}}, Count: 1}}
	for _, test := range []struct {
		metric Metric
		limit  int
		want   string
	}{
		{histogram, 0, ""},
		{histogram, 200, ""},
		{histogram, 2, ""},
		{histogram, 1, `metric "h" is a histogram, whose buckets carry the label le, which is longer than limits.max_label_name_length 1; raise limits.max_label_name_length`},
		{summary, 8, ""},
		{summary, 200, ""},
		{summary, 7, `metric "s" is a summary, whose quantiles carry the label quantile, which is longer than limits.max_label_name_length 7; raise limits.max_label_name_length`},
	} {
		set := MetricSet{Metrics: []Metric{test.metric}}
		err := set.Validate(Limits{MaxLabelNameLength: test.limit})
		switch {
		case test.want == "" && err != nil:
			t.Errorf("%s at %d: refused with %v", test.metric.Type, test.limit, err)
		case test.want != "" && (err == nil || err.Error() != test.want):
			t.Errorf("%s at %d: the error is %v, want %s", test.metric.Type, test.limit, err, test.want)
		}
	}
}
