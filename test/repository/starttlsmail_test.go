//go:build !select_request_types || request_type_tcp || request_type_tlscert

package repository

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/exporter"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// The stand-ins and the check of the STARTTLS examples of docs/TCP.md and
// docs/TLSCERT.md.

// startTLSStandIn greets, answers each line sent in plaintext with the next
// of replies, the last of which says to begin TLS, begins it, and answers
// the line sent over TLS, if any, with answer.
func startTLSStandIn(greeting string, replies []string, answer string) func(net.Conn, func() (net.Conn, error)) {
	return func(conn net.Conn, begin func() (net.Conn, error)) {
		_, _ = io.WriteString(conn, greeting)
		for _, reply := range replies {
			if _, err := testutil.ReadUntil(conn, "\n"); err != nil {
				return
			}
			_, _ = io.WriteString(conn, reply)
		}
		secure, err := begin()
		if err != nil {
			return
		}
		if _, err := testutil.ReadUntil(secure, "\n"); err == nil {
			_, _ = io.WriteString(secure, answer)
		}
	}
}

// startTLSMailServers are stand-ins that begin TLS as an SMTP, an IMAP and a
// POP3 server do, with the CA of their certificate in each's CAFile. With
// quits, SMTP and POP3 answer a QUIT sent over TLS.
func startTLSMailServers(t *testing.T, quits bool) (smtp, imap, pop3 *testutil.TCPStub) {
	t.Helper()
	smtpBye, pop3Bye := "", ""
	if quits {
		smtpBye, pop3Bye = "221 2.0.0 Bye\r\n", "+OK bye\r\n"
	}
	smtp = testutil.NewStartTLSStub(t, startTLSStandIn("220 mx.example.com ESMTP\r\n", []string{"250-mx.example.com\r\n250-PIPELINING\r\n250 STARTTLS\r\n", "220 2.0.0 Ready to start TLS\r\n"}, smtpBye))
	imap = testutil.NewStartTLSStub(t, startTLSStandIn("* OK [CAPABILITY IMAP4rev1 STARTTLS] ready\r\n", []string{"a1 OK Begin TLS negotiation now\r\n"}, ""))
	pop3 = testutil.NewStartTLSStub(t, startTLSStandIn("+OK POP3 ready\r\n", []string{"+OK Begin TLS negotiation now\r\n"}, pop3Bye))
	return smtp, imap, pop3
}

// startTLSProbe is a probe of a STARTTLS example: its target, and the
// starts of lines its answer has.
type startTLSProbe struct {
	target string
	wants  []string
}

// checkStartTLSProbes loads conf as the exporter's configuration and checks
// that a probe of each collector of probes answers its lines.
func checkStartTLSProbes(t *testing.T, conf string, probes map[string]startTLSProbe) {
	t.Helper()
	path := testutil.WriteIn(t, t.TempDir(), "config.yaml", conf)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("%v\n%s", err, conf)
	}
	exp := exporter.NewServer(config.NewManager(cfg, path, testutil.QuietLogger(t)), "python3", testutil.QuietLogger(t))
	for collector, probe := range probes {
		recorder := httptest.NewRecorder()
		exp.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/probe?target="+probe.target+"&collector="+collector, nil))
		for _, want := range probe.wants {
			if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "\n"+want) {
				t.Errorf("%s: %d, want %q in\n%s", collector, recorder.Code, want, recorder.Body)
			}
		}
	}
}
