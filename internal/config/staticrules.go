package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"gopkg.in/yaml.v3"
)

// The exporter reads the discovery rules of its static target file, in a
// build that has them (docs/DISCOVERY-RULES.md): its observers, each a
// dns_sd one, and the discovered_targets entries that name them. It asks
// the observers as it asks the dns_sd sources of an inline entry
// (staticdiscoveryrun.go), and the rules make their targets of what the
// observers last found, after the inline entries' targets. The exporter
// alone takes no from_annotations rule, nor a kubernetes, file_sd or
// http_sd observer, which are the allocator's, and ignores shard_key and
// weight_template, which only allocate.

// ObserversKey is the static target file's key for its observers.
const ObserversKey = discovery.ObserversKey

// observerKeys are the keys an observer of the exporter's file may have.
var observerKeys = []string{"name", discovery.KindDNSSD, "max_endpoints", discovery.KindKubernetes, discovery.KindFileSD, discovery.KindHTTPSD}

// fileRules are a static target file's discovery rules as read: the rules,
// the file's head they are read with, and the target each rule makes of a
// sample endpoint, which the checks against the configuration read.
type fileRules struct {
	set     discovery.RuleSet
	head    string
	samples []model.StaticTarget
}

// isRule says a discovered_targets entry is a rule: it names observers.
func isRule(entry *yaml.Node) bool {
	if entry.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(entry.Content); i += 2 {
		if entry.Content[i].Value == discovery.ObserversKey {
			return true
		}
	}
	return false
}

// SplitRules takes the rules out of a discovered_targets list: the inline
// entries are left, nil when there are none.
func SplitRules(list *yaml.Node) (inline *yaml.Node, rules []*yaml.Node) {
	if list.Kind != yaml.SequenceNode {
		return list, nil
	}
	kept := &yaml.Node{Kind: yaml.SequenceNode, Tag: list.Tag, Line: list.Line, Column: list.Column}
	for _, entry := range list.Content {
		if isRule(entry) {
			rules = append(rules, entry)
		} else {
			kept.Content = append(kept.Content, entry)
		}
	}
	if len(kept.Content) == 0 && len(rules) > 0 {
		return nil, rules
	}
	return kept, rules
}

// readObservers reads the file's observers: each named, and a dns_sd one.
func readObservers(node *yaml.Node) ([]model.DiscoverySource, error) {
	if node.Kind != yaml.SequenceNode || len(node.Content) == 0 {
		return nil, errors.New("observers must be a list of observers, each with a name and dns_sd")
	}
	var out []model.DiscoverySource
	for i, item := range node.Content {
		if item.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("observer %d is not a mapping", i)
		}
		o := model.DiscoverySource{}
		for j := 0; j+1 < len(item.Content); j += 2 {
			key, value := item.Content[j], item.Content[j+1]
			if !slices.Contains(observerKeys, key.Value) {
				return nil, fmt.Errorf("line %d: an observer has no key %s; it has name, dns_sd and max_endpoints", key.Line, key.Value)
			}
			switch key.Value {
			case "name":
				o.Name = value.Value
			case "max_endpoints":
				if err := value.Decode(&o.MaxTargets); err != nil || o.MaxTargets < 0 {
					return nil, fmt.Errorf("observer %d: max_endpoints must be a whole number, 0 or more", i)
				}
			case discovery.KindDNSSD:
				if err := checkDNSSDKeys(value); err != nil {
					return nil, err
				}
				o.DNSSD = &model.DNSSDConfig{}
				if err := value.Decode(o.DNSSD); err != nil {
					return nil, fmt.Errorf("observer %d dns_sd: %w", i, yamlError(err))
				}
			default:
				return nil, fmt.Errorf("observer %d is a %s observer, which the target allocator (pue-allocator) asks; the exporter asks dns_sd observers alone, so run the exporter with the allocator, or find the endpoints by DNS", i, key.Value)
			}
		}
		if !discoverySourceName.MatchString(o.Name) {
			return nil, fmt.Errorf("observer %d has the name %q; a name is required, and is letters, digits, _, . and -, not starting with . or -", i, o.Name)
		}
		if slices.ContainsFunc(out, func(other model.DiscoverySource) bool { return other.Name == o.Name }) {
			return nil, fmt.Errorf("observer %q is defined twice; give each observer its own name", o.Name)
		}
		if o.DNSSD == nil {
			return nil, fmt.Errorf("observer %q must set dns_sd, the one kind of observer the exporter asks", o.Name)
		}
		if o.DNSSD.RefreshInterval == 0 {
			// So that a new endpoint makes its target within it.
			o.DNSSD.RefreshInterval = model.Duration(discovery.DefaultObserverRefresh)
		}
		if err := checkDiscoverySource(&o); err != nil {
			return nil, fmt.Errorf("observer %q: %s", o.Name, strings.Replace(err.Error(), "max_targets", "max_endpoints", 1))
		}
		out = append(out, o)
	}
	return out, nil
}

