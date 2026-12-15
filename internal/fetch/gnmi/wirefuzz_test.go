package gnmi

import "testing"

// FuzzGetResponseReadsAnyAnswer holds getResponse to any bytes: it reads
// the notifications or refuses the answer, never panicking
// (go test -run=^$ -fuzz=FuzzGetResponseReadsAnyAnswer ./internal/fetch/gnmi).
func FuzzGetResponseReadsAnyAnswer(f *testing.F) {
	f.Add([]byte{0x0a, 0x0e, 0x08, 0x01, 0x22, 0x0a, 0x0a, 0x04, 0x0a, 0x02, 0x0a, 0x00, 0x12, 0x02, 0x18, 0x05})
	f.Add([]byte{0x12, 0x05, 0x08, 0x03, 0x12, 0x01, 'x'})
	f.Add([]byte(`{"a":1}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = getResponse(b)
		_, _ = jsonValue(b)
		_, _, _ = typedValue(b, 0)
	})
}
