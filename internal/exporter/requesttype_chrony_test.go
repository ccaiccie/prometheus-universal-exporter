//go:build request_type_chrony

package exporter

import (
	"encoding/binary"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// chronyStandIn is a stand-in chronyd on a UDP port of every local
// address, so that localhost reaches it whichever address the name gives
// first. It answers TRACKING: stratum 3, synchronised to 192.0.2.7, its
// system time 2^-10 seconds off; and N_SOURCES: none. It returns
// 127.0.0.1 and its port.
func chronyStandIn(t *testing.T) string {
	t.Helper()
	return chronyStandInTaking(t, 0)
}

// chronyStandInTaking is chronyStandIn answering each command after delay,
// so that a probe of it lasts past a trace's threshold.
func chronyStandInTaking(t *testing.T, delay time.Duration) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 1024)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var reply []byte
			switch code := binary.BigEndian.Uint16(buf[4:]); {
			case code == 33 && n >= 104:
				reply = make([]byte, 28+76)
				binary.BigEndian.PutUint16(reply[6:], 5)
				data := reply[28:]
				binary.BigEndian.PutUint32(data[0:], 0xC0000207)
				copy(data[4:8], []byte{192, 0, 2, 7})
				binary.BigEndian.PutUint16(data[20:], 1)
				binary.BigEndian.PutUint16(data[24:], 3)
				// 2^-10 as chrony's floating-point number: exponent 10 over
				// the coefficient's 25 bits, coefficient 2^5.
				binary.BigEndian.PutUint32(data[40:], 10<<25|1<<5)
			case code == 14 && n >= 32:
				reply = make([]byte, 28+4)
				binary.BigEndian.PutUint16(reply[6:], 2)
			default:
				continue
			}
			reply[0], reply[1] = 6, 2
			copy(reply[4:6], buf[4:6])
			copy(reply[16:20], buf[8:12])
			time.Sleep(delay)
			_, _ = conn.WriteTo(reply, from)
		}
	}()
	_, port, _ := net.SplitHostPort(conn.LocalAddr().String())
	return "127.0.0.1:" + port
}

// chronyCollectors are a chrony collector whose jq rules read the tracking,
// its label values filled from the probe, and one with a python transform.
const chronyCollectors = `collectors:
  - name: chrony
    request:
      type: chrony
    transform:
      type: jq
    metrics:
      - name: chrony_tracking_system_time_seconds
        expression: .tracking.system_time_seconds
        labels:
          - name: site
            value: "{{param_site}}"
      - name: chrony_tracking_stratum
        expression: .tracking.stratum
        labels:
          - name: site
            value: "{{param_site}}"
  - name: chronypy
    request:
      type: chrony
    transform:
      type: python
      script: |
        metric(name="chrony_synchronised", type="gauge", value=1 if data["tracking"]["synchronised"] else 0)
    metrics: []
`

// A chrony collector's probe gives the series its jq rules read from the
// document of chronyd's replies, its label values filled from the probe;
// the per-request self-metrics label the scrape with chrony://host:port and
// QUERY, and its commands are counted. A python transform reads the
// document as data.
func TestAChronyCollectorProbe(t *testing.T) {
	addr := chronyStandIn(t)
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
`+chronyCollectors)
	recorder := probeOnce(t, server, "/probe?collector=chrony&param_site=dc1&target="+addr, nil)
	want := `chrony_tracking_stratum{site="dc1"} 3` + "\n" + `chrony_tracking_system_time_seconds{site="dc1"} 0.0009765625`
	if got := strings.Join(seriesLines(recorder.Body.String()), "\n"); recorder.Code != http.StatusOK || got != want {
		t.Errorf("%d %v\n%s", recorder.Code, got, recorder.Body)
	}
	if recorder := probeOnce(t, server, "/probe?collector=chrony&target=http://"+addr, nil); recorder.Code != http.StatusBadRequest {
		t.Errorf("a target of another scheme: %d %s", recorder.Code, recorder.Body)
	}
	metrics := probeOnce(t, server, "/self-metrics", nil).Body.String()
	if scrape := `http_exporter_scrapes_total{collector="chrony",http_method="QUERY",url="chrony://` + addr + `"} 1`; !strings.Contains(metrics, scrape+"\n") {
		t.Errorf("no %s in\n%s", scrape, metrics)
	}
	for _, series := range []string{`http_exporter_chrony_requests_total{collector="chrony"} 1`, `http_exporter_chrony_resends_total{collector="chrony"} 0`} {
		if !strings.Contains(metrics, series+"\n") {
			t.Errorf("no %s in\n%s", series, metrics)
		}
	}
	requirePython(t)
	recorder = probeOnce(t, server, "/probe?collector=chronypy&target="+addr, nil)
	if got := strings.Join(seriesLines(recorder.Body.String()), "\n"); recorder.Code != http.StatusOK || got != "chrony_synchronised 1" {
		t.Errorf("python: %d %v\n%s", recorder.Code, got, recorder.Body)
	}
}

// With web.self_metrics.groups.types.chrony false, a scrape counts in no
// family of the type's own.
func TestAChronyCollectorsCountersAreSwitchedOff(t *testing.T) {
	addr := chronyStandIn(t)
	server := labelServer(t, `web:
  self_metrics:
    groups: {types: {chrony: false}}
`+chronyCollectors)
	if recorder := probeOnce(t, server, "/probe?collector=chrony&param_site=dc1&target="+addr, nil); recorder.Code != http.StatusOK {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
	if metrics := probeOnce(t, server, "/self-metrics", nil).Body.String(); strings.Contains(metrics, "http_exporter_chrony_") {
		t.Errorf("the type's families are published while switched off:\n%s", metrics)
	}
}

// A discovered_targets entry of a chrony collector loads: the target it
// makes of the address that stands for a discovered one is a chrony
// target, whichever source finds the hosts chronyd runs on.
func TestAChronyCollectorsDiscoveredTargetsLoad(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Load(testutil.WriteIn(t, dir, "config.yaml", chronyCollectors))
	if err != nil {
		t.Fatal(err)
	}
	targets := `interval: 1m
discovered_targets:
  - name: nodes
    collector: chrony
    params: {param_site: dc1}
    discovery:
      - file_sd: {files: [nodes.json]}
      - dns_sd: {names: [_chrony._udp.example.com]}
`
	file, err := config.ParseStaticTargets(testutil.WriteIn(t, dir, "targets.yaml", targets), []byte(targets))
	if err == nil {
		err = config.ValidateStaticTargetsAgainst(file, cfg)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// The collector docs/CHRONY.md shows reads a chronyd as chrony_exporter
// does, in its series' names.
func TestTheDocumentedChronyCollectorReadsChronyExportersSeries(t *testing.T) {
	raw, err := os.ReadFile("../../docs/CHRONY.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(raw), "## A collector\n\n```yaml\n")
	block, _, found := strings.Cut(rest, "```")
	if !found {
		t.Fatal("docs/CHRONY.md has no collector under A collector")
	}
	addr := chronyStandIn(t)
	recorder := probeOnce(t, labelServer(t, block), "/probe?collector=chrony&target="+addr, nil)
	body := recorder.Body.String()
	for _, want := range []string{"chrony_tracking_stratum 3\n", "chrony_tracking_system_time_seconds 0.0009765625\n", "chrony_tracking_leap_status 0\n", `chrony_tracking_info{tracking_name="192.0.2.7",tracking_ref_id="C0000207"} 1` + "\n"} {
		if recorder.Code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("no %q in %d\n%s", want, recorder.Code, body)
		}
	}
}
