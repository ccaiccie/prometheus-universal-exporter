package mongodb

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// BSON (bsonspec.org), as much of it as the commands a scrape sends and
// their answers take. A command is written as a bsonDoc, whose elements keep
// their order: MongoDB reads a command's name from its first element. An
// answer is read into JSON values: documents into maps, arrays into slices,
// numbers into float64 or int64, ObjectIds into their hex, dates into Unix
// seconds, timestamps into their seconds, binary into base64, and what JSON
// cannot hold, NaN and the infinities, decimal128, minKey and maxKey, into
// null.

// bsonDoc is a document to write, its elements in order.
type bsonDoc []bsonElem

type bsonElem struct {
	key   string
	value any
}

// bsonBinary is binary data of subtype 0, as SCRAM's payloads are sent.
type bsonBinary []byte

// errBSON is wrapped by an answer that does not read as BSON.
var errBSON = errors.New("not BSON")

// bsonMaxDepth bounds how deep an answer's documents nest; MongoDB's own
// limit is 100.
const bsonMaxDepth = 128

// encode writes d as a BSON document.
func (d bsonDoc) encode() []byte {
	b := make([]byte, 4, 64)
	for _, e := range d {
		b = appendElem(b, e.key, e.value)
	}
	b = append(b, 0)
	binary.LittleEndian.PutUint32(b, uint32(len(b))) //nolint:gosec // G115: a command is far under 4 GiB
	return b
}

func appendElem(b []byte, key string, value any) []byte {
	name := func(kind byte) []byte { return append(append(append(b, kind), key...), 0) }
	switch v := value.(type) {
	case string:
		b = name(0x02)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(v)+1)) //nolint:gosec // G115: a short string
		return append(append(b, v...), 0)
	case int:
		return binary.LittleEndian.AppendUint32(name(0x10), uint32(int32(v))) //nolint:gosec // G115: the small numbers a command sends
	case int64:
		return binary.LittleEndian.AppendUint64(name(0x12), uint64(v)) //nolint:gosec // G115: the bits of the number
	case bool:
		if v {
			return append(name(0x08), 1)
		}
		return append(name(0x08), 0)
	case bsonDoc:
		return append(name(0x03), v.encode()...)
	case []bsonDoc:
		return append(name(0x04), arrayOf(v).encode()...)
	case []int64:
		return append(name(0x04), arrayOf(v).encode()...)
	case []string:
		return append(name(0x04), arrayOf(v).encode()...)
	case bsonBinary:
		b = binary.LittleEndian.AppendUint32(name(0x05), uint32(len(v))) //nolint:gosec // G115: a short payload
		return append(append(b, 0), v...)
	}
	panic(fmt.Sprintf("bson: cannot write %T", value))
}

// arrayOf is a BSON array of values: a document keyed 0, 1, ….
func arrayOf[T any](values []T) bsonDoc {
	array := make(bsonDoc, len(values))
	for i, v := range values {
		array[i] = bsonElem{strconv.Itoa(i), v}
	}
	return array
}

// decodeBSON reads a whole document into a map.
func decodeBSON(b []byte) (map[string]any, error) {
	r := bsonReader{b: b}
	doc := r.document(0)
	if r.err == nil && r.at != len(b) {
		r.err = fmt.Errorf("%d bytes follow the document, which is %w", len(b)-r.at, errBSON)
	}
	if r.err != nil {
		return nil, r.err
	}
	return doc, nil
}

type bsonReader struct {
	b   []byte
	at  int
	err error
}

func (r *bsonReader) fail(format string, args ...any) {
	if r.err == nil {
		r.err = fmt.Errorf(format+", which is %w", append(args, errBSON)...)
	}
}

func (r *bsonReader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > len(r.b)-r.at {
		r.fail("a value runs past the end of the document")
		return nil
	}
	out := r.b[r.at : r.at+n]
	r.at += n
	return out
}

func (r *bsonReader) uint32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *bsonReader) uint64() uint64 {
	if b := r.take(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

// cstring reads a name, up to its NUL.
func (r *bsonReader) cstring() string {
	if r.err != nil {
		return ""
	}
	end := bytes.IndexByte(r.b[r.at:], 0)
	if end < 0 {
		r.fail("a name has no end")
		return ""
	}
	s := string(r.b[r.at : r.at+end])
	r.at += end + 1
	return strings.ToValidUTF8(s, "�")
}

// str reads a string: its length with its NUL, then it.
func (r *bsonReader) str() string {
	n := int(int32(r.uint32())) //nolint:gosec // G115: the bits of the length
	b := r.take(n)
	if r.err != nil {
		return ""
	}
	if n < 1 || b[n-1] != 0 {
		r.fail("a string is not ended by NUL")
		return ""
	}
	return strings.ToValidUTF8(string(b[:n-1]), "�")
}

// document reads a document whose length comes first.
func (r *bsonReader) document(depth int) map[string]any {
	if depth > bsonMaxDepth {
		r.fail("documents nest more than %d deep", bsonMaxDepth)
		return nil
	}
	start := r.at
	size := int(int32(r.uint32())) //nolint:gosec // G115: the bits of the length
	if r.err != nil || size < 5 || size > len(r.b)-start {
		r.fail("a document's length does not fit it")
		return nil
	}
	end := start + size
	doc := map[string]any{}
	for r.err == nil && r.at < end-1 {
		kind := r.take(1)
		if kind == nil {
			break
		}
		key := r.cstring()
		doc[key] = r.value(kind[0], depth)
	}
	if r.err == nil && (r.at != end-1 || r.b[r.at] != 0) {
		r.fail("a document's elements do not end where its length says")
	}
	r.at = end
	return doc
}

// value reads an element's value of kind.
func (r *bsonReader) value(kind byte, depth int) any {
	switch kind {
	case 0x01:
		f := math.Float64frombits(r.uint64())
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		return f
	case 0x02, 0x0d, 0x0e:
		return r.str()
	case 0x03:
		return r.document(depth + 1)
	case 0x04:
		doc := r.document(depth + 1)
		array := make([]any, 0, len(doc))
		for i := range len(doc) {
			array = append(array, doc[strconv.Itoa(i)])
		}
		return array
	case 0x05:
		n := int(int32(r.uint32())) //nolint:gosec // G115: the bits of the length
		r.take(1)                   // subtype
		return base64.StdEncoding.EncodeToString(r.take(n))
	case 0x06, 0x0a, 0x7f, 0xff:
		return nil
	case 0x07:
		return hex.EncodeToString(r.take(12))
	case 0x08:
		b := r.take(1)
		return b != nil && b[0] != 0
	case 0x09:
		return float64(int64(r.uint64())) / 1000 //nolint:gosec // G115: the bits of the milliseconds
	case 0x0b:
		pattern := r.cstring()
		return "/" + pattern + "/" + r.cstring()
	case 0x0c:
		r.str()
		return hex.EncodeToString(r.take(12))
	case 0x0f:
		start := r.at
		size := int(int32(r.uint32())) //nolint:gosec // G115: the bits of the length
		code := r.str()
		r.document(depth + 1)
		if r.err == nil && r.at != start+size {
			r.fail("code with its scope does not end where its length says")
		}
		return code
	case 0x10:
		return int64(int32(r.uint32())) //nolint:gosec // G115: the bits of the number
	case 0x11:
		return int64(r.uint64() >> 32)
	case 0x12:
		return int64(r.uint64()) //nolint:gosec // G115: the bits of the number
	case 0x13:
		r.take(16)
		return nil
	}
	r.fail("an element is of type %#02x, which BSON has none of", kind)
	return nil
}
