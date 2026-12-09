package fetch

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

// A resend's read deadline, set after the scrape was cancelled and
// EndOnDone brought the deadline forward, does not put it back: the read
// ends at once, not when the resend would have been due.
func TestAResendsDeadlineKeepsACancelledScrapesEnd(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer EndOnDone(ctx, client.SetDeadline)()
	cancel()
	// EndOnDone's func runs on a goroutine of its own; wait for it to have
	// set the past deadline before the resend sets its own.
	time.Sleep(20 * time.Millisecond)
	if err := ReadDeadline(ctx, client, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	go func() {
		_, err := client.Read(make([]byte, 1))
		read <- err
	}()
	select {
	case err := <-read:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("the read ended with %v, want its deadline exceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read waited for the resend's deadline after the scrape was cancelled")
	}
}
