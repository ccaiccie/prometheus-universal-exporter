package gnmi

import (
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"

	"google.golang.org/protobuf/encoding/protowire"
)

// The messages of gnmi.proto the type sends and reads, encoded and decoded
// by hand with protowire, so the type needs no generated code: GetRequest,
// GetResponse and what they hold. The field numbers are gnmi.proto's
// (github.com/openconfig/gnmi, proto/gnmi/gnmi.proto); a field the type
// does not know is passed over, as protobuf has it.

// The Encoding enum's values.
var encodings = map[string]int{"json": 0, "bytes": 1, "proto": 2, "ascii": 3, "json_ietf": 4}

// The GetRequest.DataType enum's values.
var dataTypes = map[string]int{"all": 0, "config": 1, "state": 2, "operational": 3}

// getRequest is a GetRequest: prefix 1, path 2, type 3, encoding 5.
func getRequest(prefix *gnmiPath, target string, paths []gnmiPath, dataType, encoding int) []byte {
	var b []byte
	if prefix != nil || target != "" {
		p := gnmiPath{}
		if prefix != nil {
			p = *prefix
		}
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendBytes(b, encodePath(p, target))
	}
	for _, p := range paths {
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendBytes(b, encodePath(p, ""))
	}
	if dataType != 0 {
		b = protowire.AppendTag(b, 3, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(dataType)) // #nosec G115 -- 0 to 3
	}
	if encoding != 0 {
		b = protowire.AppendTag(b, 5, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(encoding)) // #nosec G115 -- 0 to 4
	}
	return b
}

// encodePath is a Path: origin 2, elem 3, target 4; a PathElem is name 1
// and the key map 2, whose entries are key 1 and value 2.
func encodePath(p gnmiPath, target string) []byte {
	var b []byte
	if p.origin != "" {
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendString(b, p.origin)
	}
	for _, e := range p.elems {
		var elem []byte
		elem = protowire.AppendTag(elem, 1, protowire.BytesType)
		elem = protowire.AppendString(elem, e.name)
		for _, k := range slices.Sorted(maps.Keys(e.keys)) {
			var entry []byte
			entry = protowire.AppendTag(entry, 1, protowire.BytesType)
			entry = protowire.AppendString(entry, k)
			entry = protowire.AppendTag(entry, 2, protowire.BytesType)
			entry = protowire.AppendString(entry, e.keys[k])
			elem = protowire.AppendTag(elem, 2, protowire.BytesType)
			elem = protowire.AppendBytes(elem, entry)
		}
		b = protowire.AppendTag(b, 3, protowire.BytesType)
		b = protowire.AppendBytes(b, elem)
	}
	if target != "" {
		b = protowire.AppendTag(b, 4, protowire.BytesType)
		b = protowire.AppendString(b, target)
	}
	return b
}

// notification is a Notification: timestamp 1, prefix 2, update 4, delete 5.
type notification struct {
	timestamp int64
	prefix    gnmiPath
	target    string
	updates   []update
	deletes   []gnmiPath
}

// update is an Update: path 1, value 2 (the deprecated Value), val 3.
type update struct {
	path  gnmiPath
	value any
	// blob is a json or json_ietf value, to be flattened under path.
	blob []byte
}

// errMalformed is an answer that is no GetResponse.
var errMalformed = errors.New("the answer is no gNMI GetResponse")

// fields calls each for every field of b, its number, wire type and value:
// the varint, the fixed number, or the bytes of a length-delimited field.
func fields(b []byte, each func(num protowire.Number, typ protowire.Type, v uint64, data []byte) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return errMalformed
		}
		b = b[n:]
		var v uint64
		var data []byte
		switch typ {
		case protowire.VarintType:
			v, n = protowire.ConsumeVarint(b)
		case protowire.Fixed32Type:
			var v32 uint32
			v32, n = protowire.ConsumeFixed32(b)
			v = uint64(v32)
		case protowire.Fixed64Type:
			v, n = protowire.ConsumeFixed64(b)
		case protowire.BytesType:
			data, n = protowire.ConsumeBytes(b)
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			return errMalformed
		}
		b = b[n:]
		if err := each(num, typ, v, data); err != nil {
			return err
		}
	}
	return nil
}

// getResponse reads a GetResponse: notification 1, and the deprecated
// error 2, which fails the scrape. Its updates and deletes are held to
// maxLeaves as they are read: an empty one takes two bytes of the answer,
// and many times that once read.
func getResponse(b []byte) ([]notification, error) {
	var out []notification
	leaves := 0
	err := fields(b, func(num protowire.Number, typ protowire.Type, _ uint64, data []byte) error {
		switch {
		case num == 1 && typ == protowire.BytesType:
			n, err := readNotification(data, &leaves)
			if err != nil {
				return err
			}
			out = append(out, n)
		case num == 2 && typ == protowire.BytesType:
			return answerError(data)
		}
		return nil
	})
	return out, err
}

