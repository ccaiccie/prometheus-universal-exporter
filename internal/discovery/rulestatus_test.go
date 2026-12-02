package discovery

import (
	"reflect"
	"testing"
)

func TestStatusOfAndRuleFamilies(t *testing.T) {
	r := &RuleOutcome{Name: "web", File: FileProbe, Observers: []string{"pods"}, Matched: 3, Made: []*Made{{Name: "a"}, {Name: "b"}}, Skipped: map[string]int{SkipRefused: 1, SkipUnfilled: 0}, LastError: "boom"}
	st := StatusOf(r, 4)
	want := RuleStatus{Name: "web", File: FileProbe, Observers: []string{"pods"}, Matched: 3, Targets: 2, Skipped: map[string]int{SkipRefused: 1}, Errors: 4, LastError: "boom"}
	if !reflect.DeepEqual(st, want) {
		t.Errorf("status %+v, want %+v", st, want)
	}
	families := RuleFamilies([]*RuleOutcome{r}, map[string]uint64{"web": 4})
	got := map[string][]MetricSample{}
	for _, f := range families {
		got[f.Name] = f.Samples
	}
	if s := got["rule_targets"]; len(s) != 1 || s[0].Value != 2 || !reflect.DeepEqual(s[0].Labels, []string{"rule", "web"}) {
		t.Errorf("rule_targets %+v", s)
	}
	if s := got["rule_errors_total"]; len(s) != 1 || s[0].Value != 4 {
		t.Errorf("rule_errors_total %+v", s)
	}
	if s := got["rule_endpoints_skipped"]; len(s) != len(SkipReasons) || s[1].Value != 1 || s[1].Labels[1] != SkipRefused {
		t.Errorf("rule_endpoints_skipped %+v", s)
	}
}

func TestEndpointsCountsInWords(t *testing.T) {
	if got := Endpoints(1) + ", " + Endpoints(0) + ", " + Endpoints(uint64(3)); got != "1 endpoint, 0 endpoints, 3 endpoints" {
		t.Errorf("got %q", got)
	}
}
