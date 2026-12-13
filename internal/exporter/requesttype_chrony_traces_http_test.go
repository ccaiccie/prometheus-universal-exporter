//go:build request_type_chrony && (!select_request_types || (request_type_http && (request_type_tcp || request_type_sshexec)))

package exporter

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// chronyTracedCollector is a chrony collector of tracking and sources.
const chronyTracedCollector = `collectors:
  - name: chrony
    request:
      type: chrony
      reports: [tracking, sources]
    transform:
      type: jq
    metrics:
      - name: chrony_tracking_stratum
        expression: .tracking.stratum
`

// A probe of a chrony collector whose trace is exported over OTLP, its
// stand-in chronyd slow enough that the probe lasts past the threshold, has a
// CLIENT span of each command it sent chronyd, TRACKING and N_SOURCES, each
// telling what chronyd answered: TRACKING the stratum and the system time's
// offset, N_SOURCES how many sources there are. A target named by a name
// has its lookup, connection.dns, under the first command's span.
func TestAChronyProbesCommandsAreExportedAsSpans(t *testing.T) {
	addr := chronyStandInTaking(t, 5*time.Millisecond)
	_, port, _ := net.SplitHostPort(addr)
	receiver := newLogReceiver(t)
	server := tracedServerOf(t, receiver, testutil.WriteIn(t, t.TempDir(), "config.yaml", chronyTracedCollector))
	if answer := probeOnce(t, server, "/probe?collector=chrony&target="+url.QueryEscape("localhost:"+port), nil); answer.Code != http.StatusOK {
		t.Fatalf("the probe is answered %d: %s", answer.Code, answer.Body)
	}
	exportTracesNow(server)
	spans := clientSpans(t, receiver)
	if len(spans) != 2 {
		t.Fatalf("%d CLIENT spans, want TRACKING's and N_SOURCES'", len(spans))
	}
	tracking, sources := spanAttributes(spans[0].otlpSpan), spanAttributes(spans[1].otlpSpan)
	if !strings.HasPrefix(spans[0].Name, "TRACKING") || tracking["chrony.stratum"] != "3" || tracking["chrony.system_time_seconds"] != "0.0009765625" || tracking["url.full"] != "chrony://localhost:"+port {
		t.Errorf("TRACKING's span %s: %v", spans[0].Name, tracking)
	}
	if !strings.HasPrefix(spans[1].Name, "N_SOURCES") || sources["chrony.sources"] != "0" {
		t.Errorf("N_SOURCES' span %s: %v", spans[1].Name, sources)
	}
	var lookups int
	for _, span := range receiver.spans(t) {
		if span.Name == "connection.dns" {
			lookups++
			if span.ParentSpanID != spans[0].SpanID {
				t.Errorf("the lookup is under %s, not TRACKING's span", span.ParentSpanID)
			}
		}
	}
	if lookups != 1 {
		t.Errorf("%d connection.dns spans, want the name's one lookup", lookups)
	}
}

// A debug run of a chrony collector shows each command it sent chronyd in
// the run's requests, the timeline's bars: its method, URL, what chronyd
// answered, and when it began and how long it took, the first with its
// name's lookup as a phase.
func TestADebugRunOfAChronyCollectorShowsEachCommandInItsTimeline(t *testing.T) {
	addr := chronyStandIn(t)
	_, port, _ := net.SplitHostPort(addr)
	cfg, err := config.Load(testutil.WriteIn(t, t.TempDir(), "config.yaml", chronyTracedCollector))
	if err != nil {
		t.Fatal(err)
	}
	server := debugPageServer(t, cfg)
	server.SetDebug(DebugFull)
	answer := postRun(t, server, map[string]any{"configured": "chrony", "target": "localhost:" + port}, http.StatusOK)
	if !answer.OK || len(answer.Requests) != 2 {
		t.Fatalf("the run: ok %v, requests %+v, error %s", answer.OK, answer.Requests, answer.Error)
	}
	url := "chrony://localhost:" + port
	for i, want := range []struct{ method, outcome string }{{"TRACKING", "stratum 3, system time 0.0009765625s, normal"}, {"N_SOURCES", "0 sources"}} {
		r := answer.Requests[i]
		if r.Method != want.method || r.URL != url || r.Outcome != want.outcome || r.Failed || r.StartMS == nil || r.DurationMS == nil {
			t.Errorf("request %d: %+v", i, r)
		}
	}
	if first := answer.Requests[0]; len(first.Phases) != 1 || first.Phases[0].Name != "connection.dns" {
		t.Errorf("the first command's phases are %+v, want its name's lookup", first.Phases)
	}
	if second := answer.Requests[1]; *second.StartMS < *answer.Requests[0].StartMS {
		t.Errorf("N_SOURCES began at %vms, before TRACKING at %vms", *second.StartMS, *answer.Requests[0].StartMS)
	}
}

// A static target of a chrony collector with export_via_otlp is scraped,
// its series exported over OTLP, and its scrape's trace with its commands'
// CLIENT spans.
func TestAChronyStaticTargetIsScrapedAndExportedOverOTLP(t *testing.T) {
	addr := chronyStandInTaking(t, 5*time.Millisecond)
	receiver := newLogReceiver(t)
	file := &model.StaticTargetFile{Interval: model.Duration(time.Minute), Targets: []model.StaticTarget{{Name: "node1", Collector: "chrony", Target: addr, ExportViaOTLP: true}}}
	server := tracesServer(t, receiver, time.Millisecond, func(c *model.Config) {
		loaded, err := config.Load(testutil.WriteIn(t, t.TempDir(), "config.yaml", chronyTracedCollector))
		if err != nil {
			t.Fatal(err)
		}
		c.Collectors = loaded.Collectors
	}, file)
	server.scrapeStaticTargets(context.Background(), 0)
	server.exportOTLP(context.Background(), time.Minute)
	exportTracesNow(server)
	var methods []string
	for _, span := range clientSpans(t, receiver) {
		methods = append(methods, strings.Fields(span.Name)[0])
	}
	if strings.Join(methods, " ") != "TRACKING N_SOURCES" {
		t.Errorf("the scrape's CLIENT spans are %v", methods)
	}
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	exported := false
	for i, path := range receiver.paths {
		if path == "/v1/metrics" && strings.Contains(string(receiver.bodies[i]), "chrony_tracking_stratum") {
			exported = true
		}
	}
	if !exported {
		t.Errorf("no export of chrony_tracking_stratum among %v", receiver.paths)
	}
}
