// Package fetchtest holds what the tests of the request types that are
// packages of their own, internal/fetch/<type>, share. Only tests import it.
package fetchtest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // G501: CRAM-MD5's digest
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/big"
	mathrand "math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// FactsOf are a request's facts by key, each value written as its kind
// is: an integer in decimal, a boolean as true or false, a floating-point
// number as strconv writes it shortest, a name as it is. A key told twice
// fails the test.
func FactsOf(t *testing.T, r fetch.TracedRequest) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, f := range r.Facts {
		if _, twice := out[f.Key]; twice {
			t.Errorf("%s is told twice in %+v", f.Key, r.Facts)
		}
		switch f.Kind {
		case fetch.TraceFactBool:
			out[f.Key] = strconv.FormatBool(f.Bool)
		case fetch.TraceFactDouble:
			out[f.Key] = strconv.FormatFloat(f.Double, 'g', -1, 64)
		case fetch.TraceFactName:
			out[f.Key] = f.Name
		default:
			out[f.Key] = strconv.FormatInt(f.Int, 10)
		}
	}
	return out
}

// RequireFacts fails unless facts are exactly want.
func RequireFacts(t *testing.T, what string, facts, want map[string]string) {
	t.Helper()
	if len(facts) != len(want) {
		t.Errorf("%s tells %v, want %v", what, facts, want)
		return
	}
	for key, value := range want {
		if facts[key] != value {
			t.Errorf("%s tells %v, want %v", what, facts, want)
			return
		}
	}
}

// PhaseNames are the names of a request's phases, joined by commas, each
// checked to end after it began, and to begin no earlier than the request.
func PhaseNames(t *testing.T, r fetch.TracedRequest) string {
	t.Helper()
	names := make([]string, 0, len(r.Phases))
	for _, phase := range r.Phases {
		if phase.End.Before(phase.Start) || phase.Start.Before(r.Start()) {
			t.Errorf("%s %s: the phase %s is from %v to %v, the request from %v", r.Method, r.URL, phase.Name, phase.Start, phase.End, r.Start())
		}
		names = append(names, phase.Name)
	}
	return strings.Join(names, ",")
}

// SpanTracedRequests is a fetch of target through c whose requests are
// recorded as an exported trip's spans need them, and the requests.
func SpanTracedRequests(t *testing.T, c *model.Collector, target string) []fetch.TracedRequest {
	t.Helper()
	ctx, trace := fetch.WithSpanTrace(context.Background())
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := fetch.FetchCollector(ctx, target, c, fetch.RequestOverrides{}, nil); err != nil {
		t.Fatal(err)
	}
	return trace.Requests()
}

// WithAccount gives a collector of a test its account.
func WithAccount(user, passwordFile string) func(*model.RequestConfig) {
	return func(r *model.RequestConfig) { r.Username, r.PasswordFile = user, passwordFile }
}

// WithLogin sets how a collector logs in, auth and xoauth2, after account
// has set its account, if it sets one.
func WithLogin(auth string, xoauth2 *model.XOAuth2Config, account func(*model.RequestConfig)) func(*model.RequestConfig) {
	return func(r *model.RequestConfig) {
		if account != nil {
			account(r)
		}
		r.Auth, r.XOAuth2 = auth, xoauth2
	}
}

// CRAMMD5 is the answer to a CRAM-MD5 challenge as a server works it out,
// apart from the code under test.
func CRAMMD5(user, password, challenge string) string {
	mac := hmac.New(md5.New, []byte(password))
	_, _ = mac.Write([]byte(challenge))
	return base64.StdEncoding.EncodeToString([]byte(user + " " + hex.EncodeToString(mac.Sum(nil))))
}

