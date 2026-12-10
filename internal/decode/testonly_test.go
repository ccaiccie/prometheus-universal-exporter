package decode

import (
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// detectFormat is detectFormatKeeping without what the detection read,
// for the tests.
func detectFormat(r *fetch.HTTPResponse) string {
	kind, _ := detectFormatKeeping(r, 0)
	return kind
}

// parsePrometheusText parses body with every series kept, for the tests.
func parsePrometheusText(body []byte) ([]model.Metric, error) {
	return parseExposition(body, promOptions{})
}

// parseExposition is parseExpositionReporting without the report, for the
// tests.
func parseExposition(body []byte, options promOptions) ([]model.Metric, error) {
	metrics, _, err := parseExpositionReporting(body, options)
	return metrics, err
}
