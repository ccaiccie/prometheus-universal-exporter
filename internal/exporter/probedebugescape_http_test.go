//go:build !select_request_types || request_type_http

package exporter

import (
	"bufio"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A target's text reaches a debug probe's report escaped: an escape
// sequence or a carriage return in its status line's reason or its body,
// which a terminal would act on, and the bytes of a header that are not
// UTF-8, as \x1b, \r and \xe9, so the report is the UTF-8 text it says it
// is. A carriage return that ends a body's line, of CRLF, is kept.
func TestATargetsTextIsEscapedInADebugReport(t *testing.T) {
	testutil.CaptureLogs(t)
	stub := testutil.NewTCPStub(t, func(conn net.Conn) {
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		body := "value=1\r\n\x1b[2Jcleared\x07 \r forged\r\n"
		_, _ = conn.Write([]byte("HTTP/1.1 200 O\x1b[31mK\r\nContent-Type: text/plain\r\nX-Latin: caf\xe9\r\nConnection: close\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body))
	})
	server := flightServer(t, testutil.Collector("hostile", "text"))
	server.SetDebug(DebugFull)
	report := probeOnce(t, server, probePath("hostile", "http://"+stub.Addr, "&debug=true"), nil).Body.String()
	if strings.ContainsAny(report, "\x1b\x07") || !utf8.ValidString(report) {
		t.Errorf("the target's text reaches the report raw:\n%q", report)
	}
	for _, want := range []string{`-> 200 O\x1b[31mK in `, `X-Latin: caf\xe9` + "\n", "    value=1\r\n", `    \x1b[2Jcleared\a \r forged` + "\r\n"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report has no %q:\n%q", want, report)
		}
	}
}
