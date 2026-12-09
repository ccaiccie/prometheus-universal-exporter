package decode

import (
	"errors"
	"fmt"
	"math"

	"gopkg.in/yaml.v3"
)

// yamlKnown is what yamlWalk knows of a node before it decodes it.
type yamlKnown struct {
	// mine is whether the walk decodes the node itself: it holds a large
	// mapping, or an alias of something it is in (told as the library tells
	// it), or so much aliasing that the library, handed the node alone,
	// could refuse a document it decodes as a whole.
	mine bool
	// open is whether the node is still being looked through.
	open bool
	// steps is how many nodes the library decodes for it, each alias's as
	// many times as it is written, and aliased how many of those an alias
	// stands for.
	steps, aliased uint64
}

func (k yamlKnown) and(other yamlKnown) yamlKnown {
	return yamlKnown{mine: k.mine || other.mine, steps: yamlPlus(k.steps, other.steps), aliased: yamlPlus(k.aliased, other.aliased)}
}

// alias is what is known of an alias of what k is known of: every node of
// that is decoded for the alias.
func (k yamlKnown) alias() yamlKnown {
	alias := yamlKnown{mine: k.mine, steps: yamlPlus(k.steps, 1), aliased: k.steps}
	alias.mine = alias.mine || alias.aliases()
	return alias
}

// The library refuses a document whose aliases stand for too much of what
// it decodes (decode.go, unmarshal and allowedAliasRatio): past
// yamlAliasedFree nodes decoded for an alias and yamlDecodedFree nodes
// decoded, the share of the first may not be over 99%, falling to 10% from
// 400,000 nodes decoded to 4,000,000.
const (
	yamlAliasedFree = 100
	yamlDecodedFree = 1000
)

func yamlAliasedAllowed(decoded uint64) float64 {
	const low, high = 400000, 4000000
	switch {
	case decoded <= low:
		return 0.99
	case decoded >= high:
		return 0.10
	}
	return 0.99 - 0.89*(float64(decoded-low)/float64(high-low))
}

// aliases reports whether the library, decoding so much apart from the rest
// of the document, could refuse it for its aliases, which the document as a
// whole might not be refused for.
func (k yamlKnown) aliases() bool {
	return k.steps > yamlDecodedFree && k.aliased > yamlAliasedFree
}

// part is what the library counts of this much handed to it inside a node
// made for the purpose: a mapping of some pairs or a sequence of some
// items. The library decodes that node too, so one node more can be the
// one where its count goes over.
func (k yamlKnown) part() yamlKnown {
	k.steps = yamlPlus(k.steps, 1)
	return k
}

// The library's errors that the walk meets itself (decode.go: alias,
// unmarshal, merge, mapping).
var (
	errYAMLAliasing  = errors.New("yaml: document contains excessive aliasing")
	errYAMLMergesMap = errors.New("yaml: map merge requires map or sequence of maps as the value")
)

func yamlHoldsItself(alias *yaml.Node) error {
	return fmt.Errorf("yaml: anchor '%s' value contains itself", alias.Value)
}

// yamlMerges reports whether a key is a merge key, as the library tells it
// (decode.go, isMerge): `<<` written plainly or tagged !!merge, not "<<".
func yamlMerges(key *yaml.Node) bool {
	return key.Kind == yaml.ScalarNode && key.Value == "<<" && (key.Tag == "" || key.Tag == "!" || key.ShortTag() == "!!merge")
}

// yamlKeysAreText reports whether the library decodes mapping n into a
// map[string]any, which it does when every key is text or a merge key
// (decode.go, isStringMap), and into a map[any]any otherwise.
func yamlKeysAreText(n *yaml.Node) bool {
	for i := 0; i < len(n.Content); i += 2 {
		if tag := n.Content[i].ShortTag(); tag != "!!str" && tag != "!!merge" {
			return false
		}
	}
	return true
}

// yamlMap is the map a mapping is decoded into, of the one type or the
// other.
type yamlMap struct {
	text    map[string]any
	general map[any]any
}

