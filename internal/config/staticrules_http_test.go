//go:build discovery_rules && (!select_request_types || request_type_http)

package config

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// ruleTargets is a static target file of one written target, a dns_sd
// observer asking server, and a rule of it.
func ruleTargets(server string) string {
	return `interval: 1m
targets:
  - name: ta
    collector: a
    target: http://a.invalid
observers:
  - name: nodes
    dns_sd:
      names: [_metrics._tcp.nodes.test]
      server: ` + server + `
      refresh_interval: 1s
discovered_targets:
  - name: node
    observers: [nodes]
    match: {dns.srv_port: "~91.."}
    collector: a
    target_template: "http://{{endpoint.address}}/metrics"
    labels:
      service: "{{endpoint.dns.name}}"
    shard_key: endpoint
    weight_template: "{{endpoint.port}}"
`
}

// The exporter asks its dns_sd observers and puts the targets its rules
// make in force beside the file's own, as an inline entry's are; it counts
// each observer's asks and each rule's endpoints, and explains a rule.
func TestTheExporterEvaluatesItsRules(t *testing.T) {
	stub := testutil.NewDNSStub(t,
		testutil.DNSSRV("_metrics._tcp.nodes.test", 0, 0, 9100, "node-a.test"),
		testutil.DNSSRV("_metrics._tcp.nodes.test", 0, 0, 8080, "node-b.test"),
	)
	p := newPair(t, oneCollector, ruleTargets(stub.Addr))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.manager.DiscoveryLoop(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	want := []string{"ta http://a.invalid", "node_node_2Da_test_3A9100 http://node-a.test:9100/metrics"}
	deadline := time.Now().Add(10 * time.Second)
	for !slices.Equal(targetNames(p.manager.StaticTargetFile()), want) {
		if time.Now().After(deadline) {
			t.Fatalf("targets %q, want %q", targetNames(p.manager.StaticTargetFile()), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
	made := p.manager.StaticTargetFile().Targets[1]
	if made.Labels["service"] != "_metrics._tcp.nodes.test" || made.ShardKey != "" {
		t.Errorf("the target is %+v", made)
	}
	text := metricsText(p.manager.DiscoveryMetrics())
	for _, line := range []string{
		`http_exporter_observer_endpoints{observer="nodes",type="dns"} 2`,
		`http_exporter_observer_refreshes_total{observer="nodes",result="success"}`,
		`http_exporter_rule_endpoints_matched{rule="node"} 1`,
		`http_exporter_rule_targets{rule="node"} 1`,
		`http_exporter_rule_endpoints_skipped{reason="unfilled",rule="node"} 0`,
		`http_exporter_rule_errors_total{rule="node"} 0`,
	} {
		if !strings.Contains(text, line) {
			t.Errorf("no %s in\n%s", line, text)
		}
	}
	if strings.Contains(text, `entry=""`) {
		t.Errorf("an observer is counted as an entry's source:\n%s", text)
	}
	observers, _ := p.manager.DiscoveryStatus()
	rules := p.manager.RulesStatus()
	if len(observers) != 1 || observers[0].Found != 2 || observers[0].Kind != "observer" || len(rules) != 1 || rules[0].Matched != 1 || rules[0].Targets != 1 || rules[0].File != "static" {
		t.Errorf("status %+v %+v", observers, rules)
	}
	lines, ok := p.manager.ExplainRule("node", "node-b.test:8080")
	if !ok || !strings.Contains(strings.Join(lines, "\n"), `its dns.srv_port is "8080"`) {
		t.Errorf("explained %v", lines)
	}
	lines, _ = p.manager.ExplainRule("node", "node-a.test:9100")
	if !strings.Contains(strings.Join(lines, "\n"), "makes the target node_node_2Da_test_3A9100") {
		t.Errorf("explained %v", lines)
	}
	if _, ok := p.manager.ExplainRule("nope", "x"); ok {
		t.Error("an unknown rule is explained")
	}
}

// The exporter takes dns_sd, file_sd and http_sd observers, refuses a
// kubernetes one, a rule of from_annotations, an observer no rule names
// and a rule naming no observer, and checks each rule's sample target against the
// configuration.
func TestTheExporterChecksItsRules(t *testing.T) {
	base := ruleTargets("127.0.0.1:53")
	for text, want := range map[string]string{
		strings.Replace(base, "    dns_sd:\n", "    kubernetes: {role: pod}\n    dns_sd:\n", 1):                                              "a kubernetes observer, whose roles and from_annotations rules the target allocator",
		strings.Replace(base, "    match: {dns.srv_port: \"~91..\"}\n", "    from_annotations: {prefix: a.example/, collectors: [a]}\n", 1):  "from_annotations is the allocator's",
		strings.Replace(base, "observers: [nodes]", "observers: [other]", 1):                                                                 `observers names "other"`,
		strings.Replace(base, "  - name: nodes\n", "  - name: spare\n    dns_sd: {names: [a.test], type: A, port: 1}\n  - name: nodes\n", 1): `observer "spare" is named by no rule`,
		strings.Replace(base, "    match:", "    max_endpoints: 1\n    match:", 1):                                                           "max_endpoints",
		strings.Replace(base, "    dns_sd:\n", "    bogus: 1\n    dns_sd:\n", 1):                                                             "line 8: an observer has no key bogus",
		strings.Replace(base, "      refresh_interval: 1s\n", "      ports: 1\n", 1):                                                         "line 11: dns_sd has no key ports",
		strings.Replace(base, "target_template: \"http://", "target_template: \"ftp://", 1):                                                  "made of a sample endpoint",
		base + "  - name: node_x\n    collector: a\n    discovery: [{dns_sd: {names: [b.test], type: A, port: 1}}]\n":                        `begins with entry "node"'s name`,
	} {
		f, err := LoadStaticTargets(testutil.WriteFile(t, "targets.yaml", text))
		if err == nil {
			err = ValidateStaticTargetsAgainst(f, loadText(t, oneCollector))
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	f, err := LoadStaticTargets(testutil.WriteFile(t, "targets.yaml", base))
	if err != nil || f.Rules == nil || len(f.Observers) != 1 {
		t.Fatalf("%v %+v", err, f)
	}
	// An observer that sets no refresh_interval is asked every 10s, so a
	// new endpoint makes its target within it.
	f, err = LoadStaticTargets(testutil.WriteFile(t, "targets.yaml", strings.Replace(base, "      refresh_interval: 1s\n", "", 1)))
	if err != nil || time.Duration(f.Observers[0].DNSSD.RefreshInterval) != 10*time.Second {
		t.Errorf("%v: asked every %s", err, time.Duration(f.Observers[0].DNSSD.RefreshInterval))
	}
}

// A reload's rules are noted, in the status and the self-metrics, once its
// file is in force: a file the reload refuses leaves the rules in force as
// they were.
func TestARefusedReloadLeavesTheRulesStatus(t *testing.T) {
	p := newPair(t, oneCollector, ruleTargets("127.0.0.1:1"))
	ruleNames := func() []string {
		var out []string
		for _, r := range p.manager.RulesStatus() {
			out = append(out, r.Name)
		}
		return out
	}
	renamed := strings.Replace(ruleTargets("127.0.0.1:1"), "  - name: node\n", "  - name: renamed\n", 1)
	p.write(t, p.targetsAt, renamed)
	if err := p.manager.Reload(ReloadTriggerSignal); err != nil {
		t.Fatal(err)
	}
	if got := ruleNames(); !slices.Equal(got, []string{"renamed"}) {
		t.Fatalf("after the reload, rules %v", got)
	}
	p.write(t, p.targetsAt, strings.Replace(strings.Replace(renamed, "  - name: renamed\n", "  - name: refused\n", 1), "collector: a\n    target_template", "collector: nope\n    target_template", 1))
	if err := p.manager.Reload(ReloadTriggerSignal); err == nil {
		t.Fatal("a rule of no collector was taken")
	}
	if got := ruleNames(); !slices.Equal(got, []string{"renamed"}) {
		t.Errorf("after a refused reload, rules %v", got)
	}
	if text := metricsText(p.manager.DiscoveryMetrics()); strings.Contains(text, `rule="refused"`) {
		t.Errorf("the refused file's rule is in the self-metrics:\n%s", text)
	}
}

// What a rule left out of the targets in force is listed, a sentence a
// reason, and a target a rule made is the rule's.
func TestTheRulesLeftOutIsListed(t *testing.T) {
	stub := testutil.NewDNSStub(t,
		testutil.DNSSRV("_metrics._tcp.nodes.test", 0, 0, 9100, "node-a.test"),
		testutil.DNSSRV("_metrics._tcp.nodes.test", 0, 0, 9101, "node-b.test"),
	)
	p := newPair(t, oneCollector, strings.Replace(ruleTargets(stub.Addr), "    collector: a\n    target_template", "    max_targets: 1\n    collector: a\n    target_template", 1))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.manager.DiscoveryLoop(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	testutil.WaitFor(t, "the rule to leave one endpoint out", func() bool {
		_, left := p.manager.DiscoveryStatus()
		return len(left) == 1 && strings.Contains(left[0], `rule "node": 1 endpoint it matched made no target (over_bound)`)
	})
	origins := TargetOrigins(p.manager.StaticTargetFile())
	if o := origins["node_node_2Da_test_3A9100"]; o.Kind != OriginRule || o.Name != "node" || len(origins) != 1 {
		t.Errorf("origins %v", origins)
	}
}

// An endpoint an exclusive rule took from a later one is not left out: the
// file asks for it. The later rule counts it among its skips, and nothing
// is listed or warned of.
func TestAnEndpointAnExclusiveRuleTookIsNotLeftOut(t *testing.T) {
	stub := testutil.NewDNSStub(t,
		testutil.DNSSRV("_metrics._tcp.nodes.test", 0, 0, 9100, "node-a.test"),
		testutil.DNSSRV("_metrics._tcp.nodes.test", 0, 0, 9101, "node-b.test"),
	)
	text := strings.Replace(ruleTargets(stub.Addr), "    collector: a\n    target_template", "    exclusive: true\n    collector: a\n    target_template", 1) + `  - name: every
    observers: [nodes]
    when: 'true'
    collector: a
    target_template: "http://{{endpoint.address}}/all"
`
	p := newPair(t, oneCollector, text)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.manager.DiscoveryLoop(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	testutil.WaitFor(t, "the rule every to count what node took", func() bool {
		for _, r := range p.manager.RulesStatus() {
			if r.Name == "every" && r.Skipped["exclusive"] == 2 {
				return true
			}
		}
		return false
	})
	if _, left := p.manager.DiscoveryStatus(); len(left) != 0 {
		t.Errorf("left out: %q", left)
	}
}

// A file_sd observer is read as a dns_sd one is: its files, named relative
// to the static target file, are its endpoints, which a rule of a file_sd
// observer matches.
func TestTheExporterTakesAFileSDObserver(t *testing.T) {
	text := `interval: 1m
observers:
  - name: nodes
    file_sd:
      files: [sd/*.json]
discovered_targets:
  - name: node
    observers: [nodes]
    match: {type: group}
    collector: a
    target_template: "http://{{endpoint.address}}/metrics"
`
	path := testutil.WriteFile(t, "targets.yaml", text)
	f, err := LoadStaticTargets(path)
	if err != nil {
		t.Fatal(err)
	}
	if o := f.Observers[0]; o.FileSD == nil || o.FileSD.Files[0] != filepath.Join(filepath.Dir(path), "sd/*.json") || o.FileSD.RefreshInterval == 0 {
		t.Errorf("observer %+v", o)
	}
}
