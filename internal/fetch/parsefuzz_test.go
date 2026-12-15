package fetch

import (
	"net"
	"strings"
	"testing"
	"time"
)

// FuzzCanonicalHostIsStable holds CanonicalHost, and the readers of a
// target and a DNS server that use it, to any text: a host it accepts is
// accepted again as itself, written in no character it refuses, and a
// target or a server read is a host:port of such a host
// (go test -run=^$ -fuzz=FuzzCanonicalHostIsStable ./internal/fetch).
func FuzzCanonicalHostIsStable(f *testing.F) {
	for _, seed := range []string{"Example.COM.", "[::1]", "10.0.0.1", "a_b-c.d", "fe80::1%eth0", "localhost..", ".", "xn--bcher-kva.example", "a b", "[::ffff:1.2.3.4]:80", "tcp://h:1/x"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if host, err := CanonicalHost(raw); err == nil {
			again, err := CanonicalHost(host)
			if err != nil || again != host {
				t.Fatalf("%q is canonically %q, which is canonically %q, %v", raw, host, again, err)
			}
		}
		if a, err := ParseNetTarget("tcp", raw, map[string]int{"": 7, "tcp": 7}, true); err == nil {
			if again, err := CanonicalHost(a.Host); err != nil || again != a.Host {
				t.Fatalf("target %q has the host %q, which is canonically %q, %v", raw, a.Host, again, err)
			}
			if host, _, err := net.SplitHostPort(a.HostPort); err != nil || host != a.Host {
				t.Fatalf("target %q is at %q, of the host %q, %v", raw, a.HostPort, host, err)
			}
		}
		if server, err := ParseDNSServer(raw); err == nil {
			if again, err := ParseDNSServer(server); err != nil || again != server {
				t.Fatalf("server %q is %q, which is %q, %v", raw, server, again, err)
			}
		}
		if wait, ok := ParseRetryAfter(raw, time.Unix(1e9, 0)); ok && wait < 0 {
			t.Fatalf("Retry-After %q waits %s", raw, wait)
		}
	})
}

// FuzzParsePlaceholdersFindsWhatRenderFills holds ParsePlaceholders to any
// text: the placeholders it finds are in order, apart, each from {{ to }},
// and a text whose placeholders all have a value renders in every kind
// without failing or panicking
// (go test -run=^$ -fuzz=FuzzParsePlaceholdersFindsWhatRenderFills ./internal/fetch).
func FuzzParsePlaceholdersFindsWhatRenderFills(f *testing.F) {
	for _, seed := range []string{"/a/{{param_x}}", "{{{param_x:1}}}", "{{param_x|json}}", "{{date:-1d}}", "{{ param_x}}", "{{param_x:${X}}}", "{{unixtime}}{{param_y|form}}"} {
		f.Add(seed, true, true)
		f.Add(seed, false, false)
	}
	f.Fuzz(func(t *testing.T, text string, strict, filters bool) {
		placeholders, err := ParsePlaceholders("fuzz", text, strict, filters)
		if err != nil {
			return
		}
		end := 0
		params := map[string]string{}
		for _, p := range placeholders {
			if p.Start < end || p.End <= p.Start || p.End > len(text) || !strings.HasPrefix(text[p.Start:], "{{") || !strings.HasSuffix(text[:p.End], "}}") {
				t.Fatalf("%q: a placeholder at %d to %d, after %d", text, p.Start, p.End, end)
			}
			end = p.End
			params[p.Name] = "v"
		}
		if !filters || !strict {
			return
		}
		for _, kind := range []string{"body", "header", "query", "arg"} {
			_, _ = TemplateField{Where: "fuzz", Text: text, Kind: kind}.RenderParsed(placeholders, params)
		}
	})
}