// checkDNSSDKeys refuses a key a dns_sd block does not take, at its line.
func checkDNSSDKeys(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return nil
	}
	for j := 0; j+1 < len(value.Content); j += 2 {
		if k := value.Content[j]; !slices.Contains(dnsSDKeys, k.Value) {
			return fmt.Errorf("line %d: dns_sd has no key %s; it has %s", k.Line, k.Value, strings.Join(dnsSDKeys, ", "))
		}
	}
	return nil
}

// readFileRules reads the file's observers and rules, with head as the
// file's top-level keys. inline are the names of its inline entries, which
// no rule may share or begin with followed by _, nor the other way about.
func readFileRules(observers *yaml.Node, rules []*yaml.Node, head []*yaml.Node, inline []string) ([]model.DiscoverySource, *fileRules, error) {
	if discovery.Rules == nil {
		what := ObserversKey
		if observers == nil {
			what = DiscoveredTargetsKey + " entries with observers"
		}
		return nil, nil, discovery.RulesNotBuilt(what)
	}
	if observers == nil {
		return nil, nil, fmt.Errorf("%s entries name observers, but the file has no %s", DiscoveredTargetsKey, ObserversKey)
	}
	list, err := readObservers(observers)
	if err != nil {
		return nil, nil, err
	}
	fr := &fileRules{head: mappingText(head)}
	var seen []discovery.Observer
	for _, o := range list {
		seen = append(seen, discovery.Observer{Name: o.Name, Kind: discovery.KindDNSSD})
	}
	entry := &model.DiscoveredEntry{Head: fr.head}
	fr.set, err = discovery.Rules.ReadRules(rules, discovery.RuleOptions{
		Standalone:        true,
		Observers:         seen,
		DefaultMaxTargets: DefaultMaxDiscoveredTargets,
		Collector:         func(string) (string, bool) { return "", true },
		Check: func(m *discovery.Made) error {
			t, err := discoveredTarget(entry, m.Node)
			if err == nil {
				fr.samples = append(fr.samples, *t)
			}
			return err
		},
	})
	if err != nil {
		return nil, nil, err
	}
	used := fr.set.Observers()
	for _, o := range list {
		if !slices.Contains(used, o.Name) {
			return nil, nil, fmt.Errorf("observer %q is named by no rule; remove it, or name it in a rule's observers", o.Name)
		}
	}
	names := append(slices.Clone(inline), fr.set.Names()...)
	for i, a := range names {
		for j, b := range names {
			switch {
			case i != j && a == b:
				return nil, nil, fmt.Errorf("%s entry %q is defined twice; give each entry and rule its own name", DiscoveredTargetsKey, a)
			case i != j && strings.HasPrefix(b, a+"_"):
				return nil, nil, fmt.Errorf("%s entry %q begins with entry %q's name and _, so a target of one could be named as a target of the other; rename one", DiscoveredTargetsKey, b, a)
			}
		}
	}
	return list, fr, nil
}

// checkRuleSamples checks the target each rule makes of a sample endpoint
// against the configuration, as an inline entry's sample is.
func checkRuleSamples(f *model.StaticTargetFile, c *model.Config) error {
	fr, ok := f.Rules.(*fileRules)
	if !ok {
		return nil
	}
	for i := range fr.samples {
		if err := checkTargetsAgainst(fr.samples[i:i+1], c); err != nil {
			return fmt.Errorf("%s rule target %q, made of a sample endpoint: %w", DiscoveredTargetsKey, fr.samples[i].Target, err)
		}
	}
	return nil
}

// observerSourceKey names an observer for as long as its configuration
// stays the same, as discoverySourceKey names an entry's source.
func observerSourceKey(o *model.DiscoverySource) string {
	return "\x00observer\x00" + discoverySourceKey(&model.DiscoveredEntry{Name: o.Name}, o)
}

