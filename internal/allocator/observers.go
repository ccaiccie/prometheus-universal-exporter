package allocator

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"gopkg.in/yaml.v3"
)

// The discovery rules of the allocator's input files, in a build that has
// them (docs/DISCOVERY-RULES.md): the observers of the static target file
// and the probe targets file, and the rules that name them, which are
// discovered_targets entries and probe jobs.
//   - An observer is a discovery source of the inputs (sourceSpec of kind
//     observer). Only the leader asks it; the other instances take what it
//     found from the leader's snapshot, as they take every source's.
//   - What an observer found travels as a source's answer does: each
//     endpoint a discovered target whose address is its key and whose one
//     label, endpointLabel, is its document. The label's name holds the
//     document's format version, so an instance that takes a snapshot of
//     another version keeps what it holds (takeSnapshot).
//   - Every instance evaluates the rules itself (expandRules), in file
//     order, the static target file's before the probe targets file's,
//     each observer's endpoints in key order. So the same snapshot and
//     files make the same targets, bundles and service discovery answers
//     on every instance.

// endpointLabel carries an endpoint's document in an observer's answer.
var endpointLabel = "__pue_endpoint_v" + strconv.Itoa(discovery.EndpointVersion)

// ObserverConfig is an observer of an input file: exactly one of the kinds
// of discovery source, with their keys, and max_endpoints for max_targets.
type ObserverConfig struct {
	Name         string                    `yaml:"name"`
	FileSD       *FileSDConfig             `yaml:"file_sd"`
	HTTPSD       *HTTPSDConfig             `yaml:"http_sd"`
	Kubernetes   *ObserverKubernetesConfig `yaml:"kubernetes"`
	DNSSD        *DNSSDConfig              `yaml:"dns_sd"`
	MaxEndpoints int                       `yaml:"max_endpoints"`
}

// ObserverKubernetesConfig is a kubernetes observer: a kubernetes source's
// keys, and the role it lists, pod, endpointslice (the default), service or
// node.
type ObserverKubernetesConfig struct {
	KubernetesConfig `yaml:",inline"`
	Role             string `yaml:"role"`
}

// readObservers reads an observers list of file (static or probe), each
// named, checked as a discovery source is, with base the file's directory.
func readObservers(node *yaml.Node, base string, defaultRefresh time.Duration) ([]DiscoveryConfig, error) {
	var list []ObserverConfig
	if err := decodeStrict(node, &list); err != nil {
		return nil, fmt.Errorf("observers: %w", err)
	}
	if len(list) == 0 {
		return nil, errors.New("observers must not be empty")
	}
	var out []DiscoveryConfig
	for i, o := range list {
		if o.Name == "" {
			return nil, fmt.Errorf("observer %d has no name; the rules name an observer by it", i)
		}
		d := DiscoveryConfig{Name: o.Name, FileSD: o.FileSD, HTTPSD: o.HTTPSD, DNSSD: o.DNSSD, MaxTargets: o.MaxEndpoints, observer: true}
		if o.Kubernetes != nil {
			d.Kubernetes, d.role = &o.Kubernetes.KubernetesConfig, cmp.Or(o.Kubernetes.Role, "endpointslice")
		}
		out = append(out, d)
	}
	if defaultRefresh == 0 {
		for i := range out {
			out[i].defaultObserverRefresh()
		}
	}
	if err := checkDiscovery(out, base, defaultRefresh); err != nil {
		return nil, fmt.Errorf("observers: %s", strings.NewReplacer("discovery source", "observer", "max_targets", "max_endpoints").Replace(err.Error()))
	}
	return out, nil
}

