package redis

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/fetchtest"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/redistest"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A redis connection's phases are those of the first command sent on it,
// whose span begins with them, and no other's: over TLS, the connection
// and the handshake; with a Sentinel, the Sentinel's connection the first
// SENTINEL command's and the primary's its INFO's.
func TestARedisConnectionsPhasesAreItsFirstCommands(t *testing.T) {
	secure := redistest.NewTLS(t)
	secure.SetInfo(redisInfo...)
	sections := redisCollector(t, func(c *model.Collector) { c.Request.TLS.CAFile = secure.CAFile }, func(c *model.Collector) {
		testutil.EditCollectorOwn(c, func(r *RedisConfig) { r.InfoSections = []string{"server", "memory"} })
	})
	requests := fetchtest.SpanTracedRequests(t, sections, secure.Addr)
	if len(requests) != 2 || fetchtest.PhaseNames(t, requests[0]) != "connection.connect,connection.tls" || len(requests[1].Phases) != 0 {
		t.Errorf("over TLS: %+v", requests)
	}
	primary := redistest.New(t)
	primary.SetInfo(redisInfo...)
	sentinel := redisSentinelOf(t, primary.Addr)
	requests = fetchtest.SpanTracedRequests(t, redisCollector(t, withSentinel(RedisSentinel{Master: "mymaster"})), sentinel.Addr)
	var got []string
	for _, r := range requests {
		got = append(got, r.Method+":"+fetchtest.PhaseNames(t, r))
	}
	if len(got) != 3 || got[0] != "SENTINEL:connection.connect" || got[1] != "SENTINEL:" || got[2] != "INFO:connection.connect" {
		t.Errorf("with a Sentinel: %q", got)
	}
}
