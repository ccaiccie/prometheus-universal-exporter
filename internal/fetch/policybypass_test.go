//go:build !select_request_types || request_type_http

package fetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A host written in full-width characters is refused where the address or
// name they stand for is: it was checked as that one, the name the transport
// dials, and is now refused for its characters, whatever the lists are
// (CanonicalHost).
func TestFullWidthHostsAreCheckedAsTheyAreDialed(t *testing.T) {
	server := testutil.Serving(t, "", "reached")
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	for _, tc := range []struct{ allowed, denied []string }{
		{nil, []string{"127.0.0.0/8", "localhost"}},
		{[]string{"203.0.113.0/24"}, nil},
		{[]string{"127.0.0.2/32"}, nil},
	} {
		c := httpCollector(t, func(c *model.Collector) { c.Request.AllowedTargets = tc.allowed; c.Request.DeniedTargets = tc.denied })
		for _, host := range []string{"127.0.0.1", "localhost", "１２７.０.０.１", "ｌｏｃａｌｈｏｓｔ"} {
			transports.reset()
			if _, err := FetchCollector(context.Background(), "http://"+host+":"+port+"/", c, RequestOverrides{}, nil); !errors.Is(err, ErrTargetRefused) {
				t.Errorf("allowed=%v denied=%v: %s was not refused: %v", tc.allowed, tc.denied, host, err)
			}
		}
	}
	if host, err := CanonicalHost("１６９.２５４.１６９.２５４"); !errors.Is(err, ErrTargetRefused) {
		t.Errorf("canonicalHost = %q, %v, want it refused", host, err)
	}
}

