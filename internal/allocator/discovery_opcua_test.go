//go:build request_type_opcua

package allocator

import (
	"context"
	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/opcuawire"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// An opcua_find_servers source asks a discovery server for its servers,
// each server's opc.tcp discovery URL a target, and leaves out the clients
// and the discovery servers it knows.
func TestAnOPCUAFindServersSourceFindsTheServers(t *testing.T) {
	lds := opcuawire.NewStandIn(t, func(s *opcuawire.StandIn) {
		s.Servers = []opcuawire.Server{
			{ApplicationURI: "urn:plc1", ApplicationName: "PLC 1", DiscoveryURLs: []string{"opc.tcp://plc1:4840", "https://plc1:443"}},
			{ApplicationURI: "urn:hmi", ApplicationName: "HMI", ApplicationType: 1, DiscoveryURLs: []string{"opc.tcp://hmi:4840"}},
			{ApplicationURI: "urn:lds", ApplicationName: "LDS", ApplicationType: 3, DiscoveryURLs: []string{"opc.tcp://lds:4840"}},
		}
	})
	list := []DiscoveryConfig{{DiscoverySource: model.DiscoverySource{OPCUAFindServers: &OPCUAFindServersConfig{URL: lds.URL}, Labels: map[string]string{"machine": "__meta_opcua_application_name"}}}}
	if err := checkDiscovery(list, "/", 0); err != nil {
		t.Fatal(err)
	}
	found, err := discovery.RefreshOPCUA(context.Background(), list[0].OPCUAFindServers, list[0].Labels, 10, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Address != "opc.tcp://plc1:4840" || found[0].Labels["machine"] != "PLC 1" || found[0].Labels["__meta_opcua_application_type"] != "server" {
		t.Errorf("found %+v", found)
	}
}

// What an opcua_find_servers source may be: a discovery server's opc.tcp URL.
func TestAnOPCUAFindServersSourceIsChecked(t *testing.T) {
	for name, c := range map[string]DiscoveryConfig{
		"an http url":       {DiscoverySource: model.DiscoverySource{OPCUAFindServers: &OPCUAFindServersConfig{URL: "http://lds:4840"}}},
		"a url with a user": {DiscoverySource: model.DiscoverySource{OPCUAFindServers: &OPCUAFindServersConfig{URL: "opc.tcp://u:p@lds:4840"}}},
	} {
		if err := checkDiscovery([]DiscoveryConfig{c}, "/", 0); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
