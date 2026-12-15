package exporter

import (
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
)

// The phases of a connection a request type other than http made for its
// request are spans of their own names, connection.dns, connection.connect
// and connection.tls, directly under the request's span; an http request's
// are http.<phase>, under its http.first_byte.
func TestAConnectionsPhasesAreSpansUnderItsRequest(t *testing.T) {
	start := time.Now()
	phases := []fetch.TracedPhase{
		{Name: "connection.dns", Start: start, End: start.Add(time.Millisecond)},
		{Name: "connection.connect", Start: start.Add(time.Millisecond), End: start.Add(2 * time.Millisecond)},
		{Name: "connection.tls", Start: start.Add(2 * time.Millisecond), End: start.Add(3 * time.Millisecond)},
	}
	spans := phaseSpans("trace", "", "parent", phases)
	if len(spans) != 3 {
		t.Fatalf("spans %+v", spans)
	}
	for i, span := range spans {
		if span.Name != phases[i].Name || span.ParentSpanID != "parent" || span.Kind != otlpSpanKindInternal {
			t.Errorf("span %d: %+v", i, span)
		}
	}
	http := phaseSpans("trace", "", "parent", []fetch.TracedPhase{{Name: "first_byte", Start: start, End: start.Add(time.Second)}, {Name: "connect", Start: start, End: start.Add(time.Millisecond)}})
	if len(http) != 2 || http[0].Name != "http.first_byte" || http[1].Name != "http.connect" || http[1].ParentSpanID != http[0].SpanID {
		t.Errorf("an http request's: %+v", http)
	}
}

// A call of an RPC's span is named after its service and method, as
// OpenTelemetry's conventions for RPCs have it; any other request's after
// its method.
func TestARPCCallsSpanIsNamedAfterItsServiceAndMethod(t *testing.T) {
	call := fetch.TracedRequest{Method: "POST", URL: "grpc://h:50051/acme.Q/Get", Facts: fetch.RPCFacts("grpc", "acme.Q", "Get")}
	if got := requestSpanName(call); got != "acme.Q/Get" {
		t.Errorf("name %q", got)
	}
	if got := requestSpanName(fetch.TracedRequest{Method: "GET", URL: "http://h/"}); got != "GET" {
		t.Errorf("name %q", got)
	}
}

// An s3:// URL's host is a bucket and a file:// one has none, so neither
// tells server.address.
func TestAReadOfAFileOrAnObjectTellsNoServer(t *testing.T) {
	for _, u := range []string{"s3://bucket/key", "file:///etc/x"} {
		for _, a := range requestAttributes(fetch.TracedRequest{Method: "READ", URL: u}, 0) {
			if a.Key == "server.address" || a.Key == "server.port" {
				t.Errorf("%s tells %s", u, a.Key)
			}
		}
	}
	found := false
	for _, a := range requestAttributes(fetch.TracedRequest{Method: "GET", URL: "grpc://h:50051/x"}, 0) {
		found = found || a.Key == "server.address"
	}
	if !found {
		t.Error("a grpc call tells no server.address")
	}
}
