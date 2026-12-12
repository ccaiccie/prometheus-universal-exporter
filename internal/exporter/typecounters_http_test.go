//go:build !select_request_types || request_type_http

package exporter

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// An http collector counts each answer by its status's class, a redirect's
// too, each redirect followed, and a request that got no answer as none,
// from zero; a debug probe counts in none of them.
func TestAnHTTPCollectorCountsItsAnswersAndRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("value=42\n"))
	}))
	t.Cleanup(target.Close)
	c := testutil.Collector("counted", "text")
	c.Request.FollowRedirects = true
	server := verboseServer(t, false, c)
	server.SetDebug(DebugFull)
	series := func(class string) string {
		return `http_exporter_http_responses_total{class="` + class + `",collector="counted"}`
	}
	metrics := selfMetrics(t, server)
	for _, zero := range []string{series("2xx"), series("3xx"), series("4xx"), series("5xx"), series("none"), `http_exporter_http_redirects_followed_total{collector="counted"}`} {
		if got := seriesValue(t, metrics, zero); got != 0 {
			t.Errorf("%s is %v before any probe", zero, got)
		}
	}
	probeOnce(t, server, "/probe?collector=counted&target="+url.QueryEscape(target.URL+"/old"), nil)
	probeOnce(t, server, "/probe?collector=counted&target="+url.QueryEscape("http://127.0.0.1:1/"), nil)
	probeOnce(t, server, "/probe?collector=counted&debug=true&target="+url.QueryEscape(target.URL+"/old"), nil)
	metrics = selfMetrics(t, server)
	for want, value := range map[string]float64{
		series("2xx"): 1, series("3xx"): 1, series("none"): 1, series("4xx"): 0,
		`http_exporter_http_redirects_followed_total{collector="counted"}`: 1,
	} {
		if got := seriesValue(t, metrics, want); got != value {
			t.Errorf("%s is %v, want %v", want, got, value)
		}
	}
}

// A retried scrape counts each attempt's answer, the failed one's too, and a
// scrape that runs out of time counts its request as none.
func TestAnHTTPCollectorCountsEachAttempt(t *testing.T) {
	var asked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-r.Context().Done()
			return
		}
		if asked.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("value=42\n"))
	}))
	t.Cleanup(target.Close)
	c := testutil.Collector("retried", "text")
	c.Request.Retry = model.RetryConfig{Attempts: 1, Backoff: model.Duration(time.Millisecond), Statuses: []string{"503"}}
	server := verboseServer(t, false, c, testutil.Collector("slow", "text"))
	probeOnce(t, server, "/probe?collector=retried&target="+url.QueryEscape(target.URL), nil)
	probeOnce(t, server, "/probe?collector=slow&target="+url.QueryEscape(target.URL+"/slow"), http.Header{"X-Prometheus-Scrape-Timeout-Seconds": {"0.3"}})
	metrics := selfMetrics(t, server)
	for series, value := range map[string]float64{
		`http_exporter_http_responses_total{class="2xx",collector="retried"}`: 1,
		`http_exporter_http_responses_total{class="5xx",collector="retried"}`: 1,
		`http_exporter_http_responses_total{class="none",collector="slow"}`:   1,
	} {
		if got := seriesValue(t, metrics, series); got != value {
			t.Errorf("%s is %v, want %v", series, got, value)
		}
	}
}
