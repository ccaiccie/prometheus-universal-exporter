package sip

import (
	"bufio"
	"bytes"
	"testing"
)

// FuzzReadSIPMessageReadsAnyResponse holds readSIPMessage, and the readers
// of what it read, to any bytes, from a stream and a datagram: they read a
// response or refuse it, never panicking, and the body is held to the
// limit (go test -run=^$ -fuzz=FuzzReadSIPMessageReadsAnyResponse ./internal/fetch/sip).
func FuzzReadSIPMessageReadsAnyResponse(f *testing.F) {
	f.Add([]byte("SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP h;branch=z9hG4bK1\r\ni: x\r\nCSeq: 1 OPTIONS\r\nAllow: INVITE, ACK\r\nl: 2\r\n\r\nab"), true)
	f.Add([]byte("\r\n\r\nSIP/2.0 401 Unauthorized\r\nWWW-Authenticate: Digest realm=\"r\\\"\", nonce=n, qop=\"auth,auth-int\", algorithm=SHA-256-sess\r\n continued\r\nContent-Length: 0\r\n\r\n"), false)
	f.Fuzz(func(t *testing.T, b []byte, whole bool) {
		m, err := readSIPMessage(bufio.NewReader(bytes.NewReader(b)), 1<<10, whole)
		if err != nil {
			return
		}
		if !whole && m.body > 1<<10 {
			t.Fatalf("a body of %d bytes past the limit", m.body)
		}
		m.describe()
		m.answers(sipExchange{})
		_, _ = sipDigest(m.challenges(), "u", "p", "sip:h")
	})
}
