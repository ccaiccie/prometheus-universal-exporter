//go:build request_type_gnmi

package exporter

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/grpctest"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/encoding/protowire"
)

// gnmiBytesCodec passes a stand-in device's messages as bytes.
type gnmiBytesCodec struct{}

func (gnmiBytesCodec) Name() string { return "proto" }

func (gnmiBytesCodec) Marshal(v any) (mem.BufferSlice, error) {
	return mem.BufferSlice{mem.SliceBuffer(*v.(*[]byte))}, nil
}

func (gnmiBytesCodec) Unmarshal(data mem.BufferSlice, v any) error {
	*v.(*[]byte) = data.Materialize()
	return nil
}

// gnmiDevice is a stand-in gNMI device answering every Get with the
// counters of two interfaces as a json_ietf value of /interfaces.
func gnmiDevice(t *testing.T) string {
	t.Helper()
	return startGNMIDevice(t, gnmiDeviceOptions{}).addr
}

// gnmiDeviceOptions say how a stand-in device answers: after hold, over
// TLS when secure.
type gnmiDeviceOptions struct {
	hold   time.Duration
	secure bool
}

// gnmiStandIn is a started stand-in device: its address, the certificate
// it presents over TLS, and the metadata of the last Get it was sent.
type gnmiStandIn struct {
	addr, caFile string
	mu           sync.Mutex
	md           metadata.MD
}

func startGNMIDevice(t *testing.T, o gnmiDeviceOptions) *gnmiStandIn {
	t.Helper()
	field := func(num protowire.Number, data []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, num, protowire.BytesType), data)
	}
	blob := `{"openconfig-interfaces:interface": [
	  {"name": "eth0", "state": {"counters": {"in-octets": "1000", "out-octets": "2000"}}},
	  {"name": "eth1", "state": {"counters": {"in-octets": "30", "out-octets": "40"}}}]}`
	path := field(3, field(1, []byte("interfaces")))
	update := append(field(1, path), field(3, field(11, []byte(blob)))...)
	notification := append(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 1700000000000000000), field(4, update)...)
	answer := field(1, notification)
	d := &gnmiStandIn{}
	options := []grpc.ServerOption{grpc.ForceServerCodecV2(gnmiBytesCodec{}), grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		var request []byte
		if err := stream.RecvMsg(&request); err != nil {
			return err
		}
		md, _ := metadata.FromIncomingContext(stream.Context())
		d.mu.Lock()
		d.md = md
		d.mu.Unlock()
		time.Sleep(o.hold)
		return stream.SendMsg(&answer)
	})}
	if o.secure {
		cfg, caFile := testutil.StubTLS(t)
		d.caFile = caFile
		options = append(options, grpc.Creds(credentials.NewTLS(cfg)))
	}
	server := grpc.NewServer(options...)
	listener := grpctest.Listen(t)
	d.addr = listener.Addr().String()
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return d
}

// A gnmi collector's probe gives the series its jq rules read from the
// document of leaves, each interface's counter labelled by the interface's
// name and the probe's parameter; the per-request self-metrics label the
// scrape grpc://host:port/gnmi.gNMI/Get and GET, its Get is counted by its
// code and its leaves counted, and a python transform reads the document as
// data. A target that is not one is refused before anything is sent.
func TestAGNMICollectorProbe(t *testing.T) {
	addr := gnmiDevice(t)
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
collectors:
  - name: router
    request:
      type: gnmi
      paths: [/interfaces]
    transform:
      type: jq
    metrics:
      - name: interface_in_octets_total
        type: counter
        items: '.updates[] | select(.name == "in-octets")'
        expression: .value
        labels:
          - name: interface
            expression: .keys.name
          - name: site
            value: "{{param_site}}"
  - name: routerpy
    request:
      type: gnmi
      paths: [/interfaces]
    transform:
      type: python
      script: |
        total = sum(int(u["value"]) for u in data["updates"] if u["name"] == "out-octets")
        metric(name="out_octets", type="gauge", value=total)
    metrics: []
`)
	recorder := probeOnce(t, server, "/probe?collector=router&param_site=lab&target="+addr, nil)
	want := `interface_in_octets_total{interface="eth0",site="lab"} 1000` + "\n" + `interface_in_octets_total{interface="eth1",site="lab"} 30`
	if got := strings.Join(seriesLines(recorder.Body.String()), "\n"); recorder.Code != http.StatusOK || got != want {
		t.Errorf("%d %s\nwant\n%s\n%s", recorder.Code, got, want, recorder.Body)
	}
	if recorder := probeOnce(t, server, "/probe?collector=router&param_site=lab&target=https://"+addr, nil); recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "scheme https://") {
		t.Errorf("an https target: %d %s", recorder.Code, recorder.Body)
	}
	metrics := probeOnce(t, server, "/self-metrics", nil).Body.String()
	for _, line := range []string{
		`http_exporter_scrapes_total{collector="router",http_method="GET",url="grpc://` + addr + `/gnmi.gNMI/Get"} 1`,
		`http_exporter_gnmi_gets_total{code="OK",collector="router"} 1`,
		`http_exporter_gnmi_updates_total{collector="router"} 4`,
	} {
		if !strings.Contains(metrics, line+"\n") {
			t.Errorf("no %s in\n%s", line, metrics)
		}
	}
	requirePython(t)
	recorder = probeOnce(t, server, "/probe?collector=routerpy&target="+addr, nil)
	if got := strings.Join(seriesLines(recorder.Body.String()), "\n"); recorder.Code != http.StatusOK || got != "out_octets 2040" {
		t.Errorf("python: %d %v\n%s", recorder.Code, got, recorder.Body)
	}
}

// With web.self_metrics.groups.types.gnmi false, a scrape counts in no
// family of the type's own.
func TestAGNMICollectorsCountersAreSwitchedOff(t *testing.T) {
	addr := gnmiDevice(t)
	server := labelServer(t, `web:
  self_metrics:
    groups: {types: {gnmi: false}}
collectors:
  - name: router
    request:
      type: gnmi
      paths: [/interfaces]
    transform:
      type: jq
    metrics:
      - name: leaves
        expression: .updates | length
`)
	if recorder := probeOnce(t, server, "/probe?collector=router&target="+addr, nil); recorder.Code != http.StatusOK {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
	if metrics := probeOnce(t, server, "/self-metrics", nil).Body.String(); strings.Contains(metrics, "http_exporter_gnmi_") {
		t.Errorf("the type's families are published while switched off:\n%s", metrics)
	}
}
