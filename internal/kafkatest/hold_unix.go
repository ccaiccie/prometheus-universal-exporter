//go:build unix

package kafkatest

import (
	"net"
	"strconv"
	"syscall"
	"testing"
)

// hold binds a socket to addr, a stopped broker's, that never listens,
// until the test ends: a connection to it is refused, and no other socket
// can take its port. SO_REUSEADDR lets it take the port while the
// broker's closed connections linger in TIME_WAIT.
func hold(t testing.TB, addr string) {
	t.Helper()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, syscall.IPPROTO_TCP)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Port: n, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatalf("holding the stopped broker's port %d: %v", n, err)
	}
}
