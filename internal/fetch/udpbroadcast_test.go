package fetch

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A UDP target that is a broadcast or multicast address is refused: a
// scrape's request, with the community or secret in it, would go to every
// host of the network. The limited broadcast, a local network's own
// broadcast address and a multicast group are refused, before anything is
// sent; a host's own address is not.
func TestAUDPTargetAtABroadcastOrMulticastAddressIsRefused(t *testing.T) {
	targets := []string{"255.255.255.255:161", "224.0.0.1:161"}
	if directed := directedBroadcast(); directed != "" {
		targets = append(targets, net.JoinHostPort(directed, "161"))
	}
	c := &model.Collector{Name: "udp"}
	for _, target := range targets {
		ctx, err := NetGuard(context.Background(), c, "snmp", target)
		if err != nil {
			t.Fatalf("%s: the policy refused it before the dial: %v", target, err)
		}
		conn, _, err := DialUDP(ctx, target)
		if errors.Is(err, syscall.ENETUNREACH) {
			t.Logf("%s: no route here: %v", target, err)
			continue
		}
		if conn != nil {
			_ = conn.Close()
		}
		if !errors.Is(err, ErrTargetRefused) {
			t.Errorf("%s: %v; want the target refused", target, err)
		}
	}
	ctx, err := NetGuard(context.Background(), c, "snmp", "127.0.0.1:161")
	if err != nil {
		t.Fatal(err)
	}
	conn, _, err := DialUDP(ctx, "127.0.0.1:161")
	if err != nil {
		t.Fatalf("a unicast target: %v", err)
	}
	_ = conn.Close()
}

// directedBroadcast is the broadcast address of a network of this host's,
// "" when it has none.
func directedBroadcast() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil || n.IP.IsLoopback() {
			continue
		}
		ones, bits := n.Mask.Size()
		if bits != 32 || ones > 30 {
			continue
		}
		broadcast := make(net.IP, 4)
		for i, b := range n.IP.To4() {
			broadcast[i] = b | ^n.Mask[i]
		}
		return broadcast.String()
	}
	return ""
}
