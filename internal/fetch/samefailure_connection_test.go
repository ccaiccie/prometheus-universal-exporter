//go:build !select_request_types || request_type_http || request_type_graphite

package fetch

import (
	"context"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// fetchFailures fetches target twice, with a connection of its own each
// time, and returns the two errors.
func fetchFailures(t *testing.T, c *model.Collector, target string) (first, second error) {
	t.Helper()
	return testutil.Failures(t, func(ctx context.Context) error {
		_, err := FetchCollector(ctx, target, c, RequestOverrides{}, nil)
		return err
	})
}
