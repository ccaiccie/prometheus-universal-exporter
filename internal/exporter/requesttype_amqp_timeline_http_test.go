//go:build request_type_amqp && (!select_request_types || request_type_http)

package exporter

import (
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A debug run of an amqp collector shows one request in its timeline, the
// DECLARE-PASSIVE of its queues, with its connection's phases, as AMQP.md
// has it; the account's password is in no part of the run's answer.
func TestADebugRunOfAnAMQPCollectorShowsOneRequestWithItsConnectionsPhases(t *testing.T) {
	addr := localhostOf(t, amqpTestBroker(t))
	password := testutil.WriteIn(t, t.TempDir(), "password", "hunter2")
	checkDebugTimeline(t, strings.ReplaceAll(`collectors:
  - name: broker
    request:
      type: amqp
      queues: [orders, gone]
      username: exporter
      password_file: PASSWORD
    transform:
      type: jq
    metrics:
      - name: amqp_queues
        expression: .queues | length
`, "PASSWORD", password), "broker", addr, unreachableAddr(t), "hunter2", []timelineEntry{{"DECLARE-PASSIVE", "amqp://" + addr, "2 queues asked of RabbitMQ 4.0.2"}})
}
