//go:build !select_request_types || request_type_kubernetes

package config

import (
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/kubernetes"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A configuration whose kubernetes collector lists the core group's
// secrets whole is refused at load, naming the collector and
// metadata_only, with which it loads.
func TestAKubernetesCollectorOfSecretsIsRefusedAtLoad(t *testing.T) {
	c := model.Collector{
		Name:      "secrets",
		Request:   model.RequestConfig{Type: fetch.RequestTypeKubernetes, Own: kubernetes.KubernetesConfig{Resource: "secrets", AllNamespaces: true}},
		Transform: model.TransformConfig{Type: "jq"},
		Metrics:   []model.MetricRule{{Name: "v", Expression: ".count"}},
	}
	if err := Validate(&model.Config{Collectors: []model.Collector{c}}); err == nil || !strings.Contains(err.Error(), `collector "secrets" lists secrets whole, which a kubernetes collector may not`) || !strings.Contains(err.Error(), "metadata_only: true") {
		t.Errorf("err=%v", err)
	}
	c.Request.Own = kubernetes.KubernetesConfig{Resource: "secrets", AllNamespaces: true, MetadataOnly: true}
	if err := Validate(&model.Config{Collectors: []model.Collector{c}}); err != nil {
		t.Errorf("their metadata alone: %v", err)
	}
}

// A tls block written empty, tls: {}, is a tls block: without api_server it
// is refused as one with keys is, where it used to load unnoticed.
func TestAnEmptyTLSBlockWithoutAPIServerIsRefused(t *testing.T) {
	_, err := Load(testutil.WriteFile(t, "config.yaml", `collectors:
  - name: kube
    request:
      type: kubernetes
      resource: pods
      tls: {}
    transform: {type: jq}
    metrics: [{name: v, expression: .count}]
`))
	if err == nil || !strings.Contains(err.Error(), "sets request.tls or request.bearer_token_file without request.api_server") {
		t.Errorf("tls: {} without api_server: %v", err)
	}
}
