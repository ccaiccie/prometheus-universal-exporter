//go:build request_type_kafka && (!select_request_types || request_type_http)

package exporter

import "testing"

// A debug run of a kafka collector shows one request in its timeline, the
// METADATA of kafka://, though it asked both brokers of the cluster, with
// its first connection's phases, as KAFKA.md has it.
func TestADebugRunOfAKafkaCollectorShowsOneRequestWithItsFirstConnectionsPhases(t *testing.T) {
	addr := localhostOf(t, kafkaTestCluster(t))
	checkDebugTimeline(t, `collectors:
  - name: kafka
    request:
      type: kafka
    transform:
      type: jq
    metrics:
      - name: kafka_brokers
        expression: .brokers | length
`, "kafka", addr, unreachableAddr(t), "", []timelineEntry{{"METADATA", "kafka://" + addr, "2 brokers, 1 topics, 1 groups"}})
}
