//go:build request_type_solarmanv5

package allocator

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A solarman_scan source broadcasts the loggers' scan and takes each logger
// that answers, ip,mac,serial, as a target for a solarmanv5 collector, at
// the address the answer came from, its serial number written as a target
// takes it, without leading zeros; an answer of another form is passed
// over.
func TestASolarmanScanSourceFindsTheLoggers(t *testing.T) {
	logger, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logger.Close() })
	go func() {
		buf := make([]byte, 64)
		for {
			n, from, err := logger.ReadFrom(buf)
			if err != nil {
				return
			}
			if string(buf[:n]) == "WIFIKIT-214028-READ" {
				_, _ = logger.WriteTo([]byte("not,an answer"), from)
				_, _ = logger.WriteTo([]byte("127.0.0.1,ACCF23AABBCC,2712345678"), from)
				_, _ = logger.WriteTo([]byte("127.0.0.1,ACCF23AABBCD,0012345\r\n"), from)
			}
		}
	}()
	list := []DiscoveryConfig{{DiscoverySource: model.DiscoverySource{SolarmanScan: &SolarmanScanConfig{Broadcast: logger.LocalAddr().String(), Wait: model.Duration(1500 * time.Millisecond)}}}}
	if err := checkDiscovery(list, "/", 0); err != nil {
		t.Fatal(err)
	}
	d := &list[0]
	if d.Name != "solarman_scan_0" || d.refresh() != DefaultSolarmanScanRefresh {
		t.Errorf("name %q, refresh %s", d.Name, d.refresh())
	}
	found, err := discovery.RefreshSolarman(context.Background(), d.SolarmanScan, map[string]string{"serial": "__meta_solarman_serial"}, 10, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].Address != "solarmanv5://127.0.0.1:8899/12345" || found[1].Address != "solarmanv5://127.0.0.1:8899/2712345678" || found[0].Labels["serial"] != "12345" {
		t.Fatalf("found %+v", found)
	}
	for name, want := range map[string]string{"__meta_solarman_serial": "2712345678", "__meta_solarman_mac": "accf23aabbcc", "__meta_solarman_address": "127.0.0.1", "serial": "2712345678"} {
		if got := found[1].Labels[name]; got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
}

// What a solarman_scan source may be: a scan somewhere, taken within its
// timeout.
func TestASolarmanScanSourceIsChecked(t *testing.T) {
	for name, c := range map[string]DiscoveryConfig{
		"no scan broadcast":   {DiscoverySource: model.DiscoverySource{SolarmanScan: &SolarmanScanConfig{}}},
		"a scan past timeout": {DiscoverySource: model.DiscoverySource{SolarmanScan: &SolarmanScanConfig{Broadcast: "192.168.1.255", Wait: model.Duration(time.Minute)}}},
	} {
		if err := checkDiscovery([]DiscoveryConfig{c}, "/", 0); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
