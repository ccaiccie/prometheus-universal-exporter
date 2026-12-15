package opcuawire

import (
	"reflect"
	"testing"
)

// FuzzDecoderReadsAnyValues holds the decoder of a Read's results, and of
// node IDs, to any bytes: it reads them or refuses them, never panicking
// (go test -run=^$ -fuzz=FuzzDecoderReadsAnyValues ./internal/fetch/opcuawire).
func FuzzDecoderReadsAnyValues(f *testing.F) {
	f.Add([]byte{1, 0, 0, 0, 0x01, 0x0b, 0, 0, 0, 0, 0, 0, 0xf0, 0x3f, 0xff, 0xff, 0xff, 0xff}, 1)
	f.Add([]byte{1, 0, 0, 0, 0x03, 0x8c, 2, 0, 0, 0, 1, 0, 0, 0, 'a', 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0, 0, 0, 0, 0}, 1)
	f.Add([]byte{0x03, 0x02, 0x00, 0x02, 0x00, 0x00, 0x00, 'h', 'i'}, 0)
	f.Fuzz(func(t *testing.T, b []byte, want int) {
		_, _ = newDecoder(b).dataValues(want & 0xff)
		_, _ = newDecoder(b).variant(0)
		d := newDecoder(b)
		_ = d.nodeID().String()
		d.ext()
		readEndpoint(newDecoder(b))
	})
}

// FuzzParseNodeIDWritesWhatItReads holds ParseNodeID to any text: a node ID
// it reads is written as text it reads as the same node ID
// (go test -run=^$ -fuzz=FuzzParseNodeIDWritesWhatItReads ./internal/fetch/opcuawire).
func FuzzParseNodeIDWritesWhatItReads(f *testing.F) {
	for _, seed := range []string{"i=85", "ns=2;s=Demo.Static;x", "g=72962B91-FA75-4AE6-8D28-B404DC7DAF63", "ns=1;b=AQID", "ns=0;i=0"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		n, err := ParseNodeID(text)
		if err != nil {
			return
		}
		again, err := ParseNodeID(n.String())
		if err != nil || !reflect.DeepEqual(again, n) {
			t.Fatalf("%q is read as %+v, written %q, read again as %+v, %v", text, n, n.String(), again, err)
		}
	})
}
