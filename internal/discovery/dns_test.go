package discovery

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A lookup whose name server refuses the question fails with the port it
// was asked from, another at each ask, and is recognised without it, so
// that a source failing the same way is logged once.
func TestALookupsFailureIsRecognisedWithoutThePortItAskedFrom(t *testing.T) {
	listener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := listener.LocalAddr().String()
	_ = listener.Close()
	n := &DNSSDConfig{Names: []string{"nodes.test"}, Type: "A", Port: 9100, Server: server}
	ask := func() error {
		_, err := RefreshDNSSD(context.Background(), n, nil, 10, 5*time.Second)
		if err == nil || !strings.Contains(err.Error(), "->"+server+": ") {
			t.Skipf("the lookup failed otherwise than in a refused exchange: %v", err)
		}
		return err
	}
	a, b := ask(), ask()
	for _, err := range []error{a, b} {
		if same := model.SameFailureText(err); !strings.Contains(same, " "+model.MovingMark+"->"+server+": ") || !strings.HasPrefix(err.Error(), "looking up A nodes.test on "+server+": read udp ") {
			t.Errorf("the failure %q is recognised by %q, want the lookup's words and the mark for the port", err, same)
		}
	}
	if a.Error() != b.Error() && model.SameFailureText(a) != model.SameFailureText(b) {
		t.Errorf("%q and %q are recognised by two texts", a, b)
	}
}
