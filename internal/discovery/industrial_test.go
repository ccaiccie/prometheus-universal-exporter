package discovery

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// A broadcast's wait ends when its context is canceled, as at shutdown,
// rather than at the end of the wait.
func TestABroadcastStopsWaitingWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	_, err := broadcastAsk(ctx, time.Minute, "127.0.0.1:0", "127.0.0.1:9", []byte("x"), 30*time.Second, 10, func([]byte, net.Addr) (Target, bool) { return Target{}, false })
	if !errors.Is(err, context.Canceled) || time.Since(start) > 10*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
}
