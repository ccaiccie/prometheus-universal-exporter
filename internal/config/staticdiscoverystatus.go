package config

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// What the pages show of the static target file's discovery: each source of
// its discovered_targets entries, what the last expansion in force left out,
// and which entry or rule made each target.

// DiscoverySourceStatus is a discovered_targets entry's source as the pages
// show it.
type DiscoverySourceStatus struct {
	Entry  string `json:"entry"`
	Source string `json:"source"`
	// Names and Type are its dns_sd lookup: the names asked, and the record
	// type, SRV, A or AAAA.
	Names []string `json:"names"`
	Type  string   `json:"type"`
	// Targets are the targets of its last answer, Answered whether it gave
	// one, and LastSuccess when.
	Targets     int    `json:"targets"`
	Answered    bool   `json:"answered"`
	LastSuccess string `json:"last_success,omitempty"`
	// Successes and Failures count its asks, and LastError is its last
	// failure's text while it has not answered since.
	Successes uint64 `json:"successes"`
	Failures  uint64 `json:"failures"`
	LastError string `json:"last_error,omitempty"`
	// RefreshSeconds is how often it is asked, and Refresh the same as a
	// Go duration, for the pages.
	RefreshSeconds float64 `json:"refresh_interval_seconds"`
	Refresh        string  `json:"-"`
}

// DiscoveryStatus is the sources of the static target file's
// discovered_targets entries, by entry and name, and what the last
// expansion of the file in force left out, a sentence each.
func (m *Manager) DiscoveryStatus() ([]DiscoverySourceStatus, []string) {
	m.discovery.mu.Lock()
	defer m.discovery.mu.Unlock()
	var out []DiscoverySourceStatus
	for _, s := range m.discovery.sources {
		if s.entry == "" || s.source.DNSSD == nil {
			// An observer is the rules' (RulesStatus).
			continue
		}
		refresh, _ := discoveryRefresh(&s.source)
		st := DiscoverySourceStatus{
			Entry: s.entry, Source: s.source.Name, Names: s.source.DNSSD.Names, Type: cmp.Or(s.source.DNSSD.Type, "SRV"),
			Targets: len(s.found), Answered: s.answered, Successes: s.successes, Failures: s.failures, LastError: s.lastErr,
			RefreshSeconds: refresh.Seconds(), Refresh: refresh.String(),
		}
		if !s.lastSuccess.IsZero() {
			st.LastSuccess = s.lastSuccess.UTC().Format(time.RFC3339)
		}
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b DiscoverySourceStatus) int {
		return strings.Compare(a.Entry+"\x00"+a.Source, b.Entry+"\x00"+b.Source)
	})
	return out, slices.Clone(m.discovery.leftOut)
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
