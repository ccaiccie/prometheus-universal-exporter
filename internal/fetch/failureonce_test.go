package fetch

import (
	"errors"
	"net"
	"testing"
)

// A failure is new when it is recognised otherwise than the one before it:
// a resolver's error naming another port it asked from is the same failure,
// another error is new, and after the failure ends the same one is new
// again.
func TestAFailureThatStaysTheSameIsNewOnce(t *testing.T) {
	exchange := func(port string) error {
		return &net.DNSError{Err: "read udp 127.0.0.1:" + port + "->127.0.0.1:53: i/o timeout", Name: "peers.test", Server: "127.0.0.1:53", IsTimeout: true}
	}
	var f FailureOnce
	if f.Failing() || f.Ended() {
		t.Fatal("the zero value has a failure")
	}
	for i, step := range []struct {
		err error
		new bool
	}{
		{exchange("41234"), true},
		{exchange("50000"), false},
		{errors.New("no such host"), true},
		{errors.New("no such host"), false},
	} {
		if got := f.New(step.err); got != step.new || !f.Failing() {
			t.Errorf("step %d, %v: new %v, failing %v; want new %v", i, step.err, got, f.Failing(), step.new)
		}
	}
	if !f.Ended() || f.Failing() || f.Ended() {
		t.Error("the failure did not end once")
	}
	if !f.New(errors.New("no such host")) {
		t.Error("the same failure after its end is not new")
	}
}
