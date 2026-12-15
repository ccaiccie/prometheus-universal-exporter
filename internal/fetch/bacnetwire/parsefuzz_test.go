package bacnetwire

import "testing"

// FuzzParseReadsAnyDatagram holds Parse, Results and ParseIAm to any
// datagram: they read it or refuse it, never panicking
// (go test -run=^$ -fuzz=FuzzParseReadsAnyDatagram ./internal/fetch/bacnetwire).
func FuzzParseReadsAnyDatagram(f *testing.F) {
	f.Add(WhoIs(0, 4194303, true))
	f.Add(ReadPropertyMultiple(Address{}, 1, nil))
	f.Add([]byte{0x81, 0x0a, 0x00, 0x0c, 0x01, 0x00, 0x30, 0x01, 0x0e, 0x0c, 0x02, 0x00})
	f.Add([]byte{0x81, 0x0b, 0x00, 0x18, 0x01, 0x20, 0xff, 0xff, 0x00, 0xff, 0x10, 0x00, 0xc4, 0x02, 0x00, 0x00, 0x01, 0x22, 0x04, 0x00, 0x91, 0x00, 0x21, 0x0f})
	f.Fuzz(func(t *testing.T, b []byte) {
		if a, err := Parse(b); err == nil {
			_, _ = a.Results(a.InvokeID)
		}
		ParseIAm(b)
		_, _ = readResults(b)
	})
}

// FuzzParseObjectWritesWhatItReads holds ParseAddress, ParseObject and
// ParseProperty to any text: what they read is written as text they read
// as the same (go test -run=^$ -fuzz=FuzzParseObjectWritesWhatItReads ./internal/fetch/bacnetwire).
func FuzzParseObjectWritesWhatItReads(f *testing.F) {
	for _, seed := range []string{"analog-input:1", "8:4194303", "2001:0A", "present-value", "85", "1023:0"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if a, err := ParseAddress(text); err == nil {
			if again, err := ParseAddress(a.String()); err != nil || again.String() != a.String() {
				t.Fatalf("address %q is %q, read again as %q, %v", text, a, again, err)
			}
		}
		if o, err := ParseObject(text); err == nil {
			if again, err := ParseObject(o.String()); err != nil || again != o {
				t.Fatalf("object %q is %v, written %q, read again as %v, %v", text, o, o.String(), again, err)
			}
		}
		if p, err := ParseProperty(text); err == nil {
			if again, err := ParseProperty(PropertyName(p)); err != nil || again != p {
				t.Fatalf("property %q is %d, written %q, read again as %d, %v", text, p, PropertyName(p), again, err)
			}
		}
	})
}
