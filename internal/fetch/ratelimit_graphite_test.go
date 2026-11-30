//go:build !select_request_types || request_type_graphite

package fetch

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A graphite collector's requests wait their turn under its
// request.rate_limit, as an http collector's do.
func TestAGraphiteCollectorsRateLimitSpacesItsRequests(t *testing.T) {
	clock := freshRateLimits(t)
	server, hits := testutil.CountedTarget(t, http.StatusOK, "", `[]`)
	c := graphiteCollector("a.b")
	c.Request.RateLimit = rateLimitOf(4, 1)
	if err := ValidateRequest(&c); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		fetchWithin(t, server.URL, &c, RequestOverrides{}, 10*time.Second)
	}
	if got, want := clock.waited(), []time.Duration{250 * time.Millisecond, 250 * time.Millisecond}; hits.Load() != 3 || !reflect.DeepEqual(got, want) {
		t.Errorf("%d requests after the waits %v; want 3 after %v", hits.Load(), got, want)
	}
}
