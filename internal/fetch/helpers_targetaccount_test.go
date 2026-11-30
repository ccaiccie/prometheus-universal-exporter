//go:build !select_request_types || request_type_http || request_type_graphite

package fetch

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// checkTargetRequests checks each static target's request of cases against
// c, as the static target file is checked at startup: "" wants it taken,
// anything else an error holding it (testutil.CheckTargetRequests).
func checkTargetRequests(t *testing.T, c *model.Collector, cases map[string]testutil.TargetCase) {
	t.Helper()
	testutil.CheckTargetRequests(t, c.Name, func(s *model.StaticTarget) error { return CheckTargetRequest(s, c) }, cases)
}