func (m *yamlMap) value() any {
	if m.text != nil {
		return m.text
	}
	return m.general
}

// into is what the library is given to fill the map.
func (m *yamlMap) into() any {
	if m.text != nil {
		return &m.text
	}
	return &m.general
}

func (m *yamlMap) set(key, value any) {
	if m.text != nil {
		m.text[key.(string)] = value //nolint:forcetypeassert // the library decoded the key into this map's key type
		return
	}
	m.general[key] = value
}

// merged reports whether a merge leaves key out: the mapping has it, of
// itself or of an earlier merge, or it is the text of the merge key, which
// the library counts among the mapping's own keys.
func (m *yamlMap) merged(key any) bool {
	if key == "<<" {
		return true
	}
	if m.text != nil {
		_, has := m.text[key.(string)] //nolint:forcetypeassert // as in set
		return has
	}
	_, has := m.general[key]
	return has
}

// yamlWalk decodes a document that has a large mapping and no duplicate key
// anywhere, in time linear in it, into what the library decodes it into. It
// decodes only the nodes that hold a large mapping and the few the library
// cannot be handed apart from the rest of the document (yamlKnown.mine). It
// hands every other node to the library, so every scalar, every tag, every
// small collection and every error of those is the library's own:
//
//   - A sequence is the list of its items. Items the walk does not decode
//     are handed to the library yamlLargeMapping at a time, as a sequence
//     of them (sequence). An alias is what it stands for. It is refused as
//     the library refuses it when its target holds the alias itself or when
//     the document's aliases expand to too much.
//   - A mapping is a map of the type the library makes of its keys. Its
//     pairs are handed to the library yamlLargeMapping at a time, as a
//     mapping of those pairs decoded into the same map. So the keys, the
//     values and what an empty value is are the library's, and it compares
//     every two keys of no more than that many. A pair whose value the walk
//     decodes has its key decoded by the library alone.
//   - A merge key is applied after the other pairs, as the library applies
//     it: the merged mappings in their order, each key only if the mapping
//     does not have it yet, and a merged mapping's own merge after its keys.
//     The pairs of a merged mapping are also handed to the library
//     yamlLargeMapping at a time: their keys as one sequence, then the
//     values of the keys the merge gives the mapping as another
//     (mergedTogether).
//
// No mapping here has a duplicate key, so the library's comparing would
// have found nothing. The result is the library's, with two exceptions:
//
//   - For a merge the library decodes the mapping's keys once more, each
//     into any value, and holds them in a table. A key that is a sequence
//     or a mapping, of the mapping or of a merged one, is then read, which
//     it was not among text keys. The library fails with what is wrong in
//     it (`invalid map key`, `cannot decode ... as a !!int`, `anchor ...
//     value contains itself`), or outright (`runtime error: hash of
//     unhashable type`) when it puts it in the table. The walk counts the
//     keys once more and decodes them once. Where it decodes that mapping,
//     it refuses the document with the error it meets in its own order:
//     the key's, as the library refuses it without a merge (`invalid map
//     key`, or `cannot unmarshal !!seq into string` among text keys), a
//     later value's, or the merge's (`map merge requires map or sequence of
//     maps as the value`). The document is refused either way, possibly
//     with another error. In a part handed to the library, the library
//     fails as it did.
//   - The library counts the nodes it decodes one at a time and refuses the
//     document at the node where its aliases stand for too much. The walk
//     counts a part handed to the library at once, by what yamlKnown says
//     of it. For a mapping with a merge key, that is no less than the
//     library counts: the library decodes once more the keys of a mapping with a
//     merge that is not itself merged, and yamlKnown says so of every one.
//     A document is refused for its aliases at the same share of them. But
//     one within a part of that share may be refused where the library
//     decoded it, or decoded where the library refused it.
type yamlWalk struct {
	large int
	hands func(n *yaml.Node)
	// aliases is whether the document has an alias anywhere. If it has
	// none, nothing is counted, since nothing is decoded for an alias, and
	// known holds only the nodes the walk decodes. An entry for every
	// sequence and mapping cost more than a third of decoding a document of
	// small mappings.
	aliases bool
	known   map[*yaml.Node]yamlKnown
	// expanding is the aliases being decoded, as the library keeps them, to
	// tell an anchor that holds itself.
	expanding map[*yaml.Node]bool
	// decoded, aliased and depth are the library's own count of the nodes
	// it decodes, of those decoded for an alias, and of the aliases it is
	// in.
	decoded, aliased uint64
	depth            int
	// problems is the library's list of problems, which do not end the
	// decoding.
	problems []string
	// part is the sequence made of the items handed to the library
	// together, and of the keys and the values of a merged mapping. together
	// holds those while they are handed, and places holds where in their run
	// the values are.
	part     yaml.Node
	together []*yaml.Node
	places   []int
	// null is the value a key is decoded beside, pair the mapping of the
	// two, and oneText and oneGeneral the maps it is decoded into.
	null       yaml.Node
	pair       yaml.Node
	two        [2]*yaml.Node
	oneText    map[string]any
	oneGeneral map[any]any
}