// ruleHost is the exporter's side of evaluating rules: each made target is
// checked as an inline entry's discovered target is, and may take no name
// a target before it has.
type ruleHost struct {
	head    string
	config  *model.Config
	taken   map[string]bool
	checks  discoveryChecks
	now     discoveryChecks
	results map[*discovery.Made]*model.StaticTarget
}

func (h *ruleHost) Written(name string) bool { return h.taken[name] }

func (h *ruleHost) Check(m *discovery.Made) error {
	text, _ := yaml.Marshal(m.Node)
	result, known := h.checks.targets[string(text)]
	if !known {
		t, err := discoveredTarget(&model.DiscoveredEntry{Head: h.head}, m.Node)
		if err == nil {
			err = checkTargetsAgainst([]model.StaticTarget{*t}, h.config)
		}
		result = discoveryCheck{target: t, err: err}
	}
	h.now.targets[string(text)] = result
	if result.err == nil {
		h.results[m] = result.target
	}
	return result.err
}

// ruleEvaluation is the last evaluation of the file's rules, for the
// self-metrics and the status page, with what the observers found.
type ruleEvaluation struct {
	evaluation *discovery.Evaluation
	endpoints  map[string][]discovery.Endpoint
}

// endpointsOf are the endpoints each observer of f last found, by name; an
// observer that has not answered has none.
func endpointsOf(f *model.StaticTargetFile, found map[string][]discovery.Target) map[string][]discovery.Endpoint {
	out := map[string][]discovery.Endpoint{}
	for i := range f.Observers {
		o := &f.Observers[i]
		out[o.Name] = discovery.Rules.Endpoints(o.Name, discovery.KindDNSSD, found[observerSourceKey(o)])
	}
	return out
}

// expandRules adds to out the targets f's rules make of what the observers
// found, after out's own, and returns what each rule made and the
// sentences of what was left out. checks and now are as expandDiscovered's.
func expandRules(f, out *model.StaticTargetFile, found map[string][]discovery.Target, c *model.Config, checks, now discoveryChecks) (*ruleEvaluation, []string) {
	fr, ok := f.Rules.(*fileRules)
	if !ok || discovery.Rules == nil {
		return nil, nil
	}
	host := &ruleHost{head: fr.head, config: c, taken: map[string]bool{}, checks: checks, now: now, results: map[*discovery.Made]*model.StaticTarget{}}
	for _, t := range out.Targets {
		host.taken[t.Name] = true
	}
	endpoints := endpointsOf(f, found)
	ev := fr.set.Evaluate(endpoints, host, map[string]bool{})
	var skipped []string
	for _, r := range ev.Rules {
		for _, m := range r.Made {
			out.Targets = append(out.Targets, *host.results[m])
		}
		for _, reason := range discovery.SkipReasons {
			if n := r.Skipped[reason]; n > 0 {
				skipped = append(skipped, fmt.Sprintf("rule %q: %d endpoints matched made no target (%s)", r.Name, n, reason))
			}
		}
		if r.Errors > 0 {
			skipped = append(skipped, fmt.Sprintf("rule %q failed on %d endpoints, last %s", r.Name, r.Errors, r.LastError))
		}
	}
	return &ruleEvaluation{evaluation: ev, endpoints: endpoints}, skipped
}

// takePending is the rules' evaluation that made f, nil when f was made by
// none (a file without rules, or one put in force without discovered).
func (m *Manager) takePending(f *model.StaticTargetFile) *ruleEvaluation {
	m.discovery.mu.Lock()
	defer m.discovery.mu.Unlock()
	if m.discovery.pendingFile != f {
		return nil
	}
	ev := m.discovery.pending
	m.discovery.pendingFile, m.discovery.pending = nil, nil
	return ev
}

// noteRules keeps the rules' last evaluation, counts their failures, and
// logs each target a rule makes that it did not before, and each it no
// longer makes. reloadMu is held.
func (m *Manager) noteRules(ev *ruleEvaluation) {
	m.discovery.mu.Lock()
	before := m.discovery.rules
	m.discovery.rules = ev
	if m.discovery.ruleErrors == nil {
		m.discovery.ruleErrors = map[string]uint64{}
	}
	if ev != nil {
		for _, r := range ev.evaluation.Rules {
			m.discovery.ruleErrors[r.Name] += r.Errors
		}
	}
	m.discovery.mu.Unlock()
	if ev == nil {
		return
	}
	old := map[string]string{}
	if before != nil {
		for _, r := range before.evaluation.Rules {
			for _, made := range r.Made {
				old[made.Name] = r.Name
			}
		}
	}
	now := map[string]bool{}
	for _, r := range ev.evaluation.Rules {
		for _, made := range r.Made {
			now[made.Name] = true
			if _, had := old[made.Name]; !had {
				m.logger.Info("discovery rule made a target", "rule", r.Name, "target", made.Name, "endpoint", made.Endpoint, "address", fetch.RedactText(made.Target))
			}
		}
	}
	for _, name := range model.SortedKeys(old) {
		if !now[name] {
			m.logger.Info("discovery rule no longer makes a target", "rule", old[name], "target", name)
		}
	}
}