// A name that ends in more than one dot is refused before the lists are
// applied: only its last dot was left out, so it was judged as a name that
// is neither the one written, which a proxy that looks names up itself
// reads, nor the one a list names. Before, metadata.google.internal.. was
// judged as metadata.google.internal., which neither the cloud metadata
// names nor a denied_targets entry matched, so a proxy was sent it.
func TestANameEndingInMoreThanOneDotIsRefused(t *testing.T) {
	policy, err := CompileTargetPolicy(nil, []string{"*.internal", "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"metadata.google.internal..", "a.internal..", "localhost..", "localhost...", ".."} {
		if _, err := policy.Check(context.Background(), host, false); !errors.Is(err, ErrTargetRefused) {
			t.Errorf("%s: %v, want it refused", host, err)
		}
	}
	for host, want := range map[string]string{"Example.COM.": "example.com", "a_b-c.d": "a_b-c.d", "a..b.": "a..b", "": ""} {
		if got, err := CanonicalHost(host); err != nil || got != want {
			t.Errorf("CanonicalHost(%q) = %q, %v, want %q", host, got, err, want)
		}
	}
}

// A target or a DNS server written as a bracket alone names no host, and is
// refused. Before, its host was read as empty, and dialed as the local one:
// "[" was the DNS server :53 and the tcp target :7.
func TestABracketAloneIsNoHost(t *testing.T) {
	for _, written := range []string{"[", "]", "[]", "[:53", "]:53"} {
		if host, err := CanonicalHost(written); err == nil {
			t.Errorf("CanonicalHost(%q) = %q, want it refused", written, host)
		}
		if server, err := ParseDNSServer(written); err == nil {
			t.Errorf("ParseDNSServer(%q) = %q, want it refused", written, server)
		}
		if a, err := ParseNetTarget("tcp", written, map[string]int{"": 7}, false); err == nil {
			t.Errorf("ParseNetTarget(%q) = %+v, want it refused", written, a)
		}
	}
}

// Brackets enclose an IPv6 address, both or neither: a host with one, or
// with a name or an IPv4 address in them, is refused, where the brackets
// were dropped and what was left judged.
func TestBracketsEncloseOnlyAnIPv6Address(t *testing.T) {
	for _, written := range []string{"[a", "a]", "[example.com]", "[127.0.0.1]", "[::1", "::1]"} {
		if host, err := CanonicalHost(written); !errors.Is(err, ErrTargetRefused) {
			t.Errorf("CanonicalHost(%q) = %q, %v, want it refused", written, host, err)
		}
	}
	if host, err := CanonicalHost("[::1]"); err != nil || host != "::1" {
		t.Errorf(`CanonicalHost("[::1]") = %q, %v`, host, err)
	}
}

// A name that resolves into a denied network is refused, and so is an
// internationalised name that would: written outside ASCII it is refused
// before it is dialed, where it was checked as the ASCII form the transport
// dials.
func TestInternationalisedNamesAreCheckedAsTheyAreDialed(t *testing.T) {
	server := testutil.Serving(t, "", "ok")
	backend := strings.TrimPrefix(server.URL, "http://")
	// Every name resolves to the test server, 127.0.0.1, as DNS might.
	var dialed []string
	fakeDNS := func(ctx context.Context, network, address string) (net.Conn, error) {
		dialed = append(dialed, address)
		return (&net.Dialer{}).DialContext(ctx, network, backend)
	}
	t.Cleanup(ProxyOverride.Set(func(*url.URL) bool { return false }))
	transports.reset()
	defer transports.reset()
	strict := httpCollector(t, func(c *model.Collector) { c.Name = "strict"; c.Request.DeniedTargets = []string{"127.0.0.0/8"} })
	tr, _ := transports.get(TransportSettings{policy: PolicyOf(strict)}, time.Now())
	tr.DialContext = PolicyDialer(fakeDNS)
	tr.Proxy = nil
	_, port, _ := net.SplitHostPort(backend)
	for host, dials := range map[string]int{"ascii.example": 1, "xn--bcher-kva.example": 1, "bücher.example": 0} {
		tr.CloseIdleConnections()
		if _, err := FetchCollector(context.Background(), "http://"+host+":"+port+"/", strict, RequestOverrides{}, nil); !errors.Is(err, ErrTargetRefused) || len(dialed) != dials {
			t.Errorf("%s was not refused after %d dials (dialed %v): %v", host, dials, dialed, err)
		}
		dialed = nil
	}
}

// An idle connection one collector opened does not carry another's request
// past its own target lists.
func TestAPooledConnectionKeepsEachCollectorsPolicy(t *testing.T) {
	server := testutil.Serving(t, "", "ok")
	transports.reset()
	defer transports.reset()
	target := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	open := httpCollector(t, func(c *model.Collector) { c.Name = "open" })
	strict := httpCollector(t, func(c *model.Collector) {
		c.Name = "strict"
		c.Request.DeniedTargets = []string{"127.0.0.0/8", "::1/128"}
	})
	if _, err := FetchCollector(context.Background(), target, open, RequestOverrides{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchCollector(context.Background(), target, strict, RequestOverrides{}, nil); !errors.Is(err, ErrTargetRefused) {
		t.Fatalf("the strict collector reused the open one's connection: %v", err)
	}
}

// A trip retries at most MaxRetryAttempts times, whatever its collector or
// static target asks for, and no wait or timeout of its retry is negative.
func TestRetryAttemptsAreBounded(t *testing.T) {
	for _, r := range []model.RetryConfig{{Attempts: 11}, {Attempts: -1}} {
		if err := CheckRetry(r); err == nil || !strings.Contains(err.Error(), "from 0 to 10") {
			t.Fatalf("%d retries were accepted: %v", r.Attempts, err)
		}
	}
	if err := CheckRetry(model.RetryConfig{Attempts: 10}); err != nil {
		t.Fatalf("10 retries: %v", err)
	}
	for key, r := range map[string]model.RetryConfig{"backoff": {Backoff: -1}, "max_backoff": {MaxBackoff: -1}, "attempt_timeout": {AttemptTimeout: -1}} {
		if err := CheckRetry(r); err == nil || !strings.Contains(err.Error(), "request.retry."+key+" must not be negative") {
			t.Fatalf("a negative %s: %v", key, err)
		}
	}
}

// A request that fails does not put request.query or the target's query in
// its error.
func TestAFailedRequestsErrorWithholdsTheQuery(t *testing.T) {
	c := model.Collector{Name: "q", Request: model.RequestConfig{Type: RequestTypeHTTP, Query: map[string]string{"api_key": "s3cretQUERY"}, Own: HTTPConfig{Method: "GET"}}, Limits: model.Limits{MaxResponseBytes: 1024}}
	_, err := FetchCollector(t.Context(), "http://127.0.0.1:1/x?token=s3cretTARGET", &c, RequestOverrides{}, nil)
	if err == nil || strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), "api_key=<redacted>") {
		t.Fatalf("%v", err)
	}
	_, err = FetchCollector(t.Context(), "http://127.0.0.1:1/x%zz?token=s3cretBAD", &c, RequestOverrides{}, nil)
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("an unparseable target: %v", err)
	}
}

// A target the lists refuse is a request not sent of the trace, so a debug
// run's timeline and an exported trace show why nothing was sent.
func TestARefusedHTTPTargetIsTraced(t *testing.T) {
	c := httpCollector(t, func(c *model.Collector) { c.Request.DeniedTargets = []string{"127.0.0.0/8"} })
	ctx, trace := WithRequestTrace(context.Background())
	if _, err := FetchCollector(ctx, "http://127.0.0.1:9/metrics", c, RequestOverrides{}, nil); !errors.Is(err, ErrTargetRefused) {
		t.Fatalf("%v", err)
	}
	requests := trace.Requests()
	if len(requests) != 1 || requests[0].Method != http.MethodGet || requests[0].URL != "http://127.0.0.1:9/metrics" || !requests[0].Failed || !strings.Contains(requests[0].Outcome, "denied_targets") {
		t.Errorf("traced %+v", requests)
	}
}
