package config

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// What the pages show of the static target file's discovery: each source of
// its discovered_targets entries, what the last expansion in force left out,
// and which entry or rule made each target.

// DiscoverySourceStatus is a dns_sd source of the static target file as
// the pages show it: a discovered_targets entry's, or an observer, which
// the rules read.
type DiscoverySourceStatus struct {
	Name string `json:"name"`
	// Entry is the entry the source is of, "" for an observer, and ReadBy
	// the rules that read an observer, in file order.
	Entry  string   `json:"entry,omitempty"`
	ReadBy []string `json:"read_by,omitempty"`
	// Names and Type are its lookup: the names asked, and the record type,
	// SRV, A or AAAA.
	Names []string `json:"names"`
	Type  string   `json:"type"`
	// Found are the targets, or an observer's endpoints, of its last
	// answer, Answered whether it gave one, and LastSuccess when.
	Found       int    `json:"found"`
	Answered    bool   `json:"answered"`
	LastSuccess string `json:"last_success,omitempty"`
	// Successes and Failures count its asks, and LastError is its last
	// failure's text, with what reads as a credential masked, while it has
	// not answered since: a source failing keeps its last answer.
	Successes uint64 `json:"successes"`
	Failures  uint64 `json:"failures"`
	LastError string `json:"last_error,omitempty"`
	// RefreshSeconds is how often it is asked, and Refresh the same as a
	// Go duration, for the pages; NextAsk is when it is asked next.
	RefreshSeconds float64 `json:"refresh_interval_seconds"`
	Refresh        string  `json:"-"`
	NextAsk        string  `json:"next_ask,omitempty"`
}

// DiscoveryStatus is the dns_sd sources of the static target file, its
// discovered_targets entries' by entry and name and then its observers by
// name, and what the last expansion of the file in force left out, a
// sentence each, with what reads as a credential masked.
func (m *Manager) DiscoveryStatus() ([]DiscoverySourceStatus, []string) {
	var readBy map[string][]string
	if f := m.StaticTargetFile(); f != nil {
		if fr, ok := f.Rules.(*fileRules); ok {
			readBy = fr.readBy()
		}
	}
	m.discovery.mu.Lock()
	defer m.discovery.mu.Unlock()
	var out []DiscoverySourceStatus
	for _, s := range m.discovery.sources {
		if s.source.DNSSD == nil {
			continue
		}
		refresh, _ := discoveryRefresh(&s.source)
		st := DiscoverySourceStatus{
			Name: s.source.Name, Entry: s.entry, Names: s.source.DNSSD.Names, Type: cmp.Or(s.source.DNSSD.Type, "SRV"),
			Found: len(s.found), Answered: s.answered, Successes: s.successes, Failures: s.failures, LastError: fetch.RedactText(s.lastErr),
			RefreshSeconds: refresh.Seconds(), Refresh: refresh.String(),
		}
		if s.entry == "" {
			st.ReadBy = readBy[s.source.Name]
		}
		if !s.lastSuccess.IsZero() {
			st.LastSuccess = s.lastSuccess.UTC().Format(time.RFC3339)
		}
		if !s.running && !s.next.IsZero() {
			st.NextAsk = s.next.UTC().Format(time.RFC3339)
		}
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b DiscoverySourceStatus) int {
		// The entries' sources first, then the observers.
		return cmp.Or(cmp.Compare(boolInt(a.Entry == ""), boolInt(b.Entry == "")), strings.Compare(a.Entry, b.Entry), strings.Compare(a.Name, b.Name))
	})
	leftOut := make([]string, len(m.discovery.leftOut))
	for i, text := range m.discovery.leftOut {
		leftOut[i] = fetch.RedactText(text)
	}
	return out, leftOut
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TargetOrigin says what made a static target: a discovered_targets entry
// or a discovery rule, by name.
type TargetOrigin struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// The kinds of TargetOrigin.
const (
	OriginEntry = "entry"
	OriginRule  = "rule"
)

// TargetOrigins are the targets of f that its discovered_targets entries
// and rules made, by name. The file writes the targets before them. A
// target is named its entry's or rule's name and _, and no name of one
// begins with another's and _ (discovery.CheckEntryNames), so the name says
// which made it.
func TargetOrigins(f *model.StaticTargetFile) map[string]TargetOrigin {
	if f == nil || f.Written >= len(f.Targets) {
		return nil
	}
	var makers []TargetOrigin
	for _, e := range f.Discovered {
		makers = append(makers, TargetOrigin{OriginEntry, e.Name})
	}
	if fr, ok := f.Rules.(*fileRules); ok {
		for _, name := range fr.set.Names() {
			makers = append(makers, TargetOrigin{OriginRule, name})
		}
	}
	out := map[string]TargetOrigin{}
	for _, t := range f.Targets[f.Written:] {
		for _, o := range makers {
			if strings.HasPrefix(t.Name, o.Name+"_") {
				out[t.Name] = o
				break
			}
		}
	}
	return out
}
