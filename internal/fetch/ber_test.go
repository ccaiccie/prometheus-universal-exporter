//go:build !select_request_types || request_type_ldap || request_type_snmp

package fetch

import (
	"bytes"
	"errors"
	"math"
	"testing"
)

// An integer is written in the fewest bytes of two's complement and read
// back as it was, at the edges of each byte count; a length below 128 in
// one byte and above it in the long form, read back with the bytes it took;
// and a length the readers refuse says why: cut short, indefinite, or of
// more bytes than the reader takes.
func TestTheBEREncodingLDAPAndSNMPShare(t *testing.T) {
	for v, want := range map[int64][]byte{
		0: {0x02, 1, 0}, 127: {0x02, 1, 0x7f}, 128: {0x02, 2, 0, 0x80}, -128: {0x02, 1, 0x80}, -129: {0x02, 2, 0xff, 0x7f},
		256: {0x02, 2, 1, 0}, math.MaxInt64: {0x02, 8, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, math.MinInt64: {0x02, 8, 0x80, 0, 0, 0, 0, 0, 0, 0},
	} {
		got := berInt(0x02, v)
		if !bytes.Equal(got, want) {
			t.Errorf("%d is written % x, want % x", v, got, want)
		}
		if back, err := berIntValue(got[2:]); err != nil || back != v {
			t.Errorf("% x reads %d, %v", got, back, err)
		}
	}
	for n, want := range map[int][]byte{0: {0}, 127: {0x7f}, 128: {0x81, 0x80}, 256: {0x82, 1, 0}, 70000: {0x83, 1, 0x11, 0x70}} {
		got := berLength(n)
		if !bytes.Equal(got, want) {
			t.Errorf("the length %d is written % x, want % x", n, got, want)
		}
		if back, size, err := berReadLength(got, 4); err != nil || back != int64(n) || size != len(got) {
			t.Errorf("% x reads %d of %d bytes, %v", got, back, size, err)
		}
	}
	if got := berElement(0x30, []byte{1}, nil, []byte{2, 3}); !bytes.Equal(got, []byte{0x30, 3, 1, 2, 3}) {
		t.Errorf("an element % x", got)
	}
	var count berLengthBytesError
	for _, c := range []struct {
		b    []byte
		want func(error) bool
	}{
		{nil, func(err error) bool { return errors.Is(err, errBERShort) }},
		{[]byte{0x82, 1}, func(err error) bool { return errors.Is(err, errBERShort) }},
		{[]byte{0x80}, func(err error) bool { return errors.Is(err, errBERIndefinite) }},
		{[]byte{0x85, 1, 2, 3, 4, 5}, func(err error) bool { return errors.As(err, &count) && count == 5 }},
	} {
		if _, _, err := berReadLength(c.b, 4); !c.want(err) {
			t.Errorf("% x: %v", c.b, err)
		}
	}
	if _, err := berIntValue(make([]byte, 9)); err == nil || err.Error() != "an integer of 9 bytes" {
		t.Errorf("an integer of 9 bytes: %v", err)
	}
}
