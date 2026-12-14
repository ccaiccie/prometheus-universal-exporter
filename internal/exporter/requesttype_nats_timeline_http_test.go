//go:build request_type_nats && (!select_request_types || request_type_http)

package exporter

import "testing"

// A debug run of a nats collector shows one request in its timeline, the
// PING, with its connection's phases, though it asked JetStream of a stream
// too, as NATS.md has it.
func TestADebugRunOfANATSCollectorShowsOneRequestWithItsConnectionsPhases(t *testing.T) {
	addr := localhostOf(t, natsTestServer(t))
	checkDebugTimeline(t, `collectors:
  - name: bus
    request:
      type: nats
      jetstream: true
      streams: [ORDERS]
    transform:
      type: jq
    metrics:
      - name: nats_streams
        expression: .streams | length
`, "bus", addr, unreachableAddr(t), "", []timelineEntry{{"PING", "nats://" + addr, "PONG after …"}})
}
