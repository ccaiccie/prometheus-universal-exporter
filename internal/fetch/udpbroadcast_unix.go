//go:build unix

package fetch

import "syscall"

// A scrape's UDP socket may not send to a broadcast address here: Go sets
// SO_BROADCAST on every datagram socket, and it is cleared before the
// socket is connected, so connecting it to one fails with EACCES (UDPDialer).
func init() {
	noBroadcast = func(_, _ string, c syscall.RawConn) error {
		var set error
		if err := c.Control(func(fd uintptr) {
			set = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 0) //nolint:gosec // G115: a socket's descriptor fits an int
		}); err != nil {
			return err
		}
		return set
	}
}
