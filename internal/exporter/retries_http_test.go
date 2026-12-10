//go:build !select_request_types || request_type_http

package exporter

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// http_exporter_retries_total counts a collector's retries by reason, a
// series of each reason from zero, beside
// http_exporter_retries_refused_total.
func TestTheRetriesAreCountedByReason(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"up":1,"latency":2}`))
	}))
	t.Cleanup(target.Close)
	c := modeCollector("flaky", model.ErrorModeLog)
	c.Request.Retry = model.RetryConfig{Attempts: 1}
	server, _ := newCacheTestServer(t, c)
	if r := probeOnce(t, server, "/probe?collector=flaky&target="+url.QueryEscape(target.URL), nil); r.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", r.Code, r.Body)
	}
	exposition := selfMetrics(t, server)
	for reason, want := range map[string]float64{"status": 1, "timeout": 0, "connection": 0, "protocol": 0, "dns": 0} {
		if got := seriesValue(t, exposition, `http_exporter_retries_total{collector="flaky",reason="`+reason+`"}`); got != want {
			t.Errorf("%s: %v, want %v", reason, got, want)
		}
	}
	if got := seriesValue(t, exposition, `http_exporter_retries_refused_total{collector="flaky"}`); got != 0 {
		t.Errorf("refused: %v", got)
	}
	if !strings.Contains(exposition, "# TYPE http_exporter_retries_total counter") {
		t.Error("the family is not a counter")
	}
}
