package transform

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/decode"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// Placeholders in a collector's fixed label values, where the transform
// reads them filled (labelparams.go).

// labelledCollector is a jq collector over {"up": 1} whose transform.labels
// and whose rule's label hold placeholders, read as the configuration reads
// them, and the decoded response.
func labelledCollector(t *testing.T) (*model.Collector, *decode.Decoded, *fetch.HTTPResponse) {
	t.Helper()
	c := &model.Collector{
		Name:      "tenants",
		Decoder:   model.DecoderConfig{Type: "json"},
		Transform: model.TransformConfig{Type: "jq", Labels: map[string]string{"tenant": "{{param_tenant}}", "region": "{{param_region:eu}}"}},
		Metrics:   []model.MetricRule{{Name: "status_up", Type: model.GaugeMetricType, Expression: ".up", ErrorMode: model.ErrorModeLog, Labels: []model.LabelRule{{Name: "source", Value: "api-{{param_tenant}}"}}}},
		Limits:    model.Limits{MaxMetrics: 100},
	}
	labels, err := fetch.ParseLabelParams(c, func(index int) string { return RuleName(&c.Metrics[index], index) })
	if err != nil || labels == nil {
		t.Fatalf("the label values were read as %+v, %v", labels, err)
	}
	c.LabelParams = labels
	r := &fetch.HTTPResponse{Body: []byte(`{"up": 1}`), Headers: http.Header{}}
	d, err := decode.Decode(r, c)
	if err != nil {
		t.Fatal(err)
	}
	return c, d, r
}

// Transform reads a collector whose label values hold placeholders with
// them filled in from the parameters its context carries: a context that
// carries none fills each with its default, and fails the transform, naming
// the parameter, where one has none. The collector, which the probes share,
// reads afterwards as it did.
func TestTransformFillsTheLabelValuesFromItsContext(t *testing.T) {
	c, d, r := labelledCollector(t)
	written := fmt.Sprintf("%#v", *c)
	set, err := Transform(WithLabelParams(context.Background(), map[string]string{"param_tenant": "acme"}), d, r, c, "")
	if err != nil || len(set.Metrics) != 1 || !reflect.DeepEqual(set.Metrics[0].Labels, map[string]string{"tenant": "acme", "region": "eu", "source": "api-acme"}) {
		t.Fatalf("the series: %+v, %v", set, err)
	}
	set, err = Transform(WithLabelParams(context.Background(), map[string]string{"param_tenant": "globex", "param_region": "us"}), d, r, c, "")
	if err != nil || len(set.Metrics) != 1 || !reflect.DeepEqual(set.Metrics[0].Labels, map[string]string{"tenant": "globex", "region": "us", "source": "api-globex"}) {
		t.Fatalf("the series of another probe: %+v, %v", set, err)
	}
	var missing *fetch.MissingParamError
	if _, err := Transform(context.Background(), d, r, c, ""); !errors.As(err, &missing) || missing.Name != "param_tenant" || missing.Where != "transform.labels.tenant" {
		t.Fatalf("without the parameters: %v", err)
	}
	if now := fmt.Sprintf("%#v", *c); now != written {
		t.Fatalf("the collector reads\n%s\nand was written\n%s", now, written)
	}
}
