package snmp

import (
	"slices"
	"testing"
)

// FuzzSNMPDecodePDUReadsAnyMessage holds snmpDecodePDU and the readers of
// values to any bytes: they read them or refuse them, never panicking, and
// an object identifier read is written back as the same bytes
// (go test -run=^$ -fuzz=FuzzSNMPDecodePDUReadsAnyMessage ./internal/fetch/snmp).
func FuzzSNMPDecodePDUReadsAnyMessage(f *testing.F) {
	oid := snmpOID{1, 3, 6, 1, 2, 1, 1, 3, 0}
	f.Add(snmpPDUBytes(pduResponse, 5, 0, 0, []snmpOID{oid}))
	f.Add(snmpPDUBytes(pduGetBulkRequest, 1, 0, 10, []snmpOID{oid, {1, 3}}))
	f.Add(snmpOIDBytes(oid)[2:])
	f.Add([]byte{0x9f, 0x78, 0x04, 0x3f, 0x80, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = snmpDecodePDU(b, 0, len(b))
		snmpOpaqueFloat(b)
		_, _ = snmpUintValue(b)
		if o, err := snmpOIDValue(b); err == nil {
			if again := snmpOIDBytes(o)[len(snmpOIDBytes(o))-len(b):]; !slices.Equal(again, b) {
				t.Fatalf("%x read as %s, written back as %x", b, o, again)
			}
			if p, err := parseSNMPOID(o.String()); err == nil && p.compare(o) != 0 {
				t.Fatalf("%s parsed back as %s", o, p)
			}
		}
	})
}
