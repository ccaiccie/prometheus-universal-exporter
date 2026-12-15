package dns

import (
	"testing"
)

// FuzzReadDNSAnswerReadsAnyMessage holds readDNSAnswer to any message: it
// reads it or refuses it, never panicking, and every name it reads is at
// most 255 bytes (go test -run=^$ -fuzz=FuzzReadDNSAnswerReadsAnyMessage ./internal/fetch/dns).
func FuzzReadDNSAnswerReadsAnyMessage(f *testing.F) {
	for _, qtype := range []uint16{1, 2, 5, 6, 12, 15, 16, 28, 33, 46, 48, 257} {
		q := dnsQuery(7, "example.com", qtype, true, true)
		q[2] |= 0x80
		f.Add(q, qtype)
	}
	f.Fuzz(func(t *testing.T, msg []byte, qtype uint16) {
		_, _ = readDNSAnswer(msg, 7, "example.com", qtype, "server")
		for off := range min(len(msg), 64) {
			if name, _, err := readDNSName(msg, off); err == nil && len(name) > 255 {
				t.Fatalf("a name of %d bytes", len(name))
			}
		}
	})
}
