package gnmi

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// A gNMI path as a collector writes it, after the gNMI path conventions
// (gnmi-path-conventions.md): elements separated by /, each a name and its
// keys in brackets, such as /interfaces/interface[name=eth0]/state; an
// origin before the first /, as openconfig:/interfaces. Inside a key's value
// a ] or a \ is escaped with \, and a / needs no escape; in an element's
// name a /, a [ or a \ is. * and ... are written as they are, the
// wildcards a server takes.

// gnmiPath is a parsed path: its origin and its elements.
type gnmiPath struct {
	origin string
	elems  []pathElem
}

// pathElem is an element of a path: its name and its keys.
type pathElem struct {
	name string
	keys map[string]string
}

// maxPathElems bounds the elements of a path a collector writes.
const maxPathElems = 64

// parsePath reads a path written as a collector writes one. "/" is the
// root, a path of no element.
func parsePath(text string) (gnmiPath, error) {
	var p gnmiPath
	if i := strings.Index(text, ":/"); i >= 0 && !strings.ContainsAny(text[:i], "/[") {
		p.origin, text = text[:i], text[i+1:]
	}
	if text == "" {
		return p, errors.New("is empty; write a path from the root, such as /interfaces/interface[name=eth0]/state/counters, or / for all")
	}
	if !strings.HasPrefix(text, "/") {
		return p, errors.New("does not begin with /; write it from the root, such as /interfaces/interface[name=eth0]/state/counters")
	}
	for i := 0; i < len(text); {
		// text[i] is the / before an element.
		i++
		if i == len(text) {
			if len(p.elems) > 0 {
				return p, errors.New("ends with /; leave the last / out")
			}
			break
		}
		var e pathElem
		var name strings.Builder
		for i < len(text) && text[i] != '/' && text[i] != '[' {
			if text[i] == '\\' && i+1 < len(text) {
				i++
			}
			name.WriteByte(text[i])
			i++
		}
		e.name = name.String()
		if e.name == "" {
			return p, fmt.Errorf("has an element with no name at byte %d; an element is a name, and its keys in brackets after it", i)
		}
		for i < len(text) && text[i] == '[' {
			key, value, next, err := readKey(text, i)
			if err != nil {
				return p, err
			}
			if e.keys == nil {
				e.keys = map[string]string{}
			}
			if _, twice := e.keys[key]; twice {
				return p, fmt.Errorf("gives the element %s the key %s twice", e.name, key)
			}
			e.keys[key] = value
			i = next
		}
		if i < len(text) && text[i] != '/' {
			return p, fmt.Errorf("has %q after the keys of %s; a key is [name=value], and the next element follows a /", text[i:], e.name)
		}
		p.elems = append(p.elems, e)
		if len(p.elems) > maxPathElems {
			return p, fmt.Errorf("has more than %d elements", maxPathElems)
		}
	}
	return p, nil
}

// readKey reads the key [name=value] that begins at text[i], returning it
// and where what follows it begins.
func readKey(text string, i int) (key, value string, next int, err error) {
	i++
	eq := strings.IndexByte(text[i:], '=')
	if eq < 0 {
		return "", "", 0, fmt.Errorf("has a key with no = at byte %d; a key is [name=value]", i)
	}
	key = text[i : i+eq]
	if key == "" || strings.ContainsAny(key, "[]/") {
		return "", "", 0, fmt.Errorf("has a key named %q at byte %d; a key is [name=value]", key, i)
	}
	i += eq + 1
	var b strings.Builder
	for ; i < len(text); i++ {
		switch c := text[i]; {
		case c == '\\' && i+1 < len(text):
			i++
			b.WriteByte(text[i])
		case c == ']':
			return key, b.String(), i + 1, nil
		default:
			b.WriteByte(c)
		}
	}
	return "", "", 0, fmt.Errorf("has the key %s with no ] to end it", key)
}

// join is p's elements followed by q's: a notification's prefix and an
// update's path. q's origin wins when it has one.
func (p gnmiPath) join(q gnmiPath) gnmiPath {
	out := gnmiPath{origin: p.origin, elems: append(slices.Clone(p.elems), q.elems...)}
	if q.origin != "" {
		out.origin = q.origin
	}
	return out
}

// child is p with one more element.
func (p gnmiPath) child(e pathElem) gnmiPath {
	return gnmiPath{origin: p.origin, elems: append(slices.Clone(p.elems), e)}
}

// keyEscaper escapes a key's value, and nameEscaper an element's name, as
// a path writes them, so that parsePath reads what String writes.
var (
	keyEscaper  = strings.NewReplacer(`\`, `\\`, "]", `\]`)
	nameEscaper = strings.NewReplacer(`\`, `\\`, "/", `\/`, "[", `\[`)
)

// String writes p as a collector writes a path, its keys in the order of
// their names: /a/b[k=v]/c, or / for the root. The origin is not written;
// an update says it apart.
func (p gnmiPath) String() string {
	if len(p.elems) == 0 {
		return "/"
	}
	var b strings.Builder
	for _, e := range p.elems {
		b.WriteByte('/')
		b.WriteString(nameEscaper.Replace(e.name))
		for _, k := range slices.Sorted(maps.Keys(e.keys)) {
			b.WriteByte('[')
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(keyEscaper.Replace(e.keys[k]))
			b.WriteByte(']')
		}
	}
	return b.String()
}

// labels are the keys of p's elements, by name. A name two elements key
// by, such as the name of an interface and of a component, is the first
// element's, and the later one's is <element>_<name>, so neither is lost.
func (p gnmiPath) labels() map[string]string {
	out := map[string]string{}
	for _, e := range p.elems {
		for _, k := range slices.Sorted(maps.Keys(e.keys)) {
			name := k
			if _, taken := out[name]; taken {
				name = e.name + "_" + k
			}
			out[name] = e.keys[k]
		}
	}
	return out
}
