//go:build !select_request_types || request_type_http || request_type_graphite

package fetch

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// identityServer is an HTTPS server at localhost with a certificate of its
// own, whose file, ca, is the CA that verifies it, and which asks its clients
// for a certificate: one of clients, when any are given, and refuses a
// handshake without it; any or none otherwise. handle answers each request,
// told the common name of the certificate its connection presented, "" for
// none. Its URL is at localhost, the name its certificate is for.
func identityServer(t *testing.T, handle func(w http.ResponseWriter, r *http.Request, presented string), clients ...string) (serverURL, ca string) {
	t.Helper()
	certFile, keyFile := testutil.SelfSigned(t, "server", "localhost").Files(t)
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	config := &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequestClientCert, MinVersion: tls.VersionTLS12}
	if len(clients) > 0 {
		pool := x509.NewCertPool()
		for _, file := range clients {
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			pool.AppendCertsFromPEM(b)
		}
		config.ClientAuth, config.ClientCAs = tls.RequireAndVerifyClientCert, pool
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		presented := ""
		if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
			presented = r.TLS.PeerCertificates[0].Subject.CommonName
		}
		handle(w, r, presented)
	}))
	server.TLS = config
	// The server's own log would report the handshakes refused on purpose.
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	return strings.Replace(server.URL, "127.0.0.1", "localhost", 1), certFile
}
