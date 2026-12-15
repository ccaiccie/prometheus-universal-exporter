//go:build linux || darwin

package icmp

import (
	"net"
	"net/netip"
	"syscall"
	"testing"
)

// An IPv6 address's zone names the interface its socket is connected on,
// by name or by index: a link-local address is pinged on the interface
// written, where the zone was dropped and the connect refused.
func TestAnICMPv6SocketTakesTheAddressesZone(t *testing.T) {
	loopback, err := net.InterfaceByIndex(1)
	if err != nil {
		t.Skip("no interface of index 1")
	}
	for _, written := range []string{"fe80::1%" + loopback.Name, "fe80::1%1"} {
		_, _, to, err := icmpSockaddr(netip.MustParseAddr(written))
		if err != nil {
			t.Fatalf("%s: %v", written, err)
		}
		if got := to.(*syscall.SockaddrInet6).ZoneId; got != 1 {
			t.Errorf("%s: zone index %d, want 1", written, got)
		}
	}
	if _, _, _, err := icmpSockaddr(netip.MustParseAddr("fe80::1%no-such-interface")); err == nil {
		t.Error("a zone that names no interface was taken")
	}
}
