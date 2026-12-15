package ipmi

import "testing"

// FuzzIPMIParsersReadAnyRecord holds the readers of a sensor record, an
// event log entry and a datagram to any bytes: they read them or refuse
// them, never panicking (go test -run=^$ -fuzz=FuzzIPMIParsersReadAnyRecord ./internal/fetch/ipmi).
func FuzzIPMIParsersReadAnyRecord(f *testing.F) {
	full := make([]byte, 64)
	full[3], full[47] = sdrFullSensor, 0xc4
	copy(full[48:], "Temp")
	compact := make([]byte, 40)
	compact[3], compact[23], compact[24], compact[31] = sdrCompactSensor, 0x1f, 0x85, 0xc3
	copy(compact[32:], "Fan")
	f.Add(full)
	f.Add(compact)
	f.Add([]byte{0x06, 0x00, 0xff, 0x07, 0x06, 0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, b []byte) {
		parseSDR(b)
		if len(b) >= 16 {
			parseSELEntry(b[:16])
		}
		parseIPMIDatagram(b)
	})
}
