package pagekit

import (
	"net/url"
	"slices"
	"sort"
)

// Param is a query parameter, as a form sends it again in a hidden input.
type Param struct {
	Name, Value string
}

// OtherParams are the parameters of query but those named, in name order,
// each value of one given more than once: what a form of the page sends
// again beside its own fields, so that submitting it keeps the page's other
// settings, such as refresh or filter.
func OtherParams(query url.Values, own ...string) []Param {
	names := make([]string, 0, len(query))
	for name := range query {
		if !slices.Contains(own, name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var out []Param
	for _, name := range names {
		for _, value := range query[name] {
			out = append(out, Param{Name: name, Value: value})
		}
	}
	return out
}
