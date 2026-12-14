package modbusregs

import (
	"bytes"
	"errors"
	"testing"
)

// An RTU frame ends in Modbus's CRC-16, low byte first: the protocol's own
// example of a read of ten holding registers of unit 1 ends c5 cd.
func TestTheRTUFrameOfARead(t *testing.T) {
	read := Read{Name: "v", Table: "holding", Type: "u16", Count: 10}
	if got := RTURequest(1, read); !bytes.Equal(got, []byte{1, 3, 0, 0, 0, 0x0a, 0xc5, 0xcd}) {
		t.Errorf("frame % x", got)
	}
}

// An answer is checked for its CRC, its unit and its function, and an
// exception is told by its code.
func TestAnRTUAnswer(t *testing.T) {
	read := Read{Name: "v", Table: "holding", Type: "u16", Count: 1}
	answer := AppendCRC([]byte{1, 3, 2, 0x12, 0x34})
	if n := RTULength(answer); n != len(answer) {
		t.Errorf("length %d, want %d", n, len(answer))
	}
	if data, err := RTUAnswer(read, 1, answer); err != nil || !bytes.Equal(data, []byte{0x12, 0x34}) {
		t.Errorf("% x %v", data, err)
	}
	if _, err := RTUAnswer(read, 2, answer); err == nil {
		t.Error("the answer of another unit")
	}
	broken := bytes.Clone(answer)
	broken[3]++
	if _, err := RTUAnswer(read, 1, broken); !errors.Is(err, ErrCRC) {
		t.Errorf("a broken CRC: %v", err)
	}
	if err := RTUHead(read, answer[:3]); err != nil {
		t.Errorf("the head of a right answer: %v", err)
	}
	if err := RTUHead(read, []byte{1, 3, 4}); err == nil {
		t.Error("the head of an answer of 4 bytes to a read of 2 passes")
	}
	exception := AppendCRC([]byte{1, 0x83, 2})
	if err := RTUHead(read, exception[:3]); err != nil {
		t.Errorf("the head of an exception: %v", err)
	}
	if RTULength(exception) != 5 {
		t.Errorf("an exception's length %d", RTULength(exception))
	}
	if _, err := RTUAnswer(read, 1, exception); !errors.As(err, new(Exception)) {
		t.Errorf("an exception: %v", err)
	}
}

// A 64-bit value is read from four registers, in the order the read names,
// and a float that is no number is null.
func TestSixtyFourBitValues(t *testing.T) {
	data := []byte{0x3f, 0xf8, 0, 0, 0, 0, 0, 0}
	for _, c := range []struct {
		kind, order string
		data        []byte
		want        any
	}{
		{"f64", "", data, 1.5},
		{"u64", "", data, uint64(0x3ff8000000000000)},
		{"i64", "", []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfe}, int64(-2)},
		{"f64", "cdab", []byte{0, 0, 0, 0, 0, 0, 0x3f, 0xf8}, 1.5},
		{"f64", "badc", []byte{0xf8, 0x3f, 0, 0, 0, 0, 0, 0}, 1.5},
		{"f64", "dcba", []byte{0, 0, 0, 0, 0, 0, 0xf8, 0x3f}, 1.5},
		{"f64", "", []byte{0x7f, 0xf8, 0, 0, 0, 0, 0, 1}, nil},
	} {
		if got := Values(Read{Type: c.kind, Order: c.order, Count: 1}, c.data); got != c.want {
			t.Errorf("%s %s of % x: %v, want %v", c.kind, c.order, c.data, got, c.want)
		}
	}
}
