package discovery

import "fmt"

// RuleRef names a discovery rule and its file, FileStatic or FileProbe.
type RuleRef struct {
	Name string `json:"name"`
	File string `json:"file"`
}

// The results of a discovery source, as the status pages show them: it
// answered last, it fails (and keeps what it last found), or it has not
// answered yet.
const (
	ResultOK      = "ok"
	ResultFailing = "failing"
	ResultPending = "pending"
)

// SourceResult is the result of a source that answered or not, whose last
// failure's text, while it has not answered since, is lastErr.
func SourceResult(answered bool, lastErr string) string {
	switch {
	case lastErr != "":
		return ResultFailing
	case answered:
		return ResultOK
	}
	return ResultPending
}

// RuleStatus is a discovery rule as a status page shows it: its file, its
// observers, the endpoints it matched and the targets it made at its last
// evaluation, those it matched and made none of by reason, and its failures
// over every evaluation, with the last one's text.
type RuleStatus struct {
	Name      string         `json:"name"`
	File      string         `json:"file"`
	Observers []string       `json:"observers"`
	Matched   int            `json:"matched"`
	Targets   int            `json:"targets"`
	Skipped   map[string]int `json:"skipped,omitempty"`
	Errors    uint64         `json:"errors"`
	LastError string         `json:"last_error,omitempty"`
}

// StatusOf is the status of a rule's outcome, with its failures over every
// evaluation.
func StatusOf(r *RuleOutcome, errors uint64) RuleStatus {
	st := RuleStatus{Name: r.Name, File: r.File, Observers: r.Observers, Matched: r.Matched, Targets: len(r.Made), Errors: errors, LastError: r.LastError}
	for reason, n := range r.Skipped {
		if n > 0 {
			if st.Skipped == nil {
				st.Skipped = map[string]int{}
			}
			st.Skipped[reason] = n
		}
	}
	return st
}

// MetricFamily is a family of the rules' metrics: its name after the
// program's prefix, such as rule_targets, its kind, its help and its
// samples.
type MetricFamily struct {
	Name, Kind, Help string
	Samples          []MetricSample
}

// MetricSample is one sample of a family: its labels, as name and value
// pairs sorted by name, and its value.
type MetricSample struct {
	Labels []string
	Value  float64
}

// RuleFamilies are the families of what each rule matched, made and left
// out at its last evaluation, and its failures over every evaluation, by
// rule name.
func RuleFamilies(rules []*RuleOutcome, errors map[string]uint64) []MetricFamily {
	matched := MetricFamily{Name: "rule_endpoints_matched", Kind: "gauge", Help: "Endpoints each discovery rule matched at its last evaluation."}
	targets := MetricFamily{Name: "rule_targets", Kind: "gauge", Help: "Targets each discovery rule made at its last evaluation."}
	skipped := MetricFamily{Name: "rule_endpoints_skipped", Kind: "gauge", Help: "Endpoints each discovery rule matched but made no target of at its last evaluation, by reason: unfilled, refused, over_bound, name_clash or exclusive."}
	errs := MetricFamily{Name: "rule_errors_total", Kind: "counter", Help: "Endpoints each discovery rule's when or from_annotations failed on, over every evaluation."}
	for _, r := range rules {
		rule := []string{"rule", r.Name}
		matched.Samples = append(matched.Samples, MetricSample{rule, float64(r.Matched)})
		targets.Samples = append(targets.Samples, MetricSample{rule, float64(len(r.Made))})
		for _, reason := range SkipReasons {
			skipped.Samples = append(skipped.Samples, MetricSample{[]string{"reason", reason, "rule", r.Name}, float64(r.Skipped[reason])})
		}
		errs.Samples = append(errs.Samples, MetricSample{rule, float64(errors[r.Name])})
	}
	return []MetricFamily{matched, targets, skipped, errs}
}

// LeftOut is a sentence for each reason a rule of ev made no target of
// endpoints it matched, and for its failures, each rule named as what, such
// as "rule": what the pages list as left out and the log warns of. An
// endpoint an exclusive rule before it took is not left out, since the file
// asks for that; it is counted in the rule's skips alone.
func LeftOut(ev *Evaluation, what string) []string {
	var out []string
	for _, r := range ev.Rules {
		for _, reason := range SkipReasons {
			if n := r.Skipped[reason]; n > 0 && reason != SkipExclusive {
				out = append(out, fmt.Sprintf("%s %q: %s it matched made no target (%s)", what, r.Name, Endpoints(n), reason))
			}
		}
		if r.Errors > 0 {
			out = append(out, fmt.Sprintf("%s %q failed on %s, last %s", what, r.Name, Endpoints(r.Errors), r.LastError))
		}
	}
	return out
}

// Endpoints is n endpoints, as a sentence says it: 1 endpoint, 2 endpoints.
func Endpoints[N int | uint64](n N) string {
	if n == 1 {
		return "1 endpoint"
	}
	return fmt.Sprintf("%d endpoints", n)
}
