//go:build !select_request_types || request_type_graphite

package fetch

import (
	"net/url"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"gopkg.in/yaml.v3"
)

// graphiteCollector is a graphite collector of targets, which the tests of
// what an HTTP request does test through a graphite one. Its own keys are
// decoded from a request block, as the type is a package of its own
// (internal/fetch/graphite) that registers them.
func graphiteCollector(targets ...string) model.Collector {
	block, err := yaml.Marshal(map[string]any{"type": RequestTypeGraphite, "targets": targets})
	if err != nil {
		panic(err)
	}
	var request model.RequestConfig
	if err := yaml.Unmarshal(block, &request); err != nil {
		panic(err)
	}
	return model.Collector{Name: "graphite", Request: request, Transform: model.TransformConfig{Type: "jq"}}
}

// graphiteURL is the URL of c's request to graphite.example:8080.
func graphiteURL(t *testing.T, c *model.Collector, overrides RequestOverrides) *url.URL {
	t.Helper()
	u, err := ResolveRequestURL("graphite.example:8080", c, overrides)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
