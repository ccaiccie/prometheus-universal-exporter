//go:build !select_request_types || request_type_http || request_type_graphite

package fetch

import (
	"net/http"
	"strings"
	"testing"
)

// neverForwarded reports whether a probe never forwards a header of the
// entry's name, by the list the documentation gives: the hop-by-hop and
// connection headers, those Go sets itself, Authorization and those that
// start with Proxy-, in any case and with blanks around the name.
func neverForwarded(entry string) bool {
	never := map[string]bool{
		"Accept-Encoding": true, "Authorization": true, "Connection": true, "Content-Length": true, "Host": true,
		"Proxy-Authenticate": true, "Proxy-Authorization": true, "Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
	}
	name := http.CanonicalHeaderKey(strings.TrimSpace(entry))
	return name == "" || never[name] || strings.HasPrefix(name, "Proxy-")
}

// A forward_headers entry is refused when the configuration loads exactly
// when a probe could never forward it: one of the headers never forwarded
// (neverForwarded), whatever its case and the blanks around it, and one that
// is no header name, which a probe's header_<name> parameter, canonicalised,
// could never match a name Go sends. Every other entry loads.
func TestAForwardHeadersEntryIsRefusedExactlyWhenItIsNeverForwarded(t *testing.T) {
	entries := []string{"", " ", "\t", "X-Tenant", " x-tenant ", "X Tenant", "X:Tenant", "X-Ténant", "Hosts", "X-Host", "Proxy", "Proxy-", "proxy-x", "PROXY-CONNECTION", "Te", "TE", "te", "Tee"}
	for _, name := range append(UnforwardableHeaderNames(), "Accept-Language", "User-Agent", "X-Forwarded-For", "Cookie") {
		entries = append(entries, name, strings.ToLower(name), strings.ToUpper(name), " "+name+"\t")
	}
	for _, entry := range entries {
		err := CheckForwardHeaders([]string{entry})
		token := strings.TrimSpace(entry) != "" && !strings.ContainsFunc(strings.TrimSpace(entry), func(r rune) bool { return r <= ' ' || r == ':' || r >= 0x7f })
		if want := !neverForwarded(entry) && token; (err == nil) != want {
			t.Errorf("forward_headers [%q]: the check says %v, want it taken: %v", entry, err, want)
		}
	}
	if len(UnforwardableHeaderNames()) != 11 || UnforwardableReason("Proxy-Anything") == "" {
		t.Errorf("the headers never forwarded are %v and those starting %s", UnforwardableHeaderNames(), UnforwardablePrefix)
	}
}