// RuleHelp is the help of the rules' families.
var RuleHelp = map[string]string{
	"http_exporter_observer_endpoints":                      "Endpoints each observer of the static target file last found, by type.",
	"http_exporter_observer_refreshes_total":                "Asks of each observer of the static target file, by result: success or failure.",
	"http_exporter_observer_last_success_timestamp_seconds": "Unix time each observer of the static target file last answered; 0 for one that never has.",
	"http_exporter_rule_endpoints_matched":                  "Endpoints each discovery rule of the static target file matched at its last evaluation.",
	"http_exporter_rule_targets":                            "Targets each discovery rule of the static target file made at its last evaluation.",
	"http_exporter_rule_endpoints_skipped":                  "Endpoints each discovery rule matched but made no target of at its last evaluation, by reason: unfilled, refused, over_bound, name_clash or exclusive.",
	"http_exporter_rule_errors_total":                       "Endpoints each discovery rule's when or from_annotations failed on, over every evaluation.",
}

// ruleMetricsLocked renders the observers' and the rules' families, one
// family at a time. discovery.mu is held.
func (m *Manager) ruleMetricsLocked() []model.Metric {
	metric := func(name string, kind model.MetricType, value float64, labels ...string) model.Metric {
		l := map[string]string{}
		for i := 0; i+1 < len(labels); i += 2 {
			l[labels[i]] = labels[i+1]
		}
		return model.Metric{Name: name, Help: RuleHelp[name], Type: kind, Value: value, Labels: l}
	}
	var observers []*discoverySourceState
	for _, s := range m.discovery.sources {
		if s.entry == "" {
			observers = append(observers, s)
		}
	}
	slices.SortFunc(observers, func(a, b *discoverySourceState) int { return strings.Compare(a.source.Name, b.source.Name) })
	var endpoints, refreshes, last []model.Metric
	for _, s := range observers {
		name := s.source.Name
		// By type, as the rules read them; an observer that has not
		// answered counts none of its kind's type.
		byType := map[string]int{discovery.EndpointTypeDNS: 0}
		if discovery.Rules != nil {
			for _, e := range discovery.Rules.Endpoints(name, discovery.KindDNSSD, s.found) {
				byType[e.Type]++
			}
		}
		for _, typ := range model.SortedKeys(byType) {
			endpoints = append(endpoints, metric("http_exporter_observer_endpoints", model.GaugeMetricType, float64(byType[typ]), "observer", name, "type", typ))
		}
		refreshes = append(refreshes,
			metric("http_exporter_observer_refreshes_total", model.CounterMetricType, float64(s.failures), "observer", name, "result", "failure"),
			metric("http_exporter_observer_refreshes_total", model.CounterMetricType, float64(s.successes), "observer", name, "result", "success"))
		at := 0.0
		if !s.lastSuccess.IsZero() {
			at = model.ScrapeTimestamp(s.lastSuccess)
		}
		last = append(last, metric("http_exporter_observer_last_success_timestamp_seconds", model.GaugeMetricType, at, "observer", name))
	}
	out := append(append(endpoints, refreshes...), last...)
	if m.discovery.rules == nil {
		return out
	}
	var matched, targets, skipped, errs []model.Metric
	for _, r := range m.discovery.rules.evaluation.Rules {
		matched = append(matched, metric("http_exporter_rule_endpoints_matched", model.GaugeMetricType, float64(r.Matched), "rule", r.Name))
		targets = append(targets, metric("http_exporter_rule_targets", model.GaugeMetricType, float64(len(r.Made)), "rule", r.Name))
		for _, reason := range discovery.SkipReasons {
			skipped = append(skipped, metric("http_exporter_rule_endpoints_skipped", model.GaugeMetricType, float64(r.Skipped[reason]), "rule", r.Name, "reason", reason))
		}
		errs = append(errs, metric("http_exporter_rule_errors_total", model.CounterMetricType, float64(m.discovery.ruleErrors[r.Name]), "rule", r.Name))
	}
	return append(append(append(append(out, matched...), targets...), skipped...), errs...)
}