// defaultObserverRefresh gives an observer that sets no refresh_interval
// discovery.DefaultObserverRefresh, so a new endpoint makes its target
// within it, where a source of its kind takes its kind's default.
func (d *DiscoveryConfig) defaultObserverRefresh() {
	every := model.Duration(discovery.DefaultObserverRefresh)
	switch {
	case d.FileSD != nil && d.FileSD.RefreshInterval == 0:
		d.FileSD.RefreshInterval = every
	case d.HTTPSD != nil && d.HTTPSD.RefreshInterval == 0:
		d.HTTPSD.RefreshInterval = every
	case d.Kubernetes != nil && d.Kubernetes.RefreshInterval == 0:
		d.Kubernetes.RefreshInterval = every
	case d.DNSSD != nil && d.DNSSD.RefreshInterval == 0:
		d.DNSSD.RefreshInterval = every
	}
}

// observerOf is the observer as the rules see it.
func observerOf(d *DiscoveryConfig) discovery.Observer {
	return discovery.Observer{Name: d.Name, Kind: d.kind(), Role: d.role}
}

// observe asks an observer once: its endpoints, as an answer (endpointLabel).
func observe(ctx context.Context, d *DiscoveryConfig, limit int, logger *slog.Logger) ([]discovered, error) {
	if discovery.Rules == nil {
		return nil, discovery.RulesNotBuilt("an observer")
	}
	var endpoints []discovery.Endpoint
	switch {
	case d.Kubernetes != nil:
		k := d.Kubernetes
		addressType := cmp.Or(k.AddressType, DefaultAddressType)
		if addressType == "any" {
			addressType = ""
		}
		var err error
		endpoints, err = discovery.Rules.ListKubernetes(ctx, discovery.KubernetesQuery{
			Observer: d.Name, Role: d.role, Namespaces: k.Namespaces, AllNamespaces: k.AllNamespaces,
			LabelSelector: k.LabelSelector, IncludeNotReady: k.IncludeNotReady, AddressType: addressType,
			Timeout: d.timeout(), Limit: limit, ServiceAccountDir: serviceAccountDir,
			PageSize: kubernetesPageSize, MaxPageBytes: maxDiscoveryAnswerBytes,
			Smaller: func(path string, size int) {
				logger.Debug("a page of a kubernetes observer's listing was larger than a discovery answer may be; the listing asked for smaller pages", "observer", d.Name, "path", path, "bytes", maxDiscoveryAnswerBytes, "page_size", size)
			},
		})
		if err != nil {
			return nil, err
		}
	default:
		var found []discovered
		var err error
		switch {
		case d.DNSSD != nil:
			found, err = discovery.RefreshDNSSD(ctx, d.DNSSD, nil, limit, d.timeout())
		case d.FileSD != nil:
			var groups []TargetGroup
			if groups, err = refreshFileSD(d.FileSD); err == nil {
				found, err = flatten(groups, nil, limit)
			}
		default:
			var groups []TargetGroup
			if groups, err = refreshHTTPSD(ctx, d.HTTPSD, seconds(d.refresh().Seconds()), d.timeout()); err == nil {
				found, err = flatten(groups, nil, limit)
			}
		}
		if err != nil {
			return nil, err
		}
		endpoints = discovery.Rules.Endpoints(d.Name, d.kind(), found)
	}
	out := make([]discovered, len(endpoints))
	for i := range endpoints {
		doc, _ := json.Marshal(&endpoints[i])
		out[i] = discovered{Address: endpoints[i].Key, Labels: map[string]string{endpointLabel: string(doc)}}
	}
	return out, nil
}

// endpointsOf reads an observer's answer back into endpoints. ok is false
// when an endpoint is not of this instance's format version, or not one at
// all.
func endpointsOf(found []discovered) ([]discovery.Endpoint, bool) {
	out := make([]discovery.Endpoint, 0, len(found))
	for _, d := range found {
		doc, has := d.Labels[endpointLabel]
		if !has {
			return nil, false
		}
		var e discovery.Endpoint
		if json.Unmarshal([]byte(doc), &e) != nil || e.Key != d.Address {
			return nil, false
		}
		out = append(out, e)
	}
	return out, true
}

// currentEndpoints says an observer's answer is endpoints of this
// instance's format version.
func currentEndpoints(found []discovered) bool {
	_, ok := endpointsOf(found)
	return ok
}