// learn fills known for n and everything under it. An alias is written
// after what it stands for, so that is known already, unless the alias is
// inside it.
func (w *yamlWalk) learn(n *yaml.Node) yamlKnown {
	switch n.Kind {
	case yaml.ScalarNode:
		return yamlKnown{steps: 1}
	case yaml.AliasNode:
		if n.Alias == nil {
			return yamlKnown{steps: 1}
		}
		if n.Alias.Kind == yaml.ScalarNode {
			return yamlKnown{steps: 2, aliased: 1}
		}
		to, read := w.known[n.Alias]
		if !read || to.open {
			// An anchor that holds itself is told by the walk, which every
			// node on the way to this alias is then decoded by.
			return yamlKnown{mine: true, steps: 1}
		}
		return to.alias()
	}
	if w.aliases {
		w.known[n] = yamlKnown{open: true}
	}
	all := yamlKnown{steps: 1}
	var keys yamlKnown
	merges := false
	for i, child := range n.Content {
		known := w.learn(child)
		all = all.and(known)
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			keys = keys.and(known)
			merges = merges || yamlMerges(child)
		}
	}
	if n.Kind == yaml.MappingNode {
		if len(n.Content)/2 > w.large {
			all.mine = true
		}
		if merges {
			// The library decodes the keys of a mapping with a merge once
			// more.
			all.steps, all.aliased = yamlPlus(all.steps, keys.steps), yamlPlus(all.aliased, keys.aliased)
		}
	}
	all.mine = all.mine || all.aliases()
	if all.mine || w.aliases {
		w.known[n] = all
	}
	return all
}

// of is what is known of n: of a sequence or a mapping the walk does not
// decode, in a document without an alias, nothing, which nothing is asked
// of.
func (w *yamlWalk) of(n *yaml.Node) yamlKnown {
	switch n.Kind {
	case yaml.ScalarNode:
		return yamlKnown{steps: 1}
	case yaml.AliasNode:
		if n.Alias == nil || n.Alias.Kind == yaml.AliasNode {
			return yamlKnown{steps: 1}
		}
		return w.of(n.Alias).alias()
	}
	return w.known[n]
}

// count takes the nodes the library decodes for a part of the document into
// its count, and refuses the document as the library does once its aliases
// stand for too much.
func (w *yamlWalk) count(known yamlKnown) error {
	w.decoded = yamlPlus(w.decoded, known.steps)
	if w.depth > 0 {
		w.aliased = yamlPlus(w.aliased, known.steps)
	} else {
		w.aliased = yamlPlus(w.aliased, known.aliased)
	}
	if w.aliased > yamlAliasedFree && w.decoded > yamlDecodedFree && float64(w.aliased)/float64(w.decoded) > yamlAliasedAllowed(w.decoded) {
		return errYAMLAliasing
	}
	return nil
}

