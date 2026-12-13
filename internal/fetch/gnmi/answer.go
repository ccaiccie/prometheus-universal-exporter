package gnmi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The document a scrape hands the transforms is the answer's leaves, one
// object each, whatever encoding carried them:
//
//	{
//	  "updates": [
//	    {"path": "/interfaces/interface[name=eth0]/state/counters/in-octets",
//	     "name": "in-octets", "keys": {"name": "eth0"}, "value": 1234,
//	     "timestamp": 1700000000000000000}
//	  ],
//	  "deletes": [{"path": "...", "name": "...", "keys": {}, "timestamp": ...}],
//	  "notifications": 1,
//	  "timestamp": 1700000000000000000
//	}
//
// An update's path is its notification's prefix and its own path, written
// as a collector writes one, its keys in the order of their names; name is
// its last element's name, and keys are the keys of its elements, by name
// (gnmiPath.labels). origin and target are there when the answer gives
// them. timestamp is the notification's, in nanoseconds since the epoch,
// and the document's is the latest of them.
//
// A json or json_ietf value is flattened into a leaf for each value under
// it, each with its own path. A member's name drops its module, as
// openconfig-interfaces:interfaces becomes interfaces, since paths write
// names without it. An array of objects is a list: each entry is an element
// whose keys are the entry's members that are neither objects nor arrays,
// such as an interface's name, as OpenConfig and gNMI servers write the
// keys of a list's entry beside its config and state containers; its other
// members are flattened under it. An entry with no object or array member,
// as the IETF models write one, has no container to tell its keys from its
// leaves by: it is one leaf, at the list's element, whose value is the
// entry, an object. An array of anything else is a leaf-list, one leaf
// whose value is the array. A number keeps every digit it was
// written with: json_ietf writes 64-bit integers as strings, which a metric
// value reads as numbers too.

// leaf is an update or a delete as the document holds it.
type leaf struct {
	Path      string            `json:"path"`
	Name      string            `json:"name"`
	Keys      map[string]string `json:"keys"`
	Value     any               `json:"value,omitempty"`
	Origin    string            `json:"origin,omitempty"`
	Target    string            `json:"target,omitempty"`
	Timestamp int64             `json:"timestamp"`
}

// document is the answer as the transforms read it.
type document struct {
	Updates       []leaf `json:"updates"`
	Deletes       []leaf `json:"deletes"`
	Notifications int    `json:"notifications"`
	Timestamp     int64  `json:"timestamp"`
}

// maxLeaves bounds the leaves a document holds, the response limit's
// bound aside: a few bytes of JSON can name many.
const maxLeaves = 1_000_000

// maxDepth bounds the elements of a leaf's path, as maxPathElems bounds a
// path a collector writes: each level of a json value nested in the one
// above it is an element more, and a leaf's path is copied at each.
const maxDepth = 256

// newLeaf is the leaf of path at the time ts of a notification for target.
func newLeaf(p gnmiPath, target string, ts int64, value any) leaf {
	name := ""
	if n := len(p.elems); n > 0 {
		name = p.elems[n-1].name
	}
	return leaf{Path: p.String(), Name: name, Keys: p.labels(), Value: value, Origin: p.origin, Target: target, Timestamp: ts}
}

// answerDocument is the document of an answer's notifications.
func answerDocument(notifications []notification) (*document, error) {
	doc := &document{Updates: []leaf{}, Deletes: []leaf{}, Notifications: len(notifications)}
	for _, n := range notifications {
		doc.Timestamp = max(doc.Timestamp, n.timestamp)
		for _, u := range n.updates {
			p := n.prefix.join(u.path)
			if u.blob == nil {
				// A value of null, as an update without one has, is left
				// out of the leaf (omitempty), and reads as null.
				doc.Updates = append(doc.Updates, newLeaf(p, n.target, n.timestamp, u.value))
				continue
			}
			v, err := jsonValue(u.blob)
			if err != nil {
				return nil, fmt.Errorf("the json value of %s does not parse: %w", p, err)
			}
			if err := flatten(&doc.Updates, p, n.target, n.timestamp, v); err != nil {
				return nil, err
			}
		}
		for _, d := range n.deletes {
			doc.Deletes = append(doc.Deletes, newLeaf(n.prefix.join(d), n.target, n.timestamp, nil))
		}
		if len(doc.Updates)+len(doc.Deletes) > maxLeaves {
			return nil, fmt.Errorf("the answer has more than %d leaves; ask for narrower paths", maxLeaves)
		}
	}
	return doc, nil
}

// jsonValue is a json or json_ietf value, its numbers kept as written.
func jsonValue(b []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	var v any
	err := decoder.Decode(&v)
	return v, err
}

// flatten adds the leaves of v, a json value at p, to out.
func flatten(out *[]leaf, p gnmiPath, target string, ts int64, v any) error {
	if len(*out) > maxLeaves {
		return fmt.Errorf("the answer has more than %d leaves; ask for narrower paths", maxLeaves)
	}
	if len(p.elems) > maxDepth {
		return fmt.Errorf("the json value of %s nests deeper than %d elements", gnmiPath{elems: p.elems[:8]}, maxDepth)
	}
	switch v := v.(type) {
	case map[string]any:
		for _, member := range slices.Sorted(maps.Keys(v)) {
			child := p.child(pathElem{name: unqualified(member)})
			if list, ok := v[member].([]any); ok && entries(list) {
				if err := flattenList(out, child, target, ts, list); err != nil {
					return err
				}
				continue
			}
			if err := flatten(out, child, target, ts, v[member]); err != nil {
				return err
			}
		}
	case []any:
		if entries(v) && len(p.elems) > 0 {
			// The entries of the list the path ends at.
			return flattenList(out, p, target, ts, v)
		}
		*out = append(*out, newLeaf(p, target, ts, v))
	default:
		*out = append(*out, newLeaf(p, target, ts, v))
	}
	return nil
}

// flattenList adds the leaves of the entries of a list whose element is
// p's last, each element keyed by the entry's scalar members.
func flattenList(out *[]leaf, p gnmiPath, target string, ts int64, list []any) error {
	last := p.elems[len(p.elems)-1]
	parent := gnmiPath{origin: p.origin, elems: p.elems[:len(p.elems)-1]}
	for _, entry := range list {
		members := entry.(map[string]any)
		if !slices.ContainsFunc(slices.Collect(maps.Values(members)), container) {
			*out = append(*out, newLeaf(p, target, ts, members))
			continue
		}
		e := pathElem{name: last.name, keys: maps.Clone(last.keys)}
		rest := map[string]any{}
		for member, value := range members {
			if container(value) {
				rest[member] = value
				continue
			}
			if e.keys == nil {
				e.keys = map[string]string{}
			}
			e.keys[unqualified(member)] = scalarText(value)
		}
		if err := flatten(out, parent.child(e), target, ts, rest); err != nil {
			return err
		}
	}
	return nil
}

// container says v is an object or an array.
func container(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

// entries says list is a list's entries: objects, at least one.
func entries(list []any) bool {
	if len(list) == 0 {
		return false
	}
	for _, e := range list {
		if _, ok := e.(map[string]any); !ok {
			return false
		}
	}
	return true
}

// unqualified is a json_ietf member's name without its module.
func unqualified(name string) string {
	if _, local, ok := strings.Cut(name, ":"); ok && local != "" {
		return local
	}
	return name
}

// scalarText is a key's value as text.
func scalarText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}