// inputRules are the discovery rules of the inputs: their observers, and
// the rules of the static target file and of the probe targets file.
type inputRules struct {
	observers     []DiscoveryConfig
	static, probe discovery.RuleSet
	// staticNames are the static target file's rules, by name.
	staticNames map[string]bool
}

// readInputRules reads the rules of both files. staticEntries are the
// static target file's rule entries, and probeJobs the probe targets file's
// rule jobs. inline are the names of the inline discovered_targets entries.
func (in *Inputs) readInputRules(staticObservers, probeObservers *yaml.Node, staticEntries []*yaml.Node, p Paths) error {
	var probeJobs []*yaml.Node
	if in.Probes != nil {
		probeJobs = in.Probes.ruleNodes
	}
	if staticObservers == nil && probeObservers == nil && len(staticEntries) == 0 && len(probeJobs) == 0 {
		return nil
	}
	if discovery.Rules == nil {
		return discovery.RulesNotBuilt("observers, and the rules that name them,")
	}
	r := &inputRules{staticNames: map[string]bool{}}
	for _, file := range []struct {
		node       *yaml.Node
		name, path string
	}{{staticObservers, "static target file", p.StaticTargets}, {probeObservers, "probe targets file", p.ProbeTargets}} {
		if file.node == nil {
			continue
		}
		list, err := readObservers(file.node, filepath.Dir(file.path), p.DiscoveryRefresh)
		if err != nil {
			return fmt.Errorf("%s %s: %w", file.name, file.path, err)
		}
		for _, o := range list {
			if slices.ContainsFunc(r.observers, func(other DiscoveryConfig) bool { return other.Name == o.Name }) {
				return fmt.Errorf("observer %q is defined twice; define it once, in either file, and the rules of both files name it", o.Name)
			}
			r.observers = append(r.observers, o)
		}
	}
	var observers []discovery.Observer
	for i := range r.observers {
		observers = append(observers, observerOf(&r.observers[i]))
	}
	collector := func(name string) (string, bool) {
		c := model.CollectorByName(in.Config, name)
		if c == nil {
			return "", false
		}
		return cmp.Or(c.Request.Type, "http"), true
	}
	var err error
	if len(staticEntries) > 0 {
		r.static, err = discovery.Rules.ReadRules(staticEntries, discovery.RuleOptions{
			Observers: observers, DefaultMaxTargets: cmp.Or(p.MaxDiscoveredTargets, DefaultMaxDiscoveredTargets), Collector: collector,
			Check: func(m *discovery.Made) error { _, err := in.checkStaticRuleTarget(m); return err },
		})
		if err != nil {
			return fmt.Errorf("static target file %s: %w", p.StaticTargets, err)
		}
		for _, name := range r.static.Names() {
			r.staticNames[name] = true
		}
	}
	if len(probeJobs) > 0 {
		r.probe, err = discovery.Rules.ReadRules(probeJobs, discovery.RuleOptions{
			Probe: true, Observers: observers, DefaultMaxTargets: cmp.Or(p.MaxDiscoveredTargets, DefaultMaxDiscoveredTargets), Collector: collector,
			Check: func(m *discovery.Made) error { return in.checkProbeRuleTarget(m, nil) },
		})
		if err != nil {
			return fmt.Errorf("probe targets file %s: %w", p.ProbeTargets, err)
		}
	}
	var used []string
	for _, set := range []discovery.RuleSet{r.static, r.probe} {
		if set != nil {
			used = append(used, set.Observers()...)
		}
	}
	for _, o := range r.observers {
		if !slices.Contains(used, o.Name) {
			return fmt.Errorf("observer %q is named by no rule; remove it, or name it in a rule's observers", o.Name)
		}
	}
	names := in.entryNames()
	if r.static != nil {
		names = append(names, r.static.Names()...)
	}
	for i, a := range names {
		for j, b := range names {
			switch {
			case i != j && a == b:
				return fmt.Errorf("%s entry %q is defined twice; give each entry and rule its own name", config.DiscoveredTargetsKey, a)
			case i != j && strings.HasPrefix(b, a+"_"):
				return fmt.Errorf("%s entry %q begins with entry %q's name and _, so a target of one could be named as a target of the other; rename one", config.DiscoveredTargetsKey, b, a)
			}
		}
	}
	in.rules = r
	return nil
}

