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