// CheckTargetFilesAreRead checks FileWarnings of static targets of c, a
// collector whose own files, if any, are missing: one with its own
// password file, when password says the type takes one, missing, and one
// empty, one with a tls block naming a CA that is not there, one with
// files that are all there and one with none of its own.
func CheckTargetFilesAreRead(t *testing.T, c *model.Collector, password bool) {
	t.Helper()
	dir := t.TempDir()
	empty, full := filepath.Join(dir, "empty"), filepath.Join(dir, "full")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("s3cret"), 0o600); err != nil {
		t.Fatal(err)
	}
	account := func(file string) model.TargetRequestConfig {
		if c.Request.Type == fetch.RequestTypeLDAP {
			return model.TargetRequestConfig{BindDN: "cn=x", PasswordFile: file}
		}
		return model.TargetRequestConfig{PasswordFile: file}
	}
	cases := map[string]struct {
		request model.TargetRequestConfig
		want    string
	}{
		"a CA that is not there": {model.TargetRequestConfig{TLS: &model.TLSConfig{CAFile: filepath.Join(dir, "ca.pem"), Set: true}}, `target "x": request.tls: open ` + filepath.Join(dir, "ca.pem")},
		"an empty tls block":     {model.TargetRequestConfig{TLS: &model.TLSConfig{Set: true}}, ""},
		"none of its own":        {model.TargetRequestConfig{}, ""},
	}
	if password {
		cases["a password file that is not there"] = struct {
			request model.TargetRequestConfig
			want    string
		}{account(filepath.Join(dir, "none")), `target "x": request.password_file: open ` + filepath.Join(dir, "none")}
		cases["an empty password file"] = struct {
			request model.TargetRequestConfig
			want    string
		}{account(empty), `target "x": request.password_file ` + empty + " is empty"}
		cases["a password file that is there"] = struct {
			request model.TargetRequestConfig
			want    string
		}{account(full), ""}
	}
	for name, tc := range cases {
		warnings := fetch.FileWarnings(c, &model.StaticTarget{Name: "x", Collector: c.Name, Target: "db.internal", Request: tc.request})
		switch {
		case tc.want == "" && len(warnings) > 0:
			t.Errorf("%s: %q, want none", name, warnings)
		case tc.want != "" && (len(warnings) != 1 || !strings.Contains(warnings[0], tc.want)):
			t.Errorf("%s: %q, want one holding %q", name, warnings, tc.want)
		}
	}
}

// TargetCase is a static target's target and request, and what checking it
// wants: "" for it taken, anything else an error holding it.
type TargetCase struct {
	Target  string
	Request model.TargetRequestConfig
	Want    string
}

// CheckTargetRequests checks each static target's request of cases against
// c, as the static target file is checked at startup: "" wants it taken,
// anything else an error holding it.
func CheckTargetRequests(t *testing.T, c *model.Collector, cases map[string]TargetCase) {
	t.Helper()
	for name, tc := range cases {
		target := &model.StaticTarget{Name: "x", Collector: c.Name, Target: tc.Target, Request: tc.Request}
		err := fetch.CheckTargetRequest(target, c)
		if (tc.Want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.Want) {
			t.Errorf("%s: %v, want %q", name, err, tc.Want)
		}
	}
}

// BodyBytes is what the bodies of the tests are cut from: 5 MiB that do not
// repeat.
var BodyBytes = sync.OnceValue(func() []byte {
	r := mathrand.New(mathrand.NewPCG(1, 2)) //nolint:gosec // G404: a test body, the same every run
	b := make([]byte, 5<<20)
	for i := 0; i < len(b); i += 8 {
		binary.LittleEndian.PutUint64(b[i:], r.Uint64())
	}
	return b
})

// BodyStep is a size around which the bodies of the tests are taken, so that
// they end just before, at and just after a round number of bytes.
const BodyStep = 32 << 10

// MegabyteBody is the size of a body whose reading the tests measure: a
// megabyte, all but a few bytes, as an answer is of no round size.
const MegabyteBody = 1<<20 - 1234