// entryNames are the names of the inline discovered_targets entries.
func (in *Inputs) entryNames() []string {
	out := make([]string, len(in.entries))
	for i, e := range in.entries {
		out[i] = e.name
	}
	return out
}

// checkStaticRuleTarget checks a static target a rule made, as a target of
// the file, against the configuration.
func (in *Inputs) checkStaticRuleTarget(m *discovery.Made) (*model.StaticTarget, error) {
	t, err := checkStaticTarget(in.static.head, m.Node)
	if err == nil {
		err = config.ValidateStaticTargetsAgainst(&model.StaticTargetFile{Targets: []model.StaticTarget{*t}}, in.Config)
	}
	return t, err
}

// checkProbeRuleTarget checks a probe target a rule made of job, the rule's
// own job when nil: its collector takes it, and its parameters are ones a
// probe of that collector may be sent.
func (in *Inputs) checkProbeRuleTarget(m *discovery.Made, job *ProbeJob) error {
	if job == nil {
		job = in.Probes.job(m.Rule)
	}
	name := cmp.Or(m.Collector, job.Collector)
	collector := model.CollectorByName(in.Config, name)
	if collector == nil {
		return fmt.Errorf("collector %q is not a collector of the configuration", name)
	}
	if err := fetch.CheckTarget(collector, m.Target, true); err != nil {
		return fmt.Errorf("target %q: %w", m.Target, err)
	}
	for _, label := range model.SortedKeys(m.Labels) {
		if err := checkProbeLabel(label); err != nil {
			return err
		}
	}
	params := map[string]string{}
	for k, v := range job.Params {
		params[k] = v
	}
	for k, v := range m.Params {
		params[k] = v
	}
	return checkProbeParams(collector, params)
}

// ruleOutcomes are what the rules made at the last expansion, for the
// status page and the metrics: the static target file's rules, then the
// probe targets file's.
type ruleOutcomes struct {
	rules []*discovery.RuleOutcome
	// probe says which of rules are probe jobs.
	probe map[string]bool
	// endpoints counts each observer's endpoints, by type.
	endpoints map[string]map[string]int
}

// staticRuleHost is the static target file's side of evaluating rules:
// a made target is checked as a target of the file, at most once for its
// text, and takes no name another target has.
type staticRuleHost struct {
	in           *Inputs
	index        map[string]int
	checked, now map[string]checkedTarget
	loaded       map[*discovery.Made]*model.StaticTarget
}

func (h *staticRuleHost) Written(name string) bool {
	_, taken := h.index[name]
	return taken
}

func (h *staticRuleHost) Check(m *discovery.Made) error {
	text, _ := yaml.Marshal(m.Node)
	result, known := h.checked[string(text)]
	if !known {
		t, err := h.in.checkStaticRuleTarget(m)
		result = checkedTarget{target: t, err: err}
	}
	h.now[string(text)] = result
	if result.err == nil {
		h.loaded[m] = result.target
	}
	return result.err
}

// probeRuleHost is the probe targets file's: a made target is checked as
// its job's, and one its job lists already is refused.
type probeRuleHost struct {
	in   *Inputs
	jobs map[string]*ProbeJob
	seen map[string]map[string]bool
}

func (h *probeRuleHost) Written(string) bool { return false }

func (h *probeRuleHost) Check(m *discovery.Made) error {
	job := h.jobs[m.Rule]
	if h.seen[m.Rule][m.Target] {
		return fmt.Errorf("target %q is listed already", m.Target)
	}
	if err := h.in.checkProbeRuleTarget(m, job); err != nil {
		return err
	}
	h.seen[m.Rule][m.Target] = true
	return nil
}

