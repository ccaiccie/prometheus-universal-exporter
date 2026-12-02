//go:build discovery_rules && (!select_request_types || request_type_http)

package exporter

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// rulesServer is an exporter whose static target file has a dns_sd observer
// and a rule of it.
func rulesServer(t *testing.T) *Server {
	t.Helper()
	return staticServerFromFiles(t, t.TempDir(), `collectors:
  - name: text
    request: {type: http}
    transform: {type: regex}
    metrics: [{name: demo_value, expression: 'value=(\d+)'}]
`, `interval: 1m
observers:
  - name: nodes
    dns_sd: {names: [_metrics._tcp.nodes.test], server: "127.0.0.1:1"}
discovered_targets:
  - name: node
    observers: [nodes]
    match: {type: dns}
    collector: text
    target_template: "http://{{endpoint.address}}"
`)
}

// The status page lists the static target file's observers and rules, in
// its JSON too, and ?rule=&endpoint= explains a rule's match as JSON.
func TestTheStatusPageListsAndExplainsTheRules(t *testing.T) {
	server := rulesServer(t)
	page := statusJSON(t, server, "/static-targets/status")
	if s := page.DiscoverySources; len(s) != 1 || s[0].Name != "nodes" || s[0].Entry != "" || s[0].Answered || !slices.Equal(s[0].ReadBy, []string{"node"}) ||
		len(page.Rules) != 1 || page.Rules[0].Name != "node" || !slices.Equal(page.Rules[0].Observers, []string{"nodes"}) {
		t.Fatalf("sources %+v, rules %+v", page.DiscoverySources, page.Rules)
	}
	requireContains(t, getPage(t, server, "/static-targets/status"), `<h2 id="rules">Discovery rules</h2>`,
		`<tr id="observer-nodes">`, `endpoints, read by <a href="#rule-node">node</a>`, `<tr id="rule-node">`, `<a href="#observer-nodes">nodes</a>`,
		`<form class="explain" method="get" action="">`, `<option>node</option>`, "next ask due now")
	response := getPath(server, http.MethodGet, "/static-targets/status?rule=node&endpoint=a.test:1")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "none of the rule's observers has an endpoint") || response.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Errorf("%d %s", response.Code, response.Body)
	}
	for query, code := range map[string]int{"rule=nope&endpoint=x": http.StatusNotFound, "rule=node": http.StatusBadRequest} {
		if got := getPath(server, http.MethodGet, "/static-targets/status?"+query).Code; got != code {
			t.Errorf("%s: %d, want %d", query, got, code)
		}
	}
}

// The debug page offers the rules, and explains the match a form asks for;
// a page without rules has no such form.
func TestTheDebugPageExplainsARule(t *testing.T) {
	server := rulesServer(t)
	server.SetDebug(DebugFull)
	requireContains(t, getPage(t, server, "/debug"), `id="rules-panel"`, `<option>node</option>`)
	requireContains(t, getPage(t, server, "/debug?rule=node&endpoint=a.test:1"), `id="rule-explanation"`, "none of the rule&#39;s observers has an endpoint of the key")
	requireContains(t, getPage(t, server, "/debug?rule=nope&endpoint=a.test:1"), `id="rule-unknown"`)
}

// The landing page sums up a file's rules, and links them on the status
// page; a target a rule made is marked as the rule's there.
func TestTheLandingPageSumsUpTheRules(t *testing.T) {
	requireContains(t, getPage(t, rulesServer(t), "/"), "<h2>Discovery</h2>",
		"1 discovery rule reads the endpoints of 1 observer, which make 0 of the static targets. 1 not answered yet.",
		`<a href="static-targets/status#rules">See each rule</a>.`)
}