func (w *yamlWalk) step() error {
	return w.count(yamlKnown{steps: 1})
}

// library has the library decode n into what out points at. A list of
// problems is kept and the decoding goes on, as the library's does; any
// other error ends it.
func (w *yamlWalk) library(n *yaml.Node, out any) error {
	if w.hands != nil {
		w.hands(n)
	}
	err := n.Decode(out)
	if problems, ok := err.(*yaml.TypeError); ok { //nolint:errorlint // the library returns its list of problems as it is, wrapped in nothing
		w.problems = append(w.problems, problems.Errors...)
		return nil
	}
	return err
}

// value decodes n.
func (w *yamlWalk) value(n *yaml.Node) (any, error) {
	known := w.of(n)
	if !known.mine {
		if err := w.count(known); err != nil {
			return nil, err
		}
		var v any
		err := w.library(n, &v)
		return v, err
	}
	if err := w.step(); err != nil {
		return nil, err
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return nil, nil
		}
		return w.value(n.Content[0])
	case yaml.AliasNode:
		if w.expanding[n] {
			return nil, yamlHoldsItself(n)
		}
		w.expanding[n] = true
		w.depth++
		v, err := w.value(n.Alias)
		w.depth--
		delete(w.expanding, n)
		return v, err
	case yaml.SequenceNode:
		return w.sequence(n)
	case yaml.MappingNode:
		return w.mapping(n)
	}
	var v any
	err := w.library(n, &v)
	return v, err
}

// sequence decodes a sequence the walk decodes itself. An item the walk
// decodes is decoded alone. The items between two such items are handed to
// the library together, yamlLargeMapping at a time, as a sequence of them
// (items). A call of the library for each item, even a scalar, cost several
// times what the item does.
//
// The items are counted one by one as they are taken, as when each was
// handed alone. What the library counts of a part stays under what it could
// refuse the part for (yamlKnown.aliases). An item that alone comes to that
// with the sequence made for it is handed as the node it is.
func (w *yamlWalk) sequence(n *yaml.Node) (any, error) {
	items := make([]any, 0, len(n.Content))
	// held is what is known of the items n.Content[from:i], which the
	// library decodes together.
	from := 0
	var held yamlKnown
	var err error
	for i, item := range n.Content {
		known := w.of(item)
		if known.mine || known.part().aliases() {
			if items, err = w.items(n, from, i, items); err != nil {
				return nil, err
			}
			from, held = i+1, yamlKnown{}
			v, err := w.value(item)
			if err != nil {
				return nil, err
			}
			items = append(items, v)
			continue
		}
		if i-from >= max(w.large, 1) || held.and(known).part().aliases() {
			if items, err = w.items(n, from, i, items); err != nil {
				return nil, err
			}
			from, held = i, yamlKnown{}
		}
		if refused := w.count(known); refused != nil {
			// What the items before it fail with comes first, as it did.
			if _, err = w.items(n, from, i, items); err != nil {
				return nil, err
			}
			return nil, refused
		}
		held = held.and(known)
	}
	if items, err = w.items(n, from, len(n.Content), items); err != nil {
		return nil, err
	}
	return items, nil
}

// items has the library decode the items n.Content[from:to] of sequence n,
// as a sequence of them, and adds them to into. The library makes a list of
// a sequence's items whatever its tag is, and leaves no item out that is
// decoded into any value.
func (w *yamlWalk) items(n *yaml.Node, from, to int, into []any) ([]any, error) {
	if to == from {
		return into, nil
	}
	w.part = yaml.Node{Kind: yaml.SequenceNode, Style: n.Style, Tag: n.Tag, Line: n.Line, Column: n.Column, Content: n.Content[from:to]}
	var decoded []any
	err := w.library(&w.part, &decoded)
	w.part.Content = nil
	return append(into, decoded...), err
}

