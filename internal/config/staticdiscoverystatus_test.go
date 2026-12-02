package config

import (
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// The status of the sources masks what reads as a credential in an error
// and in what was left out, an observer's as an entry's, and lists the
// entries' sources before the observers.
func TestTheDiscoveryStatusMasksCredentials(t *testing.T) {
	m := NewManager(&model.Config{}, "", testutil.QuietLogger(t))
	secret := "lookup failed at http://user:hunter2@dns.test/"
	dns := func(name string) model.DiscoverySource {
		return model.DiscoverySource{Name: name, DNSSD: &model.DNSSDConfig{Names: []string{"a.test"}}}
	}
	m.discovery.sources = map[string]*discoverySourceState{
		"o": {key: "o", source: dns("nodes"), lastErr: secret},
		"e": {key: "e", entry: "web", source: dns("dns_sd_0"), lastErr: secret},
	}
	m.discovery.leftOut = []string{"target \"http://user:hunter2@a.test/\" refused"}
	sources, leftOut := m.DiscoveryStatus()
	if len(sources) != 2 || sources[0].Entry != "web" || sources[1].Name != "nodes" || sources[0].Type != "SRV" {
		t.Fatalf("sources %+v", sources)
	}
	for _, text := range []string{sources[0].LastError, sources[1].LastError, leftOut[0]} {
		if strings.Contains(text, "hunter2") {
			t.Errorf("a credential is shown: %s", text)
		}
	}
}
