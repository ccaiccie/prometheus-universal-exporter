//go:build request_type_gnmi && (!select_request_types || (request_type_http && (request_type_tcp || request_type_sshexec)))

package exporter

import (
	"context"
	"google.golang.org/grpc/metadata"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// gnmiTracedCollector is a gnmi collector of the interfaces' counters, with
// an account whose password is in passwordFile, over TLS trusting caFile
// when it is set.
func gnmiTracedCollector(passwordFile, caFile string) string {
	// Over plaintext the account is sent only with allow_plaintext.
	tls := "      allow_plaintext: true\n"
	if caFile != "" {
		tls = "      tls: {ca_file: " + caFile + "}\n"
	}
	return `collectors:
  - name: router
    request:
      type: gnmi
      paths: [/interfaces]
      username: monitor
      password_file: ` + passwordFile + "\n" + tls + `    transform:
      type: jq
    metrics:
      - name: interface_in_octets_total
        type: counter
        items: '.updates[] | select(.name == "in-octets")'
        expression: .value
        labels:
          - name: interface
            expression: .keys.name
`
}

// gnmiPassword is the account's password, which no span may carry.
const gnmiPassword = "s3cret-gnmi-password"

// A probe of a gnmi collector whose trace is exported over OTLP has one
// CLIENT span, its Get, GET grpcs://host:port/gnmi.gNMI/Get, telling the
// status code and how many notifications and updates the answer held, with
// the connection's phases, connection.connect and connection.tls, as spans
// under it; no span carries the password. Under otlp.traces.propagate the
// Get carries the probe's trace to the device as the metadata traceparent.
func TestAGNMIProbesGetIsExportedAsASpan(t *testing.T) {
	device := startGNMIDevice(t, gnmiDeviceOptions{hold: 5 * time.Millisecond, secure: true})
	dir := t.TempDir()
	passwordFile := testutil.WriteIn(t, dir, "password", gnmiPassword+"\n")
	receiver := newLogReceiver(t)
	path := testutil.WriteIn(t, dir, "config.yaml", gnmiTracedCollector(passwordFile, device.caFile))
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.OTLP = otlpConfig(receiver.server.URL + "/v1/metrics")
	cfg.OTLP.Compression = model.OTLPCompressionNone
	cfg.OTLP.Traces = model.OTLPTracesConfig{Enabled: true, Threshold: model.Duration(time.Millisecond), Propagate: true}
	if err := config.Validate(cfg); err != nil {
		t.Fatal(err)
	}
	server := NewServer(config.NewManager(cfg, path, testutil.QuietLogger(t)), "python3", testutil.QuietLogger(t))
	if answer := probeOnce(t, server, "/probe?collector=router&target="+url.QueryEscape(device.addr), nil); answer.Code != http.StatusOK {
		t.Fatalf("the probe is answered %d: %s", answer.Code, answer.Body)
	}
	exportTracesNow(server)
	spans := clientSpans(t, receiver)
	if len(spans) != 1 {
		t.Fatalf("%d CLIENT spans, want the Get's one", len(spans))
	}
	get := spans[0]
	attrs := spanAttributes(get.otlpSpan)
	if get.Name != "gnmi.gNMI/Get" || attrs["rpc.service"] != "gnmi.gNMI" || attrs["url.full"] != "grpcs://"+device.addr+"/gnmi.gNMI/Get" || attrs["rpc.grpc.status_code"] != "0" ||
		attrs["gnmi.notifications"] != "1" || attrs["gnmi.updates"] != "4" || get.Status != nil {
		t.Errorf("the Get's span %s: %v %+v", get.Name, attrs, get.Status)
	}
	phases := map[string]bool{}
	for _, span := range receiver.spans(t) {
		if span.ParentSpanID == get.SpanID && strings.HasPrefix(span.Name, "connection.") {
			phases[span.Name] = true
		}
	}
	if !phases["connection.connect"] || !phases["connection.tls"] {
		t.Errorf("the phases under the Get are %v, want connection.connect and connection.tls", phases)
	}
	for _, text := range spanTexts(receiver.spans(t)) {
		if strings.Contains(text, gnmiPassword) {
			t.Errorf("a span carries the password: %q", text)
		}
	}
	md := device.lastMetadata()
	if parents := md.Get("traceparent"); len(parents) != 1 || !strings.Contains(parents[0], get.TraceID) {
		t.Errorf("the device was sent the traceparent %v, want the probe's trace %s", parents, get.TraceID)
	}
	if got := md.Get("password"); len(got) != 1 || got[0] != gnmiPassword || md.Get("username")[0] != "monitor" {
		t.Errorf("the device was sent the account %v", md)
	}
}

// A debug run of a gnmi collector shows its Get in the run's requests, the
// timeline's bars: GET and the URL, what the device answered, when it began
// and how long it took, and the connection's phases as its own; its headers
// name the paths and the account, and never the password.
func TestADebugRunOfAGNMICollectorShowsTheGetInItsTimeline(t *testing.T) {
	device := startGNMIDevice(t, gnmiDeviceOptions{secure: true})
	dir := t.TempDir()
	cfg, err := config.Load(testutil.WriteIn(t, dir, "config.yaml", gnmiTracedCollector(testutil.WriteIn(t, dir, "password", gnmiPassword+"\n"), device.caFile)))
	if err != nil {
		t.Fatal(err)
	}
	server := debugPageServer(t, cfg)
	server.SetDebug(DebugFull)
	answer := postRun(t, server, map[string]any{"configured": "router", "target": device.addr}, http.StatusOK)
	if !answer.OK || len(answer.Requests) != 1 {
		t.Fatalf("the run: ok %v, requests %+v, error %s", answer.OK, answer.Requests, answer.Error)
	}
	r := answer.Requests[0]
	if r.Method != http.MethodGet || r.URL != "grpcs://"+device.addr+"/gnmi.gNMI/Get" || r.Outcome != "grpc OK, 1 notifications, 4 updates" || r.Failed || r.StartMS == nil || r.DurationMS == nil {
		t.Errorf("the Get: %+v", r)
	}
	var phases []string
	for _, phase := range r.Phases {
		phases = append(phases, phase.Name)
		if phase.StartMS < *r.StartMS || phase.EndMS > *r.StartMS+*r.DurationMS {
			t.Errorf("the phase %s runs from %vms to %vms, outside the Get's %vms and %vms", phase.Name, phase.StartMS, phase.EndMS, *r.StartMS, *r.DurationMS)
		}
	}
	if strings.Join(phases, ",") != "connection.connect,connection.tls" {
		t.Errorf("the Get's phases are %v, want the connection's and its handshake", phases)
	}
	headers := strings.Join(r.Headers, "\n")
	if !strings.Contains(headers, "/interfaces") || !strings.Contains(headers, "monitor") {
		t.Errorf("the Get's headers are %q, want its paths and its account", headers)
	}
	if strings.Contains(headers, gnmiPassword) || strings.Contains(answer.Report, gnmiPassword) {
		t.Error("the run shows the password")
	}
	if !strings.Contains(answer.Series, `interface_in_octets_total{interface="eth0"} 1000`) {
		t.Errorf("the run's series are %s", answer.Series)
	}
}

// A static target of a gnmi collector with export_via_otlp is scraped, its
// series exported over OTLP, and its scrape's trace with its Get's CLIENT
// span.
func TestAGNMIStaticTargetIsScrapedAndExportedOverOTLP(t *testing.T) {
	device := startGNMIDevice(t, gnmiDeviceOptions{hold: 5 * time.Millisecond})
	dir := t.TempDir()
	passwordFile := testutil.WriteIn(t, dir, "password", gnmiPassword+"\n")
	receiver := newLogReceiver(t)
	file := &model.StaticTargetFile{Interval: model.Duration(time.Minute), Targets: []model.StaticTarget{{Name: "router1", Collector: "router", Target: device.addr, ExportViaOTLP: true}}}
	server := tracesServer(t, receiver, time.Millisecond, func(c *model.Config) {
		loaded, err := config.Load(testutil.WriteIn(t, dir, "config.yaml", gnmiTracedCollector(passwordFile, "")))
		if err != nil {
			t.Fatal(err)
		}
		c.Collectors = loaded.Collectors
	}, file)
	server.scrapeStaticTargets(context.Background(), 0)
	server.exportOTLP(context.Background(), time.Minute)
	exportTracesNow(server)
	spans := clientSpans(t, receiver)
	if len(spans) != 1 || spanAttributes(spans[0].otlpSpan)["url.full"] != "grpc://"+device.addr+"/gnmi.gNMI/Get" {
		t.Errorf("the scrape's CLIENT spans are %+v", spans)
	}
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	exported := false
	for i, path := range receiver.paths {
		if path == "/v1/metrics" && strings.Contains(string(receiver.bodies[i]), "interface_in_octets_total") {
			exported = true
		}
	}
	if !exported {
		t.Errorf("no export of interface_in_octets_total among %v", receiver.paths)
	}
}

// lastMetadata is the metadata of the last Get the device was sent.
func (d *gnmiStandIn) lastMetadata() metadata.MD {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.md
}