// expandRules adds the targets the rules make of what the observers found
// to out, after the targets out has: the static target file's rules' to
// its targets, and each rule job's to its job. Called by expand.
func (in *Inputs) expandRules(out *Inputs, found map[string][]discovered, checked, now map[string]checkedTarget, skipped *[]string) {
	if in.rules == nil {
		return
	}
	endpoints := in.ruleEndpoints(found)
	claimed := map[string]bool{}
	outcomes := &ruleOutcomes{probe: map[string]bool{}, endpoints: map[string]map[string]int{}}
	for o, list := range endpoints {
		outcomes.endpoints[o] = map[string]int{}
		for _, e := range list {
			outcomes.endpoints[o][e.Type]++
		}
	}
	if in.rules.static != nil {
		host := &staticRuleHost{in: in, index: cloneIndex(out.targetIndex), checked: checked, now: now, loaded: map[*discovery.Made]*model.StaticTarget{}}
		ev := in.rules.static.Evaluate(endpoints, host, claimed)
		in.addStaticRuleTargets(out, ev, host)
		outcomes.rules = append(outcomes.rules, ev.Rules...)
		noteSkipped(ev, "rule", skipped)
	}
	if in.rules.probe != nil && out.Probes != nil {
		host := in.probeHost(out)
		ev := in.rules.probe.Evaluate(endpoints, host, claimed)
		for _, r := range ev.Rules {
			outcomes.probe[r.Name] = true
			addProbeRuleTargets(host.jobs[r.Name], r)
		}
		outcomes.rules = append(outcomes.rules, ev.Rules...)
		noteSkipped(ev, "probe job", skipped)
	}
	out.outcomes = outcomes
}

// noteSkipped adds a sentence for each reason a rule made no target of
// endpoints it matched, and for its failures.
func noteSkipped(ev *discovery.Evaluation, what string, skipped *[]string) {
	for _, r := range ev.Rules {
		for _, reason := range discovery.SkipReasons {
			if n := r.Skipped[reason]; n > 0 && reason != discovery.SkipExclusive {
				*skipped = append(*skipped, fmt.Sprintf("%s %q: %d endpoints it matched made no target (%s)", what, r.Name, n, reason))
			}
		}
		if r.Errors > 0 {
			*skipped = append(*skipped, fmt.Sprintf("%s %q failed on %d endpoints, last %s", what, r.Name, r.Errors, r.LastError))
		}
	}
}

// addStaticRuleTargets puts the static rules' targets after out's, each
// with its shard key and weight, the rule its origin.
func (in *Inputs) addStaticRuleTargets(out *Inputs, ev *discovery.Evaluation, host *staticRuleHost) {
	targets := &model.StaticTargetFile{Interval: out.Targets.Interval, Concurrency: out.Targets.Concurrency, Targets: slices.Clone(out.Targets.Targets)}
	static := &staticDocument{head: out.static.head, targets: slices.Clone(out.static.targets)}
	shardKeys, weights := slices.Clone(out.shardKeys), slices.Clone(out.weights)
	origins := make([]string, len(out.Targets.Targets))
	copy(origins, out.origins)
	index := cloneIndex(out.targetIndex)
	for _, r := range ev.Rules {
		for _, m := range r.Made {
			index[m.Name] = len(targets.Targets)
			targets.Targets = append(targets.Targets, *host.loaded[m])
			static.targets = append(static.targets, m.Node)
			shardKeys = append(shardKeys, cmp.Or(m.ShardKey, m.Name))
			weights = append(weights, in.ruleWeight(m))
			origins = append(origins, r.Name)
		}
	}
	out.Targets, out.static, out.shardKeys, out.targetIndex, out.weights, out.origins = targets, static, shardKeys, index, weights, origins
}

// ruleWeight is a made target's weight in thousandths: its own, or the
// file's default_weight.
func (in *Inputs) ruleWeight(m *discovery.Made) int64 {
	if m.HasWeight {
		if w, reason := weightMilli(m.Weight); reason == "" {
			return w
		}
	}
	return in.defaultWeight
}

