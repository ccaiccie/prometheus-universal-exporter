//go:build request_type_websocket

package exporter

import (
	"bufio"
	"crypto/sha1" //nolint:gosec // RFC 6455's handshake
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A websocket collector's probe gives the series its jq rules read from the
// message the server sent, its label values filled from the probe; the
// verbose self-metrics label the scrape with the endpoint's URL, without its
// query, and READ.
func TestAWebSocketCollectorProbe(t *testing.T) {
	stub := testutil.NewTCPStub(t, func(conn net.Conn) {
		request, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			return
		}
		sum := sha1.Sum([]byte(request.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // as above
		_, _ = fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
		message := `{"path":"` + request.URL.Path + `","queue":7}`
		_, _ = conn.Write(append([]byte{0x81, byte(len(message))}, message...))
		// Until the client's close frame.
		_, _ = conn.Read(make([]byte, 64))
	})
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
collectors:
  - name: feed
    request:
      type: websocket
    transform:
      type: jq
    metrics:
      - name: feed_queue_length
        expression: .queue
        labels:
          - name: path
            expression: .path
          - name: site
            value: "{{param_site}}"
  - name: feedpy
    request:
      type: websocket
    decoder:
      type: json
    transform:
      type: python
      script: |
        metric(name="feed_queue", type="gauge", value=data["queue"], labels={"path": data["path"]})
    metrics: []
`)
	checkTypeProbe(t, server, typeProbe{
		query:     "/probe?collector=feed&param_site=berlin&target=ws://" + stub.Addr + "/status%3Ftoken=secret",
		series:    `feed_queue_length{path="/status",site="berlin"} 7`,
		refused:   "/probe?collector=feed&param_site=berlin&target=http://" + stub.Addr,
		refusedAs: "a target of another scheme",
		scrape:    `http_exporter_scrapes_total{collector="feed",http_method="READ",url="ws://` + stub.Addr + `/status"} 1`,
		counted:   []string{`http_exporter_websocket_messages_total{collector="feed"}`},
	})
	// The scrape's URL is labelled without its query.
	if metrics := probeOnce(t, server, "/self-metrics", nil).Body.String(); strings.Contains(metrics, "secret") {
		t.Errorf("the query is in\n%s", metrics)
	}
	// A python transform reads the message, decoded, as data.
	checkPythonProbe(t, server, "/probe?collector=feedpy&target=ws://"+stub.Addr+"/py", `feed_queue{path="/py"} 7`)
}
