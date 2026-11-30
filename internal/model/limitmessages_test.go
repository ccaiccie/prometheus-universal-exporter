package model

import (
	"errors"
	"strings"
	"testing"
)

// A scrape that fails for a limit says which: the metric, what was over the
// limit and by how much, the limit with its key, and what to change. A label
// value names both ways out, truncate: true on the label where one of the
// collector's rules gives it, and a larger limit: the check knows no
// collector, and a label may be one no rule gives.
func TestALimitFailureNamesTheLimitItsKeyAndTheRemedy(t *testing.T) {
	limits := Limits{MaxLabelsPerMetric: 2, MaxLabelValueLength: 10, MaxMetricNameLength: 12, MaxHelpLength: 8}
	gauge := func(name, help string, labels map[string]string) MetricSet {
		return MetricSet{Metrics: []Metric{{Name: name, Help: help, Type: GaugeMetricType, Value: 1, Labels: labels}}}
	}
	for _, test := range []struct {
		name string
		set  MetricSet
		want string
	}{
		{
			name: "a label value one byte over the limit",
			set:  gauge("host_note", "", map[string]string{"note": "abcdefghijk"}),
			want: `metric "host_note" label "note" value is 11 bytes, longer than limits.max_label_value_length 10; a label one of the collector's rules gives can be cut to fit with truncate: true on that label, or raise limits.max_label_value_length`,
		},
		{
			name: "a label value counted in bytes, not characters",
			set:  gauge("host_note", "", map[string]string{"note": "ééééééé"}),
			want: `metric "host_note" label "note" value is 14 bytes, longer than limits.max_label_value_length 10; a label one of the collector's rules gives can be cut to fit with truncate: true on that label, or raise limits.max_label_value_length`,
		},
		{
			name: "a label value at the limit",
			set:  gauge("host_note", "", map[string]string{"note": "abcdefghij"}),
		},
		{
			name: "one label more than the limit",
			set:  gauge("host_note", "", map[string]string{"a": "1", "b": "2", "c": "3"}),
			want: `metric "host_note" has 3 labels, more than limits.max_labels_per_metric 2; drop labels it does not need or raise limits.max_labels_per_metric`,
		},
		{
			name: "as many labels as the limit",
			set:  gauge("host_note", "", map[string]string{"a": "1", "b": "2"}),
		},
		{
			name: "a help text one byte over the limit",
			set:  gauge("host_note", "123456789", nil),
			want: `metric "host_note" help is 9 bytes, longer than limits.max_help_length 8; shorten it or raise limits.max_help_length`,
		},
		{
			name: "a help text at the limit",
			set:  gauge("host_note", "12345678", nil),
		},
		{
			// It named its limit and the limit's key already, and reads as it did.
			name: "a metric name one byte over the limit",
			set:  gauge("host_note_xyz", "", nil),
			want: `invalid metric name "host_note_xyz": longer than limits.max_metric_name_length 12`,
		},
		{
			name: "a metric name at the limit",
			set:  gauge("host_note_xy", "", nil),
		},
	} {
		err := test.set.Validate(limits)
		switch {
		case test.want == "" && err != nil:
			t.Errorf("%s: refused with %v, want accepted", test.name, err)
		case test.want != "" && (err == nil || err.Error() != test.want):
			t.Errorf("%s: the error is\n%v\nwant\n%s", test.name, err, test.want)
		}
	}
	// A limit left at 0 holds nothing back.
	long := strings.Repeat("x", 4096)
	unlimited := gauge("m"+long, long, map[string]string{"a": long, "b": "2", "c": "3"})
	if err := unlimited.Validate(Limits{}); err != nil {
		t.Errorf("without limits the set is refused: %v", err)
	}
}

// A limit's failure says by how much the series was over it, which a
// response that changes makes another number on every scrape: the failure
// is recognised without it, by the metric, the label and the limit — a
// label's value, a count of labels, a help text and a count of series of
// another size are each one failure, and of another metric, label or limit
// another.
func TestLimitFailuresOfAnotherSizeAreRecognisedAsOne(t *testing.T) {
	limits := Limits{MaxLabelsPerMetric: 2, MaxLabelValueLength: 10, MaxHelpLength: 8}
	failure := func(l Limits, name, help string, labels map[string]string) error {
		t.Helper()
		set := MetricSet{Metrics: []Metric{{Name: name, Help: help, Type: GaugeMetricType, Value: 1, Labels: labels}}}
		err := set.Validate(l)
		if err == nil {
			t.Fatalf("%v under %+v is accepted", set, l)
		}
		return err
	}
	wider := limits
	wider.MaxLabelValueLength, wider.MaxLabelsPerMetric, wider.MaxHelpLength = 11, 1, 7
	long, longer := strings.Repeat("x", 11), strings.Repeat("x", 40)
	for name, errs := range map[string][3]error{
		"a label value":                     {failure(limits, "m", "", map[string]string{"note": long}), failure(limits, "m", "", map[string]string{"note": longer}), failure(limits, "m", "", map[string]string{"text": long})},
		"a label value under another limit": {failure(limits, "m", "", map[string]string{"note": longer}), failure(limits, "m", "", map[string]string{"note": long}), failure(wider, "m", "", map[string]string{"note": longer})},
		"a count of labels":                 {failure(limits, "m", "", map[string]string{"a": "1", "b": "2", "c": "3"}), failure(limits, "m", "", map[string]string{"a": "1", "b": "2", "c": "3", "d": "4"}), failure(wider, "m", "", map[string]string{"a": "1", "b": "2", "c": "3"})},
		"a help text":                       {failure(limits, "m", long, nil), failure(limits, "m", longer, nil), failure(limits, "n", long, nil)},
		"a count of series":                 {MetricCountError(11, 10), MetricCountError(250, 10), MetricCountError(11, 9)},
	} {
		a, b, other := errs[0], errs[1], errs[2]
		if a.Error() == b.Error() || SameFailureText(a) != SameFailureText(b) || SameFailureText(a) == SameFailureText(other) {
			t.Errorf("%s: %v and %v are recognised by\n%s\n%s\nand %v by\n%s\nwant the first two as one and the third as another", name, a, b, SameFailureText(a), SameFailureText(b), other, SameFailureText(other))
		}
	}
	if err := MetricCountError(11, 10); !errors.Is(err, ErrLimitExceeded) || err.Error() != "metric count 11 exceeds limit 10" {
		t.Errorf("the count's failure is %v, marked as a limit's: %v", err, errors.Is(err, ErrLimitExceeded))
	}
}
