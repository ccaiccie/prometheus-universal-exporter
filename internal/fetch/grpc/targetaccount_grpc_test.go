package grpc

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/grpctest"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A grpc static target's own tls block replaces the collector's: a
// collector that calls in plaintext reaches a TLS server through a target
// that trusts its CA, and targets whose blocks differ share no connection,
// a connection being kept by its TLS settings. The label of such a target
// is grpcs://.
func TestAGRPCStaticTargetCallsWithItsOwnTLS(t *testing.T) {
	server := grpctest.Start(t, grpctest.Options{TLS: true, Reflection: "v1", Answer: statsAnswer})
	c := validGRPC(t, grpcCollector())
	connections := func() int {
		grpcConns.Get().mu.Lock()
		defer grpcConns.Get().mu.Unlock()
		n := 0
		for key := range grpcConns.Get().entries {
			if key.dial == server.Addr {
				n++
			}
		}
		return n
	}
	before := connections()
	for _, settings := range []model.TLSConfig{{CAFile: server.CAFile, Set: true}, {CAFile: server.CAFile, ServerName: "queue.test", Set: true}} {
		target := &model.StaticTarget{Name: "x", Collector: c.Name, Target: server.Addr, Request: model.TargetRequestConfig{TLS: &settings}}
		if _, err := fetch.FetchCollector(context.Background(), server.Addr, c, fetch.TargetOverrides(target), nil); err != nil {
			t.Fatalf("%+v: %v", settings, err)
		}
		if label, err := fetch.RequestLabelFor(server.Addr, c, fetch.TargetOverrides(target)); err != nil || !strings.HasPrefix(label, "grpcs://") {
			t.Errorf("the label of a target with its own tls block: %q, %v", label, err)
		}
	}
	if got := connections() - before; got != 2 {
		t.Errorf("two targets with blocks of their own made %d connections, want one each", got)
	}
	if _, err := fetch.FetchCollector(context.Background(), server.Addr, c, fetch.RequestOverrides{Timeout: 2 * time.Second}, nil); err == nil {
		t.Error("the collector's plaintext reached the TLS server")
	}
}

// A grpc static target's own tls block is checked as the collector's is,
// with no placeholder in it, and a grpc:// target asks for plaintext,
// which its own block contradicts. --dry-run reads its files, as it now
// reads the collector's.
func TestAGRPCStaticTargetsTLSIsChecked(t *testing.T) {
	c := validGRPC(t, grpcCollector())
	ca := &model.TLSConfig{CAFile: "/ca.pem", Set: true}
	testutil.CheckTargetRequests(t, c.Name, func(s *model.StaticTarget) error { return fetch.CheckTargetRequest(s, c) }, map[string]testutil.TargetCase{
		"a tls block":               {Target: "queue.internal:443", Request: model.TargetRequestConfig{TLS: ca}, Want: ""},
		"grpcs:// with a tls block": {Target: "grpcs://queue.internal:443", Request: model.TargetRequestConfig{TLS: ca}, Want: ""},
		"grpc:// with its own tls":  {Target: "grpc://queue.internal:443", Request: model.TargetRequestConfig{TLS: ca}, Want: "asks for plaintext with grpc://, but sets request.tls of its own"},
		"half a client certificate": {Target: "queue.internal:443", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{CertFile: "/c.pem", Set: true}}, Want: "only one of cert_file and key_file"},
		"a placeholder in the tls":  {Target: "queue.internal:443", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{CAFile: "{{param_ca}}", Set: true}}, Want: "has a placeholder"},
		"a password":                {Target: "queue.internal:443", Request: model.TargetRequestConfig{PasswordFile: "/p"}, Want: "sets request.password_file, which does not apply"},
	})
	testutil.CheckTargetFilesAreRead(t, c.Name, false, func(file string) model.TargetRequestConfig { return model.TargetRequestConfig{PasswordFile: file} }, func(s *model.StaticTarget) []string { return fetch.FileWarnings(c, s) })
	missing := grpcCollector()
	missing.Request.TLS = model.TLSConfig{CAFile: filepath.Join(t.TempDir(), "ca.pem")}
	if warnings := fetch.FileWarnings(validGRPC(t, missing), nil); len(warnings) != 1 || !strings.Contains(warnings[0], `collector "queue": request.tls: open `) {
		t.Errorf("the collector's missing CA: %q", warnings)
	}
}