// addProbeRuleTargets puts a rule job's targets into it, in the order the
// rule made them, each with its labels, parameters, collector, shard key
// and weight.
func addProbeRuleTargets(j *ProbeJob, r *discovery.RuleOutcome) {
	if j == nil {
		return
	}
	for _, m := range r.Made {
		j.Targets = append(j.Targets, m.Target)
		j.labelsOf[m.Target] = m.Labels
		if len(m.Params) > 0 {
			j.paramsOf[m.Target] = m.Params
		}
		if m.Collector != "" {
			j.collectorOf[m.Target] = m.Collector
		}
		if m.ShardKey != "" {
			j.shardKeys[m.Target] = m.ShardKey
		}
		if m.HasWeight {
			if w, reason := weightMilli(m.Weight); reason == "" {
				j.weightOf[m.Target] = w
			}
		}
	}
}

// cloneIndex is a copy of m.
func cloneIndex(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// RuleStatus is a discovery rule as the status shows it: its file (static
// or probe), its observers, the endpoints it matched, the targets it made,
// those it matched and made none of by reason, and its failures over every
// expansion, with the last one's text.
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

// rulesStatus are the rules of the inputs in force.
func (a *Allocator) rulesStatus() []RuleStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inputs == nil || a.inputs.outcomes == nil {
		return nil
	}
	var out []RuleStatus
	for _, r := range a.inputs.outcomes.rules {
		st := RuleStatus{Name: r.Name, File: "static", Observers: r.Observers, Matched: r.Matched, Targets: len(r.Made), Errors: a.ruleErrors[r.Name], LastError: r.LastError}
		if a.inputs.outcomes.probe[r.Name] {
			st.File = "probe"
		}
		for reason, n := range r.Skipped {
			if n > 0 {
				if st.Skipped == nil {
					st.Skipped = map[string]int{}
				}
				st.Skipped[reason] = n
			}
		}
		out = append(out, st)
	}
	return out
}

// RuleExplanation says what a rule made of one endpoint, line by line.
type RuleExplanation struct {
	Rule     string   `json:"rule"`
	Endpoint string   `json:"endpoint"`
	Lines    []string `json:"lines"`
}

// ExplainRule says what the rule makes of the endpoint of the key, as the
// observers last found it: whether it matches, and the target it makes or
// why none. known is false when the input files have no such rule.
func (a *Allocator) ExplainRule(rule, key string) (RuleExplanation, bool) {
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()
	base := a.base
	if base == nil || base.rules == nil {
		return RuleExplanation{}, false
	}
	found := a.foundBySource()
	lines, ok := base.explainRule(found, rule, key)
	return RuleExplanation{Rule: rule, Endpoint: key, Lines: lines}, ok
}

// explainRule is expandRules for one rule and one endpoint: the inputs are
// expanded without the rules, and the rules are evaluated as expandRules
// evaluates them, the static target file's before the probe targets file's.
func (in *Inputs) explainRule(found map[string][]discovered, rule, key string) ([]string, bool) {
	bare := *in
	bare.rules = nil
	out, _, _ := bare.expand(found, map[string]checkedTarget{})
	endpoints := in.ruleEndpoints(found)
	claimed := map[string]bool{}
	if set := in.rules.static; set != nil {
		host := &staticRuleHost{in: in, index: cloneIndex(out.targetIndex), checked: map[string]checkedTarget{}, now: map[string]checkedTarget{}, loaded: map[*discovery.Made]*model.StaticTarget{}}
		if slices.Contains(set.Names(), rule) {
			return set.Explain(endpoints, host, claimed, rule, key)
		}
		set.Evaluate(endpoints, host, claimed)
	}
	if set := in.rules.probe; set != nil && slices.Contains(set.Names(), rule) && out.Probes != nil {
		return set.Explain(endpoints, in.probeHost(out), claimed, rule, key)
	}
	return nil, false
}

// ruleEndpoints are the endpoints each observer last found, by name.
func (in *Inputs) ruleEndpoints(found map[string][]discovered) map[string][]discovery.Endpoint {
	endpoints := map[string][]discovery.Endpoint{}
	for _, s := range in.sources {
		if s.kind == observerKind {
			endpoints[s.owner], _ = endpointsOf(found[s.key])
		}
	}
	return endpoints
}

