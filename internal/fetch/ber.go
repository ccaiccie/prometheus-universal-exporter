//go:build !select_request_types || request_type_ldap || request_type_snmp

package fetch

import (
	"errors"
	"fmt"
)

// The Basic Encoding Rules of ASN.1 (X.690), which LDAP (RFC 4511) and SNMP
// (RFC 3416, RFC 3417) write their messages in: an element is a tag, a
// length and that many bytes of content, and a constructed element's
// content is the elements it holds. Both types write the definite form of a
// length only, the short one below 128 and the long one above it, and
// one-byte tags. What is read is checked by each type against what its
// protocol allows (ldapber.go, snmpber.go), with its own words for what is
// wrong; the encoding itself is shared here.

// berLength writes the length of an element's content.
func berLength(n int) []byte {
	if n < 0x80 {
		return []byte{byte(n)} //nolint:gosec // a length below 0x80 here
	}
	var digits []byte
	for v := n; v > 0; v >>= 8 {
		digits = append([]byte{byte(v)}, digits...)
	}
	return append([]byte{0x80 | byte(len(digits))}, digits...) //nolint:gosec // an int has at most 8 bytes
}

// berElement writes an element of the tag holding the contents given, one
// after another.
func berElement(tag byte, contents ...[]byte) []byte {
	n := 0
	for _, c := range contents {
		n += len(c)
	}
	length := berLength(n)
	out := make([]byte, 0, 1+len(length)+n)
	out = append(out, tag)
	out = append(out, length...)
	for _, c := range contents {
		out = append(out, c...)
	}
	return out
}

// berInt writes an INTEGER, or an ENUMERATED or another integer of the tag,
// in the fewest bytes of two's complement: a byte at a time from the lowest,
// until what is left is the sign of the byte written last.
func berInt(tag byte, v int64) []byte {
	var digits []byte
	for {
		digits = append([]byte{byte(v)}, digits...) //nolint:gosec // the low byte, as two's complement writes it
		if (v < 0x80 && v >= -0x80) || len(digits) == 8 {
			break
		}
		v >>= 8
	}
	return berElement(tag, digits)
}

// berIntValue reads the content of an INTEGER or ENUMERATED, of at most 8
// bytes, sign extended.
func berIntValue(content []byte) (int64, error) {
	if len(content) == 0 || len(content) > 8 {
		return 0, fmt.Errorf("an integer of %d bytes", len(content))
	}
	v := int64(int8(content[0])) //nolint:gosec // the first byte carries the sign
	for _, digit := range content[1:] {
		v = v<<8 | int64(digit)
	}
	return v, nil
}

// What berReadLength finds wrong with a length.
var (
	// errBERShort is a length cut short by the end of what was read.
	errBERShort = errors.New("cut short")
	// errBERIndefinite is a length in the indefinite form, 0x80, which
	// neither protocol sends.
	errBERIndefinite = errors.New("an indefinite length")
)

// berLengthBytesError is a long-form length of more bytes than its reader
// takes.
type berLengthBytesError int

func (e berLengthBytesError) Error() string { return fmt.Sprintf("a length of %d bytes", int(e)) }

// berReadLength reads the length that b begins with, of at most most bytes in
// the long form: the length, and how many bytes it took.
func berReadLength(b []byte, most int) (int64, int, error) {
	if len(b) == 0 {
		return 0, 0, errBERShort
	}
	first := b[0]
	switch {
	case first < 0x80:
		return int64(first), 1, nil
	case first == 0x80:
		return 0, 0, errBERIndefinite
	}
	count := int(first & 0x7f)
	if count > most {
		return 0, 0, berLengthBytesError(count)
	}
	if len(b) < 1+count {
		return 0, 0, errBERShort
	}
	var n int64
	for _, digit := range b[1 : 1+count] {
		n = n<<8 | int64(digit)
	}
	return n, 1 + count, nil
}