// mapping decodes a mapping that is not merged into another.
func (w *yamlWalk) mapping(n *yaml.Node) (any, error) {
	m := &yamlMap{}
	if yamlKeysAreText(n) {
		m.text = map[string]any{}
	} else {
		m.general = map[any]any{}
	}
	// held is the pairs n.Content[from:i], which the library decodes
	// together, and what is known of them.
	from := 0
	var held, keys yamlKnown
	var merge *yaml.Node
	hand := func(to int) error {
		if to == from {
			return nil
		}
		part := yaml.Node{Kind: yaml.MappingNode, Style: n.Style, Tag: n.Tag, Line: n.Line, Column: n.Column, Content: n.Content[from:to]}
		err := w.count(held)
		held = yamlKnown{}
		if err != nil {
			return err
		}
		return w.library(&part, m.into())
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		ofKey, ofValue := w.of(key), w.of(value)
		keys = keys.and(ofKey)
		pair := ofKey.and(ofValue)
		isMerge := yamlMerges(key)
		if isMerge || pair.mine || pair.part().aliases() {
			if err := hand(i); err != nil {
				return nil, err
			}
			from = i + 2
			if isMerge {
				merge = value
				continue
			}
			name, good, err := w.key(key, m, n)
			if err != nil {
				return nil, err
			}
			if !good {
				continue
			}
			v, err := w.value(value)
			if err != nil {
				return nil, err
			}
			m.set(name, v)
			continue
		}
		if (i-from)/2 >= max(w.large, 1) || held.and(pair).part().aliases() {
			if err := hand(i); err != nil {
				return nil, err
			}
			from = i
		}
		held = held.and(pair)
	}
	if err := hand(len(n.Content) &^ 1); err != nil {
		return nil, err
	}
	if merge != nil {
		// The library decodes the mapping's keys once more, to know which a
		// merge may not replace: those are the keys of the map, and the
		// merge key's own text.
		if err := w.count(keys); err != nil {
			return nil, err
		}
		if err := w.merge(merge, m); err != nil {
			return nil, err
		}
	}
	return m.value(), nil
}

// key decodes the key of a pair of mapping n into the key type of m, which
// the library does: a key it does not decode, as a null among text keys, is
// not good, and its pair is left out.
func (w *yamlWalk) key(key *yaml.Node, m *yamlMap, n *yaml.Node) (name any, good bool, err error) {
	known := w.of(key)
	if !known.mine && !known.part().aliases() {
		if err := w.count(known); err != nil {
			return nil, false, err
		}
		// Decoded as the one key of a mapping, beside a value that is
		// nothing: the map then holds the key, if it is good.
		w.two = [2]*yaml.Node{key, &w.null}
		w.pair = yaml.Node{Kind: yaml.MappingNode, Style: n.Style, Tag: n.Tag, Line: n.Line, Column: n.Column, Content: w.two[:]}
		if m.text != nil {
			if w.oneText == nil {
				w.oneText = map[string]any{}
			}
			err = w.library(&w.pair, &w.oneText)
			for k := range w.oneText {
				name, good = k, true
			}
			clear(w.oneText)
			return name, good, err
		}
		if w.oneGeneral == nil {
			w.oneGeneral = map[any]any{}
		}
		err = w.library(&w.pair, &w.oneGeneral)
		for k := range w.oneGeneral {
			name, good = k, true
		}
		clear(w.oneGeneral)
		return name, good, err
	}
	// A key that holds a large mapping, or so much that the library could
	// refuse the mapping made for it for its aliases, is a sequence or a
	// mapping, which is no key.
	if m.text == nil {
		v, err := w.value(key)
		if err != nil {
			return nil, false, err
		}
		return nil, false, fmt.Errorf("yaml: invalid map key: %#v", v)
	}
	// Among text keys the library lists it as a problem without reading
	// what is in it, which a node of its kind, tag and line that holds
	// nothing is listed as too.
	if err := w.step(); err != nil {
		return nil, false, err
	}
	if key.Kind == yaml.AliasNode {
		if w.expanding[key] {
			return nil, false, yamlHoldsItself(key)
		}
		w.depth++
		err := w.step()
		w.depth--
		if err != nil {
			return nil, false, err
		}
		key = key.Alias
	}
	empty := yaml.Node{Kind: key.Kind, Style: key.Style, Tag: key.Tag, Value: key.Value, Line: key.Line, Column: key.Column}
	var text string
	return nil, false, w.library(&empty, &text)
}