// AtClock makes the clock of the placeholders read now for the rest of the
// test.
func AtClock(t *testing.T, now time.Time) {
	t.Helper()
	previous := fetch.ClockNow
	fetch.ClockNow = func() time.Time { return now }
	t.Cleanup(func() { fetch.ClockNow = previous })
}

// Caught is what fn panicked with, nil when it did not.
func Caught(fn func()) (recovered any) {
	defer func() { recovered = recover() }()
	fn()
	return nil
}

// memorySecrets are the secrets of the store MemorySecrets puts in force,
// by path.
var memorySecrets struct {
	once    sync.Once
	mu      sync.Mutex
	secrets map[string]string
}

// memoryBackend reads memorySecrets.
type memoryBackend struct{}

// Read is the secret at ref's path.
func (memoryBackend) Read(_ context.Context, ref fetch.SecretReference) (fetch.SecretDocument, error) {
	memorySecrets.mu.Lock()
	defer memorySecrets.mu.Unlock()
	text, ok := memorySecrets.secrets[ref.Path+ref.Version]
	if !ok {
		return fetch.SecretDocument{}, errors.New("no such secret")
	}
	return fetch.SecretDocument{Text: text}, nil
}

// MemorySecrets puts a secret store named name in force for the rest of the
// test, whose secrets are secrets, by path. Its type, fetchtest-memory, is
// registered once.
func MemorySecrets(t *testing.T, name string, secrets map[string]string) {
	t.Helper()
	memorySecrets.once.Do(func() {
		fetch.RegisterSecretStoreType(&fetch.SecretStoreType{Name: "fetchtest-memory", New: func(model.SecretStore, time.Duration) (fetch.SecretBackend, error) {
			return memoryBackend{}, nil
		}})
	})
	memorySecrets.mu.Lock()
	memorySecrets.secrets = secrets
	memorySecrets.mu.Unlock()
	entries := []model.SecretStore{{Name: name, Type: "fetchtest-memory"}}
	if err := fetch.ValidateSecretStores(entries); err != nil {
		t.Fatal(err)
	}
	fetch.FollowSecretStores(nil)
	fetch.FollowSecretStores(entries)
	t.Cleanup(func() { fetch.FollowSecretStores(nil) })
}

// ConnectionTarget hands every connection made to it to serve, and returns
// its address.
func ConnectionTarget(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	return listener.Addr().String()
}

// ResettingTarget is the address of a target that resets every connection
// made to it once it has been sent something: a request, or the start of a
// TLS handshake.
func ResettingTarget(t *testing.T) string {
	t.Helper()
	return ConnectionTarget(t, func(conn net.Conn) {
		_, _ = conn.Read(make([]byte, 16))
		if tcp, ok := conn.(*net.TCPConn); ok {
			_ = tcp.SetLinger(0)
		}
		_ = conn.Close()
	})
}

// FetchFailures fetches target twice, with a connection of its own each
// time, and returns the two errors.
func FetchFailures(t *testing.T, c *model.Collector, target string) (first, second error) {
	t.Helper()
	failure := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, err := fetch.FetchCollector(ctx, target, c, fetch.RequestOverrides{}, nil)
		if err == nil {
			t.Fatalf("the fetch of %s did not fail", target)
		}
		return err
	}
	return failure(), failure()
}

// ExpiredCertificate is a certificate for 127.0.0.1 that expired a day ago.
func ExpiredCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "expired.test"},
		NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(-24 * time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// Main runs a package's tests as internal/fetch's run: every TLS handshake
// and every attempt to connect to a grpc target is given half a minute, the
// bound of a hang, where the exporter gives ten and twenty seconds, which a
// test that is not about the limit would fail by on a busy machine.
func Main(m *testing.M) int {
	fetch.SetTLSHandshakeTimeout(30 * time.Second)
	fetch.SetGRPCConnectTimeout(30 * time.Second)
	return m.Run()
}
