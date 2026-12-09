// Package healthcheck is --healthcheck of the exporter and of the allocator:
// it asks a running one whether it is ready, or alive, and exits 0 or 1, for
// a container health check. The image has no curl or wget, and a health
// check written in Python would start an interpreter on every run. It reads
// nothing but --web.listen-address, starts no server and loads no
// configuration, so a check is one HTTP request.
//
// /health and /ready are never authenticated, by the exporter
// (AUTHENTICATION.md) or the allocator (ALLOCATOR.md), so the check sends no
// credentials and needs none.
package healthcheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/hook"
)

// Timeout bounds the whole check: connecting, sending the request and
// reading the answer. /health and /ready answer at once, from memory, so a
// server that takes longer is not healthy. A container runtime or the
// kubelet bounds the command too, and kills it at its own timeout. It is a
// variable only for the tests, which wait a fraction of it.
var Timeout = hook.New(5 * time.Second)

// bodyLimit is how much of a failed check's answer is read for
// its reasons: /ready's are a few short lines.
const bodyLimit = 1 << 10

// Flag is --healthcheck: off, ready (the flag alone) or health. It is a
// boolean flag that also takes a value, so the common case is the flag alone
// and the liveness check one word more. Endpoint is the endpoint to ask,
// ready or health, or empty for no check.
type Flag struct{ Endpoint string }

// String is the endpoint, for the flag package.
func (f *Flag) String() string {
	if f == nil {
		return ""
	}
	return f.Endpoint
}

// IsBoolFlag lets the flag be given alone, which the flag package passes to
// Set as "true".
func (f *Flag) IsBoolFlag() bool { return true }

// Set reads the flag's value: the flag alone or ready, health, or false.
func (f *Flag) Set(value string) error {
	switch value {
	case "true", "ready":
		f.Endpoint = "ready"
	case "health":
		f.Endpoint = "health"
	case "false":
		f.Endpoint = ""
	default:
		return fmt.Errorf("--healthcheck %q is not an endpoint; use --healthcheck or --healthcheck=ready for /ready, or --healthcheck=health for /health", value)
	}
	return nil
}

// URL is the URL of endpoint on the server listening on listenAddress, which
// exporter.ValidateListenAddress has accepted.
//   - A listener on every address (an empty host, 0.0.0.0, [::] or
//     [::ffff:0.0.0.0]) is asked on 127.0.0.1. Both servers listen with Go's
//     "tcp" network, whose [::] listener is dual-stack and answers IPv4 too,
//     and falls back to IPv4 alone on a host without IPv6, where [::1] could
//     not even be dialed.
//   - A name or a particular address is asked as it is, zone included, since
//     the server may listen on nothing else.
//   - A named port, which the listener resolves, is resolved here too, so the
//     URL carries a number.
func URL(listenAddress, endpoint string) string {
	host, port, _ := net.SplitHostPort(listenAddress)
	if host == "" {
		host = "127.0.0.1"
	} else if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	if _, err := strconv.Atoi(port); err != nil {
		if number, err := net.DefaultResolver.LookupPort(context.Background(), "tcp", port); err == nil {
			port = strconv.Itoa(number)
		}
	}
	// url.URL escapes an IPv6 zone's % as %25, which the URL needs.
	return (&url.URL{Scheme: "http", Host: net.JoinHostPort(host, port), Path: "/" + endpoint}).String()
}

// Run asks the server at listenAddress for endpoint and returns the exit
// status: 0 when it answers 200, and 1 otherwise, with one JSON line on
// stderr saying why.
func Run(listenAddress, endpoint string, stderr io.Writer) int {
	target := URL(listenAddress, endpoint)
	fail := func(args ...any) int {
		slog.New(slog.NewJSONHandler(stderr, nil)).Error("healthcheck failed", append([]any{"url", target}, args...)...)
		return 1
	}
	client := &http.Client{
		// No proxy: HTTP_PROXY in the container's environment is for its
		// targets, and the server is asked where it listens.
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		// Neither endpoint redirects; an answer that does is not theirs.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	ctx, cancel := context.WithTimeout(context.Background(), Timeout.Get())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fail("error", err.Error())
	}
	response, err := client.Do(request)
	if err != nil {
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return fail("error", fmt.Sprintf("no answer within %s", Timeout.Get()))
		}
		return fail("error", err.Error())
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusOK {
		return 0
	}
	body, _ := io.ReadAll(io.LimitReader(response.Body, bodyLimit))
	// /ready's reasons, one per line, on the one line logged.
	return fail("status", response.StatusCode, "answer", strings.ReplaceAll(strings.TrimSpace(string(body)), "\n", "; "))
}
