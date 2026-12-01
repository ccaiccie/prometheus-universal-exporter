// Package rules is the discovery rules: observers that find endpoints, and
// rules that make targets of them, in the exporter's static target file
// and the allocator's static target and probe targets files. It is opt-in:
// a build with the discovery_rules tag imports it (internal/config/discoveryrules.go), which
// registers it as discovery.Rules. See docs/DISCOVERY-RULES.md.
package rules

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"gopkg.in/yaml.v3"
)

// Engine is the discovery rules, as discovery.Rules holds them.
type Engine struct{}

// Register makes the rules discovery.Rules.
func Register() { discovery.Rules = Engine{} }

// Roles are the kubernetes roles an observer may take.
func (Engine) Roles() []string { return slices.Clone(Roles) }

// ReadRules reads and checks rule entries. Each is checked as its targets
// will be: a target made of a sample endpoint of each type its observers
// find, as o.Check checks it.
func (Engine) ReadRules(entries []*yaml.Node, o discovery.RuleOptions) (discovery.RuleSet, error) {
	set := &ruleSet{opts: o}
	what := "discovered_targets rule"
	if o.Probe {
		what = "probe job"
	}
	for i, node := range entries {
		r, err := readRule(node, &o)
		if err != nil {
			return nil, fmt.Errorf("%s %d: %w", what, i, err)
		}
		if slices.ContainsFunc(set.rules, func(other *rule) bool { return other.name == r.name }) {
			return nil, fmt.Errorf("%s %q is defined twice; give each its own name", what, r.name)
		}
		if err := checkSamples(r, &o); err != nil {
			return nil, fmt.Errorf("%s %q: %w", what, r.name, err)
		}
		set.rules = append(set.rules, r)
	}
	return set, nil
}

// checkSamples checks the targets the rule makes of a sample endpoint of
// each shape it can see. A shape whose sample leaves a placeholder unfilled
// is one the rule makes no target of, and is not checked.
func checkSamples(r *rule, o *discovery.RuleOptions) error {
	if o.Check == nil {
		return nil
	}
	var seen []string
	for _, s := range r.shapes {
		id := s.kind + "/" + s.role + "/" + s.typ
		if slices.Contains(seen, id) {
			continue
		}
		seen = append(seen, id)
		samples := []*discovery.Endpoint{sampleEndpoint(s)}
		if r.annotations != nil {
			samples = samples[:0]
			for _, c := range r.annotations.Collectors {
				e := sampleEndpoint(s)
				asked := map[string]string{r.annotations.Prefix + "scrape": "true", r.annotations.Prefix + "collector": c, r.annotations.Prefix + "port": "9100"}
				if s.typ == TypePod {
					e.Maps["pod.annotations"] = asked
					e.Maps["pod.ports"] = map[string]string{"9100": "9100"}
				} else {
					e.Maps["service.annotations"] = asked
				}
				samples = append(samples, e)
			}
		}
		for _, e := range samples {
			m, err := r.fill(e, "sample", o.Probe, o.Collector, lookupSample)
			if errors.Is(err, errUnfilled) {
				continue
			}
			if err == nil {
				err = o.Check(m)
			}
			if err != nil {
				return fmt.Errorf("checked with a sample endpoint of type %s, its target %q: %w", s.typ, sampleTarget(m), err)
			}
		}
	}
	return nil
}

func sampleTarget(m *discovery.Made) string {
	if m == nil {
		return ""
	}
	return m.Target
}

// Endpoints are the endpoints of what a dns_sd, file_sd or http_sd observer
// found, sorted by key. A DNS record's endpoint has its name, and an SRV
// record's target and port; a target group's has the group's labels, their
// __meta_ ones too. Each is keyed by its address, and one address is taken
// once.
func (Engine) Endpoints(observer, kind string, found []discovery.Target) []discovery.Endpoint {
	var out []discovery.Endpoint
	seen := map[string]bool{}
	for _, t := range found {
		if seen[t.Address] {
			continue
		}
		seen[t.Address] = true
		e := discovery.Endpoint{Key: t.Address, Observer: observer, Fields: map[string]string{"address": t.Address}}
		if host, port, err := net.SplitHostPort(t.Address); err == nil {
			e.Fields["host"] = host
			if _, err := strconv.Atoi(port); err == nil {
				e.Fields["port"] = port
			}
		} else {
			e.Fields["host"] = t.Address
		}
		if kind == discovery.KindDNSSD {
			e.Type = TypeDNS
			for field, label := range map[string]string{"dns.name": discovery.DNSNameLabel, "dns.srv_target": discovery.DNSSRVTargetLabel, "dns.srv_port": discovery.DNSSRVPortLabel} {
				if v := t.Labels[label]; v != "" {
					e.Fields[field] = v
				}
			}
		} else {
			e.Type = TypeGroup
			if len(t.Labels) > 0 {
				e.Maps = map[string]map[string]string{"labels": t.Labels}
			}
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b discovery.Endpoint) int { return strings.Compare(a.Key, b.Key) })
	return out
}
