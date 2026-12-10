//go:build !select_request_types || request_type_http

package fetch

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// An attempt that hangs ends at retry.attempt_timeout, and the retry,
// counted as a timeout, gets the answer within the probe's time; the last
// attempt's error says that its attempt_timeout ended it.
func TestAnAttemptThatHangsIsRetriedAtItsAttemptTimeout(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	target := testutil.OwnServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 || r.URL.Path == "/always" {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	c := httpCollector(t, func(c *model.Collector) {
		c.Request.Retry = model.RetryConfig{Attempts: 1, AttemptTimeout: model.Duration(200 * time.Millisecond)}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var counts RetryCounts
	resp, err := FetchCollector(WithRetryCounts(ctx, &counts), target.URL, c, RequestOverrides{}, nil)
	if err != nil || string(resp.Body) != "ok" || hits.Load() != 2 || counts[RetryTimeout].Load() != 1 {
		t.Fatalf("resp=%v err=%v after %d requests, %d timeouts counted", resp, err, hits.Load(), counts[RetryTimeout].Load())
	}
	_, err = FetchCollector(ctx, target.URL+"/always", c, RequestOverrides{}, nil)
	if err == nil || !strings.Contains(err.Error(), "the attempt ran out of its retry.attempt_timeout of 200ms") || ctx.Err() != nil {
		t.Fatalf("%v", err)
	}
}
