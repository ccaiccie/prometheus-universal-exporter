package testutil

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
	"math/big"
	mathrand "math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// What the tests of the request types share, those of internal/fetch and
// those of the types that are packages of their own alike: the targets they
// send to, the bodies they answer with, the accounts of their collectors and
// the checks of a static target's request. What needs internal/fetch itself
// is in internal/fetch/fetchtest, which calls these.

// Swap sets *p to v for the rest of the test.
func Swap[T any](t *testing.T, p *T, v T) {
	t.Helper()
	previous := *p
	*p = v
	t.Cleanup(func() { *p = previous })
}

// Caught is what fn panicked with, nil when it did not.
func Caught(fn func()) (recovered any) {
	defer func() { recovered = recover() }()
	fn()
	return nil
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

// ResetConnection closes conn so that the other end reads a reset rather
// than an end of file.
func ResetConnection(conn net.Conn) {
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetLinger(0)
	}
	_ = conn.Close()
}

// ResettingTarget is the address of a target that resets every connection
// made to it once it has been sent something: a request, or the start of a
// TLS handshake.
func ResettingTarget(t *testing.T) string {
	t.Helper()
	return ConnectionTarget(t, func(conn net.Conn) {
		_, _ = conn.Read(make([]byte, 16))
		ResetConnection(conn)
	})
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

// Failures runs fetch twice, each with a minute, and returns the two errors,
// failing the test when one of the two did not fail.
func Failures(t *testing.T, fetch func(ctx context.Context) error) (first, second error) {
	t.Helper()
	failure := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := fetch(ctx)
		if err == nil {
			t.Fatal("the fetch did not fail")
		}
		return err
	}
	return failure(), failure()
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

// TargetCase is a static target's target and request, and what checking it
// wants: "" for it taken, anything else an error holding it.
type TargetCase struct {
	Target  string
	Request model.TargetRequestConfig
	Want    string
}

// CheckTargetRequests checks each static target of cases, a target of the
// collector named collector, with check, as the static target file is
// checked at startup.
func CheckTargetRequests(t *testing.T, collector string, check func(*model.StaticTarget) error, cases map[string]TargetCase) {
	t.Helper()
	for name, tc := range cases {
		err := check(&model.StaticTarget{Name: "x", Collector: collector, Target: tc.Target, Request: tc.Request})
		if (tc.Want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.Want) {
			t.Errorf("%s: %v, want %q", name, err, tc.Want)
		}
	}
}

// CheckTargetFilesAreRead checks the warnings warnings gives of static
// targets of the collector named collector, whose own files, if any, are
// missing: one with its own password file, when password says the type
// takes one, missing, and one empty, one with a tls block naming a CA that
// is not there, one with files that are all there and one with none of its
// own. account is a target's account with a password file.
func CheckTargetFilesAreRead(t *testing.T, collector string, password bool, account func(file string) model.TargetRequestConfig, warnings func(*model.StaticTarget) []string) {
	t.Helper()
	dir := t.TempDir()
	empty, full := filepath.Join(dir, "empty"), filepath.Join(dir, "full")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("s3cret"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]TargetCase{
		"a CA that is not there": {Request: model.TargetRequestConfig{TLS: &model.TLSConfig{CAFile: filepath.Join(dir, "ca.pem"), Set: true}}, Want: `target "x": request.tls: open ` + filepath.Join(dir, "ca.pem")},
		"an empty tls block":     {Request: model.TargetRequestConfig{TLS: &model.TLSConfig{Set: true}}},
		"none of its own":        {},
	}
	if password {
		cases["a password file that is not there"] = TargetCase{Request: account(filepath.Join(dir, "none")), Want: `target "x": request.password_file: open ` + filepath.Join(dir, "none")}
		cases["an empty password file"] = TargetCase{Request: account(empty), Want: `target "x": request.password_file ` + empty + " is empty"}
		cases["a password file that is there"] = TargetCase{Request: account(full)}
	}
	for name, tc := range cases {
		got := warnings(&model.StaticTarget{Name: "x", Collector: collector, Target: "db.internal", Request: tc.Request})
		switch {
		case tc.Want == "" && len(got) > 0:
			t.Errorf("%s: %q, want none", name, got)
		case tc.Want != "" && (len(got) != 1 || !strings.Contains(got[0], tc.Want)):
			t.Errorf("%s: %q, want one holding %q", name, got, tc.Want)
		}
	}
}