// ObserverStatus is an observer as the status page shows it.
type ObserverStatus struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Endpoints   int    `json:"endpoints"`
	Answered    bool   `json:"answered"`
	LastSuccess string `json:"last_success,omitempty"`
	LastError   string `json:"last_error,omitempty"`
}

// RuleStatus is a rule as the status page shows it: what it read, matched
// and made at its last evaluation, and what it left out, by reason.
type RuleStatus struct {
	Name      string         `json:"name"`
	Observers []string       `json:"observers"`
	Matched   int            `json:"matched"`
	Targets   []string       `json:"targets"`
	Skipped   map[string]int `json:"skipped,omitempty"`
	Errors    uint64         `json:"errors"`
	LastError string         `json:"last_error,omitempty"`
}

// RulesStatus is the observers and rules of the static target file in
// force, for the status page.
func (m *Manager) RulesStatus() ([]ObserverStatus, []RuleStatus) {
	m.discovery.mu.Lock()
	defer m.discovery.mu.Unlock()
	var observers []ObserverStatus
	for _, s := range m.discovery.sources {
		if s.entry != "" {
			continue
		}
		o := ObserverStatus{Name: s.source.Name, Kind: discovery.KindDNSSD, Endpoints: len(s.found), Answered: s.answered, LastError: s.lastErr}
		if !s.lastSuccess.IsZero() {
			o.LastSuccess = s.lastSuccess.UTC().Format("2006-01-02T15:04:05Z07:00")
		}
		observers = append(observers, o)
	}
	slices.SortFunc(observers, func(a, b ObserverStatus) int { return strings.Compare(a.Name, b.Name) })
	var rules []RuleStatus
	if f := m.StaticTargetFile(); f != nil && m.discovery.rules == nil {
		fr, _ := f.Rules.(*fileRules)
		if fr == nil {
			return observers, nil
		}
		// Not yet evaluated: the rules of the file in force, of nothing.
		for _, name := range fr.set.Names() {
			rules = append(rules, RuleStatus{Name: name, Targets: []string{}})
		}
	}
	if m.discovery.rules != nil {
		for _, r := range m.discovery.rules.evaluation.Rules {
			st := RuleStatus{Name: r.Name, Observers: r.Observers, Matched: r.Matched, Targets: []string{}, Skipped: map[string]int{}, Errors: m.discovery.ruleErrors[r.Name], LastError: r.LastError}
			for _, made := range r.Made {
				st.Targets = append(st.Targets, made.Name)
			}
			for reason, n := range r.Skipped {
				if n > 0 {
					st.Skipped[reason] = n
				}
			}
			rules = append(rules, st)
		}
	}
	return observers, rules
}

// ExplainRule says what the rule made of the endpoint of the key, at the
// observers' last answers, line by line; ok is false when the file in force
// has no such rule.
func (m *Manager) ExplainRule(rule, key string) ([]string, bool) {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	c, f := m.InForce()
	fr, ok := f.Rules.(*fileRules)
	if f == nil || !ok || discovery.Rules == nil {
		return nil, false
	}
	found := map[string][]discovery.Target{}
	m.discovery.mu.Lock()
	for key, s := range m.discovery.sources {
		if s.answered {
			found[key] = s.found
		}
	}
	checks := m.discovery.checks
	m.discovery.mu.Unlock()
	host := &ruleHost{head: fr.head, config: c, taken: map[string]bool{}, checks: checks, now: discoveryChecks{targets: map[string]discoveryCheck{}}, results: map[*discovery.Made]*model.StaticTarget{}}
	for _, t := range f.Targets {
		// The targets before the rules' are those the file writes and
		// those its inline entries make.
		if !fr.ownsTarget(t.Name) {
			host.taken[t.Name] = true
		}
	}
	return fr.set.Explain(endpointsOf(f, found), host, map[string]bool{}, rule, key)
}

// ownsTarget says a target's name is one a rule of the file makes: its
// rule's name and _.
func (fr *fileRules) ownsTarget(name string) bool {
	for _, r := range fr.set.Names() {
		if strings.HasPrefix(name, r+"_") {
			return true
		}
	}
	return false
}
