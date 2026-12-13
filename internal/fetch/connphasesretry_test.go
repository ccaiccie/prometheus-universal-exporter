package fetch

import (
	"context"
	"fmt"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A connection made again under request.retry has the phases of the
// attempt that made it, not those of the attempt before, whose connection
// was made and then cut short, nor the wait between them.
func TestARetriedConnectionHasThePhasesOfTheAttemptThatMadeIt(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	ctx, timing := TimeConns(connectingTrip(model.RetryConfig{Attempts: 1}, &RetryCounts{}))
	tries := 0
	var second time.Time
	conn, err := ConnectRetried(ctx, func(attempt context.Context) (net.Conn, error) {
		tries++
		if tries == 2 {
			second = time.Now()
		}
		conn, err := (&net.Dialer{}).DialContext(attempt, "tcp", listener.Addr().String())
		if err != nil {
			return nil, err
		}
		if tries == 1 {
			_ = conn.Close()
			time.Sleep(20 * time.Millisecond)
			return nil, fmt.Errorf("TLS handshake with %s: %w", listener.Addr(), syscall.ECONNRESET)
		}
		return conn, nil
	})
	if err != nil || tries != 2 {
		t.Fatalf("%v after %d tries", err, tries)
	}
	_ = conn.Close()
	phases := timing.Phases()
	if len(phases) != 1 || phases[0].Name != "connection.connect" || phases[0].Start.Before(second) {
		t.Errorf("the phases are %+v, want the connection the second attempt, at %s, made", phases, second.Format(time.RFC3339Nano))
	}
}
