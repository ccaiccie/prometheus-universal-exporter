//go:build request_type_mqtt

package exporter

import (
	"io"
	"net"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// An mqtt collector's probe gives the series its jq rules read from the
// document of the messages, a topic's level filled from the probe; the
// verbose self-metrics label the scrape with mqtt://host:port and SUBSCRIBE.
func TestAnMQTTCollectorProbe(t *testing.T) {
	stub := testutil.NewTCPStub(t, func(conn net.Conn) {
		// Each packet of the client's is short: a first byte, a length
		// and that many bytes.
		packet := func() (byte, []byte) {
			head := make([]byte, 2)
			if _, err := io.ReadFull(conn, head); err != nil {
				return 0, nil
			}
			rest := make([]byte, head[1])
			_, _ = io.ReadFull(conn, rest)
			return head[0] >> 4, rest
		}
		for {
			switch kind, rest := packet(); kind {
			case 1:
				_, _ = conn.Write([]byte{0x20, 2, 0, 0})
			case 8:
				// The filter subscribed to names the topic published.
				topic := strings.TrimSuffix(string(rest[4:len(rest)-1]), "#") + "temperature"
				_, _ = conn.Write([]byte{0x90, 3, rest[0], rest[1], 0})
				publish := append([]byte{0, byte(len(topic))}, topic...)
				publish = append(publish, `{"celsius":21.5}`...)
				_, _ = conn.Write(append([]byte{0x31, byte(len(publish))}, publish...))
			default:
				return
			}
		}
	})
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
collectors:
  - name: sensors
    request:
      type: mqtt
      topics: ["sites/{{param_site}}/#"]
      max_messages: 1
      window: 20s
    transform:
      type: jq
    metrics:
      - name: sensor_temperature_celsius
        items: .messages[]
        expression: .json.celsius
        labels:
          - name: topic
            expression: .topic
  - name: sensorspy
    request:
      type: mqtt
      topics: [sites/berlin/#]
      max_messages: 1
      window: 20s
    transform:
      type: python
      script: |
        for m in data["messages"]:
            metric(name="sensor_celsius", type="gauge", value=m["json"]["celsius"], labels={"topic": m["topic"]})
    metrics: []
`)
	checkTypeProbe(t, server, typeProbe{
		query:       "/probe?collector=sensors&param_site=berlin&target=" + stub.Addr,
		series:      `sensor_temperature_celsius{topic="sites/berlin/temperature"} 21.5`,
		refused:     "/probe?collector=sensors&param_site=%23&target=" + stub.Addr,
		refusedAs:   "a wildcard in a parameter",
		refusedSays: "a value is one level of a topic",
		scrape:      `http_exporter_scrapes_total{collector="sensors",http_method="SUBSCRIBE",url="mqtt://` + stub.Addr + `"} 1`,
		counted:     []string{`http_exporter_mqtt_messages_total{collector="sensors"}`},
	})
	checkPythonProbe(t, server, "/probe?collector=sensorspy&target="+stub.Addr, `sensor_celsius{topic="sites/berlin/temperature"} 21.5`)
}