// probeHost is the probe targets file's host for out's rule jobs.
func (in *Inputs) probeHost(out *Inputs) *probeRuleHost {
	host := &probeRuleHost{in: in, jobs: map[string]*ProbeJob{}, seen: map[string]map[string]bool{}}
	for i := range out.Probes.Jobs {
		if j := &out.Probes.Jobs[i]; j.rule {
			host.jobs[j.Name] = j
			host.seen[j.Name] = map[string]bool{}
		}
	}
	return host
}

// logRuleChanges logs each target a rule makes now that it did not in
// before, and each it no longer makes. Called under mu.
func (a *Allocator) logRuleChanges(before, now *Inputs) {
	made := func(in *Inputs) map[string]string {
		out := map[string]string{}
		if in == nil || in.outcomes == nil {
			return out
		}
		for _, r := range in.outcomes.rules {
			for _, m := range r.Made {
				out[r.Name+"\x00"+m.Name] = m.Target
			}
		}
		return out
	}
	old, current := made(before), made(now)
	for _, id := range model.SortedKeys(current) {
		if _, had := old[id]; !had {
			rule, name, _ := strings.Cut(id, "\x00")
			a.logger.Info("discovery rule made a target", "rule", rule, "target", name, "address", fetch.RedactText(current[id]))
		}
	}
	for _, id := range model.SortedKeys(old) {
		if _, has := current[id]; !has {
			rule, name, _ := strings.Cut(id, "\x00")
			a.logger.Info("discovery rule no longer makes a target", "rule", rule, "target", name)
		}
	}
}

// writeRuleMetricsLocked writes the observers' endpoints by type and what
// each rule matched, made and left out, under a.mu.
func (a *Allocator) writeRuleMetricsLocked(b *strings.Builder, family func(name, kind, help string)) {
	in := a.inputs
	if in == nil || in.outcomes == nil {
		return
	}
	family("pue_allocator_observer_endpoints", "gauge", "Endpoints each observer last found, or this instance took from the leader's snapshot, by type.")
	for _, o := range model.SortedKeys(in.outcomes.endpoints) {
		for _, typ := range model.SortedKeys(in.outcomes.endpoints[o]) {
			fmt.Fprintf(b, "pue_allocator_observer_endpoints{observer=\"%s\",type=\"%s\"} %d\n", escape(o), typ, in.outcomes.endpoints[o][typ])
		}
	}
	family("pue_allocator_rule_endpoints_matched", "gauge", "Endpoints each discovery rule matched at the last expansion.")
	for _, r := range in.outcomes.rules {
		fmt.Fprintf(b, "pue_allocator_rule_endpoints_matched{rule=\"%s\"} %d\n", escape(r.Name), r.Matched)
	}
	family("pue_allocator_rule_targets", "gauge", "Targets each discovery rule made at the last expansion.")
	for _, r := range in.outcomes.rules {
		fmt.Fprintf(b, "pue_allocator_rule_targets{rule=\"%s\"} %d\n", escape(r.Name), len(r.Made))
	}
	family("pue_allocator_rule_endpoints_skipped", "gauge", "Endpoints each discovery rule matched but made no target of at the last expansion, by reason: unfilled, refused, over_bound, name_clash or exclusive.")
	for _, r := range in.outcomes.rules {
		for _, reason := range discovery.SkipReasons {
			fmt.Fprintf(b, "pue_allocator_rule_endpoints_skipped{reason=\"%s\",rule=\"%s\"} %d\n", reason, escape(r.Name), r.Skipped[reason])
		}
	}
	family("pue_allocator_rule_errors_total", "counter", "Endpoints each discovery rule's when or from_annotations failed on, over every expansion.")
	for _, r := range in.outcomes.rules {
		fmt.Fprintf(b, "pue_allocator_rule_errors_total{rule=\"%s\"} %d\n", escape(r.Name), a.ruleErrors[r.Name])
	}
}
