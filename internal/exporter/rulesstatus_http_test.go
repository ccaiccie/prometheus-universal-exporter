//go:build discovery_rules && (!select_request_types || request_type_http)

package exporter

import (
	"net/http"
	"strings"
	"testing"
)

// The status page lists the static target file's observers and rules, in
// its JSON too, and ?rule=&endpoint= explains a rule's match as text.
func TestTheStatusPageListsAndExplainsTheRules(t *testing.T) {
	server := staticServerFromFiles(t, t.TempDir(), `collectors:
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
	page := statusJSON(t, server, "/static-targets/status")
	if len(page.Observers) != 1 || page.Observers[0].Name != "nodes" || page.Observers[0].Answered || len(page.Rules) != 1 || page.Rules[0].Name != "node" {
		t.Fatalf("observers %+v, rules %+v", page.Observers, page.Rules)
	}
	requireContains(t, getPage(t, server, "/static-targets/status"), `<h2 id="rules">Discovery rules</h2>`)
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