// merge merges what a merge key's value names into m (decode.go, merge).
func (w *yamlWalk) merge(merge *yaml.Node, m *yamlMap) error {
	mapping := func(n *yaml.Node) bool {
		if n.Kind == yaml.AliasNode {
			return n.Alias == nil || n.Alias.Kind == yaml.MappingNode
		}
		return n.Kind == yaml.MappingNode
	}
	switch merge.Kind {
	case yaml.MappingNode, yaml.AliasNode:
		if !mapping(merge) {
			return errYAMLMergesMap
		}
		return w.merged(merge, m)
	case yaml.SequenceNode:
		for _, item := range merge.Content {
			if !mapping(item) {
				return errYAMLMergesMap
			}
			if err := w.merged(item, m); err != nil {
				return err
			}
		}
		return nil
	}
	return errYAMLMergesMap
}

// merged decodes mapping n, or the mapping alias n stands for, into m as a
// mapping merged into it. A key m already has is left out, and its value is
// not decoded.
//
// The pairs are decoded a run at a time wherever the library can be handed
// them together (mergedRun, mergedTogether). Elsewhere they are decoded one
// at a time, with a call of the library for the key and one for the value.
// Measured on a merge of a mapping of 20,000 keys, a merged pair cost 540
// bytes in ten allocations and 1.5 µs one at a time. In runs it costs 230
// bytes in four and 0.6 µs. A pair of the mapping itself is 320 bytes in
// four and 0.9 µs.
func (w *yamlWalk) merged(n *yaml.Node, m *yamlMap) error {
	if err := w.step(); err != nil {
		return err
	}
	if n.Kind == yaml.AliasNode {
		if w.expanding[n] {
			return yamlHoldsItself(n)
		}
		alias := n
		w.expanding[alias] = true
		w.depth++
		defer func() {
			w.depth--
			delete(w.expanding, alias)
		}()
		n = n.Alias
		if err := w.step(); err != nil {
			return err
		}
	}
	var merge *yaml.Node
	// alone is where the pairs end that are decoded one at a time because
	// their run could not be decoded together.
	alone := 0
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		if yamlMerges(key) {
			merge = value
			continue
		}
		if i >= alone {
			to := w.mergedRun(n, i)
			if to > i {
				together, err := w.mergedTogether(n, i, to, m)
				if err != nil {
					return err
				}
				if together {
					i = to - 2
					continue
				}
			}
			alone = to
		}
		name, good, err := w.key(key, m, n)
		if err != nil {
			return err
		}
		if !good || m.merged(name) {
			continue
		}
		v, err := w.value(value)
		if err != nil {
			return err
		}
		m.set(name, v)
	}
	if merge != nil {
		return w.merge(merge, m)
	}
	return nil
}

// mergedRun is the end of the run of pairs of merged mapping n that starts
// at pair n.Content[from] and that the library can be handed together. The
// run has no more pairs than a part of a large mapping has. Each key is a
// scalar and no merge key, so the keys alone are never more than the library
// decodes without counting their aliases. Each value is one the walk does
// not decode and the library could not refuse alone in a part made for it.
// The run is empty where the first pair is not such a pair.
func (w *yamlWalk) mergedRun(n *yaml.Node, from int) int {
	to := from
	for ; to+1 < len(n.Content) && (to-from)/2 < max(w.large, 1); to += 2 {
		if key := n.Content[to]; key.Kind != yaml.ScalarNode || yamlMerges(key) {
			break
		}
		if known := w.of(n.Content[to+1]); known.mine || known.part().aliases() {
			break
		}
	}
	return to
}