// answerError is the deprecated Error of a GetResponse: code 1, message 2.
func answerError(b []byte) error {
	var code uint64
	var message string
	_ = fields(b, func(num protowire.Number, typ protowire.Type, v uint64, data []byte) error {
		switch {
		case num == 1 && typ == protowire.VarintType:
			code = v
		case num == 2 && typ == protowire.BytesType:
			message = string(data)
		}
		return nil
	})
	return fmt.Errorf("the server answered with an error, code %d: %s", code, message)
}

// errTooManyLeaves is an answer of more than maxLeaves updates and deletes.
var errTooManyLeaves = fmt.Errorf("the answer has more than %d leaves; ask for narrower paths", maxLeaves)

// readNotification reads a Notification, counting its updates and deletes
// in leaves, which may not pass maxLeaves.
func readNotification(b []byte, leaves *int) (notification, error) {
	var n notification
	err := fields(b, func(num protowire.Number, typ protowire.Type, v uint64, data []byte) error {
		var err error
		if (num == 4 || num == 5) && typ == protowire.BytesType {
			if *leaves++; *leaves > maxLeaves {
				return errTooManyLeaves
			}
		}
		switch {
		case num == 1 && typ == protowire.VarintType:
			n.timestamp = int64(v) // #nosec G115 -- an int64 field
		case num == 2 && typ == protowire.BytesType:
			n.prefix, n.target, err = readPath(data)
		case num == 4 && typ == protowire.BytesType:
			var u update
			if u, err = readUpdate(data); err == nil {
				n.updates = append(n.updates, u)
			}
		case num == 5 && typ == protowire.BytesType:
			var p gnmiPath
			if p, _, err = readPath(data); err == nil {
				n.deletes = append(n.deletes, p)
			}
		}
		return err
	})
	return n, err
}

// readPath reads a Path: element 1, the deprecated string elements, origin
// 2, elem 3 and target 4.
func readPath(b []byte) (gnmiPath, string, error) {
	var p gnmiPath
	var target string
	var legacy []string
	err := fields(b, func(num protowire.Number, typ protowire.Type, _ uint64, data []byte) error {
		if typ != protowire.BytesType {
			return nil
		}
		switch num {
		case 1:
			legacy = append(legacy, string(data))
		case 2:
			p.origin = string(data)
		case 3:
			e, err := readElem(data)
			if err != nil {
				return err
			}
			p.elems = append(p.elems, e)
		case 4:
			target = string(data)
		}
		return nil
	})
	if len(p.elems) == 0 {
		for _, name := range legacy {
			p.elems = append(p.elems, pathElem{name: name})
		}
	}
	return p, target, err
}

func readElem(b []byte) (pathElem, error) {
	var e pathElem
	err := fields(b, func(num protowire.Number, typ protowire.Type, _ uint64, data []byte) error {
		if typ != protowire.BytesType {
			return nil
		}
		switch num {
		case 1:
			e.name = string(data)
		case 2:
			var key, value string
			if err := fields(data, func(num protowire.Number, typ protowire.Type, _ uint64, data []byte) error {
				if typ == protowire.BytesType && num == 1 {
					key = string(data)
				} else if typ == protowire.BytesType && num == 2 {
					value = string(data)
				}
				return nil
			}); err != nil {
				return err
			}
			if e.keys == nil {
				e.keys = map[string]string{}
			}
			e.keys[key] = value
		}
		return nil
	})
	return e, err
}

// readUpdate reads an Update, its value from val, or from the deprecated
// value when it has no val.
func readUpdate(b []byte) (update, error) {
	var u update
	var typed, legacy []byte
	hasTyped := false
	err := fields(b, func(num protowire.Number, typ protowire.Type, _ uint64, data []byte) error {
		if typ != protowire.BytesType {
			return nil
		}
		var err error
		switch num {
		case 1:
			u.path, _, err = readPath(data)
		case 2:
			legacy = data
		case 3:
			typed, hasTyped = data, true
		}
		return err
	})
	if err != nil {
		return u, err
	}
	switch {
	case hasTyped:
		u.value, u.blob, err = typedValue(typed, 0)
	case legacy != nil:
		u.value, u.blob, err = legacyValue(legacy)
	}
	return u, err
}

// maxLeafListDepth bounds leaf-lists of leaf-lists, which gNMI does not
// make, so a malformed answer cannot recurse without end.
const maxLeafListDepth = 4

