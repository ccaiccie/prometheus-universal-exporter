package mongodb

import "testing"

// FuzzDecodeBSONReadsAnyDocument holds decodeBSON to any bytes: it reads
// a document or refuses it, never panicking
// (go test -run=^$ -fuzz=FuzzDecodeBSONReadsAnyDocument ./internal/fetch/mongodb).
func FuzzDecodeBSONReadsAnyDocument(f *testing.F) {
	f.Add([]byte{0x05, 0, 0, 0, 0})
	f.Add([]byte{0x16, 0, 0, 0, 0x02, 'h', 'e', 'l', 'l', 'o', 0, 0x06, 0, 0, 0, 'w', 'o', 'r', 'l', 'd', 0, 0})
	f.Add([]byte{0x14, 0, 0, 0, 0x03, 'a', 0, 0x0c, 0, 0, 0, 0x10, 'b', 0, 1, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = decodeBSON(b)
	})
}