// mergedTogether decodes the pairs n.Content[from:to] of merged mapping n,
// a run as mergedRun finds it, into m. It takes two calls of the library,
// where decoding one pair at a time takes two for each pair: the keys as a
// sequence, into the key type of m, then the values of the keys m does not
// have, as another sequence. It reports whether it did. It did not, and
// nothing came of it, where a key is not decoded the way the library
// silently decodes a key of that type: a null among text keys, which the
// library leaves out, or a tag the key does not fit. The pairs of the run
// are then decoded one at a time, with whatever that makes of such a key
// where it stands among the others.
//
// The result is what one pair at a time gives. A key is decoded into the
// same type by the same library code, as an item of a sequence of that type
// and not as the one key of a mapping, and a value into any value either
// way. The library makes a list of a sequence's items whatever they are and
// leaves out none decoded into any value. Each key and value taken is
// counted where it stands, in the order of the pairs. What the values before
// it fail with comes before a refusal for the aliases, as when each was
// handed alone. What the library counts of the values handed together stays
// under what it could refuse them for (yamlKnown.aliases). A key the merge
// gives the mapping is put in the map as it is taken, before its value is
// decoded. So a later key of the run that decodes into the same key, as 1
// and 0x1 do, is left out as before. The exception is a key that is `.nan`,
// which equals no key of a map, itself included: it is put there once, with
// its value.
func (w *yamlWalk) mergedTogether(n *yaml.Node, from, to int, m *yamlMap) (bool, error) {
	w.together = w.together[:0]
	for i := from; i < to; i += 2 {
		w.together = append(w.together, n.Content[i])
	}
	w.part = yaml.Node{Kind: yaml.SequenceNode, Line: n.Line, Column: n.Column, Content: w.together}
	if w.hands != nil {
		w.hands(&w.part)
	}
	// What the library fails with here is not the document's error yet:
	// decoding the pairs one at a time meets it where it stands among them.
	var text []string
	var general []any
	var decoded bool
	if m.text != nil {
		decoded = w.part.Decode(&text) == nil && len(text) == len(w.together)
	} else {
		decoded = w.part.Decode(&general) == nil && len(general) == len(w.together)
	}
	w.part.Content = nil
	if !decoded {
		return false, nil
	}
	w.together, w.places = w.together[:0], w.places[:0]
	// hand has the library decode the values kept, and puts each in the map
	// at its key.
	hand := func() error {
		if len(w.together) == 0 {
			return nil
		}
		w.part = yaml.Node{Kind: yaml.SequenceNode, Line: n.Line, Column: n.Column, Content: w.together}
		var values []any
		err := w.library(&w.part, &values)
		w.part.Content = nil
		for at, v := range values {
			if m.text != nil {
				m.text[text[w.places[at]]] = v
			} else {
				m.general[general[w.places[at]]] = v
			}
		}
		w.together, w.places = w.together[:0], w.places[:0]
		return err
	}
	// held is what is known of the values kept.
	var held yamlKnown
	for i := from; i < to; i += 2 {
		place := (i - from) / 2
		refused := w.step()
		taken := false
		switch {
		case refused != nil:
		case m.text != nil:
			name := text[place]
			if _, has := m.text[name]; !has && name != "<<" {
				m.text[name], taken = nil, true
			}
		default:
			name := general[place]
			if taken = !m.merged(name); taken {
				if number, is := name.(float64); !is || !math.IsNaN(number) {
					m.general[name] = nil
				}
			}
		}
		if taken {
			known := w.of(n.Content[i+1])
			if held.and(known).part().aliases() {
				if err := hand(); err != nil {
					return true, err
				}
				held = yamlKnown{}
			}
			if refused = w.count(known); refused == nil {
				held = held.and(known)
				w.together, w.places = append(w.together, n.Content[i+1]), append(w.places, place)
			}
		}
		if refused != nil {
			// What the values before it fail with comes first, as it did.
			if err := hand(); err != nil {
				return true, err
			}
			return true, refused
		}
	}
	return true, hand()
}