// typedValue reads a TypedValue: the value as the answer document holds it,
// or the bytes of a json or json_ietf value, which are flattened apart.
//   - string 1, ascii 12: a string;
//   - int 2, uint 3, double 14, float 6: a number; NaN and the infinities,
//     which JSON has no number for, as the strings "NaN", "+Inf" and "-Inf";
//   - bool 4: a boolean;
//   - decimal 7: a number, digits over 10 to its precision;
//   - leaflist 8: an array of its elements;
//   - bytes 5, proto 13: the bytes in base64;
//   - any 9: {"type_url", "value"}, the value in base64;
//   - json 10, json_ietf 11: flattened.
func typedValue(b []byte, depth int) (value any, blob []byte, err error) {
	err = fields(b, func(num protowire.Number, typ protowire.Type, v uint64, data []byte) error {
		switch {
		case (num == 1 || num == 12) && typ == protowire.BytesType:
			value = string(data)
		case num == 2 && typ == protowire.VarintType:
			value = int64(v) // #nosec G115 -- an int64 field
		case num == 3 && typ == protowire.VarintType:
			value = v
		case num == 4 && typ == protowire.VarintType:
			value = v != 0
		case (num == 5 || num == 13) && typ == protowire.BytesType:
			value = base64.StdEncoding.EncodeToString(data)
		case num == 6 && typ == protowire.Fixed32Type:
			value = number(float64(math.Float32frombits(uint32(v)))) // #nosec G115 -- a fixed32 field
		case num == 14 && typ == protowire.Fixed64Type:
			value = number(math.Float64frombits(v))
		case num == 7 && typ == protowire.BytesType:
			value = decimal(data)
		case num == 8 && typ == protowire.BytesType:
			if depth >= maxLeafListDepth {
				return errMalformed
			}
			list := []any{}
			if err := fields(data, func(num protowire.Number, typ protowire.Type, _ uint64, element []byte) error {
				if num != 1 || typ != protowire.BytesType {
					return nil
				}
				v, nested, err := typedValue(element, depth+1)
				if err == nil && nested != nil {
					v, err = jsonValue(nested)
				}
				list = append(list, v)
				return err
			}); err != nil {
				return err
			}
			value = list
		case num == 9 && typ == protowire.BytesType:
			value = anyValue(data)
		case (num == 10 || num == 11) && typ == protowire.BytesType:
			blob = data
		}
		return nil
	})
	return value, blob, err
}

// number is f as the document holds it: a number, or a string for what
// JSON has no number for.
func number(f float64) any {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "+Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	}
	return f
}

// decimal reads a Decimal64: digits 1, precision 2.
func decimal(b []byte) any {
	var digits int64
	var precision uint64
	_ = fields(b, func(num protowire.Number, typ protowire.Type, v uint64, _ []byte) error {
		switch {
		case num == 1 && typ == protowire.VarintType:
			digits = int64(v) // #nosec G115 -- an int64 field
		case num == 2 && typ == protowire.VarintType:
			precision = v
		}
		return nil
	})
	f, err := strconv.ParseFloat(strconv.FormatInt(digits, 10)+"e-"+strconv.FormatUint(precision, 10), 64)
	if err != nil {
		return number(math.NaN())
	}
	return f
}

// anyValue reads a google.protobuf.Any: type_url 1, value 2.
func anyValue(b []byte) map[string]any {
	out := map[string]any{"type_url": "", "value": ""}
	_ = fields(b, func(num protowire.Number, typ protowire.Type, _ uint64, data []byte) error {
		switch {
		case num == 1 && typ == protowire.BytesType:
			out["type_url"] = string(data)
		case num == 2 && typ == protowire.BytesType:
			out["value"] = base64.StdEncoding.EncodeToString(data)
		}
		return nil
	})
	return out
}

// legacyValue reads the deprecated Value: value 1, bytes in the encoding
// type 2 names. JSON and JSON_IETF are flattened, ASCII is a string, and
// BYTES and PROTO are the bytes in base64.
func legacyValue(b []byte) (any, []byte, error) {
	var data []byte
	var encoding uint64
	err := fields(b, func(num protowire.Number, typ protowire.Type, v uint64, bytes []byte) error {
		switch {
		case num == 1 && typ == protowire.BytesType:
			data = bytes
		case num == 2 && typ == protowire.VarintType:
			encoding = v
		}
		return nil
	})
	switch encoding {
	case 0, 4:
		if data == nil {
			data = []byte("null")
		}
		return nil, data, err
	case 3:
		return string(data), nil, err
	}
	return base64.StdEncoding.EncodeToString(data), nil, err
}
