//go:build request_type_amqp && request_type_nats

package allocator

import "testing"

// The allocator, built with the opt-in amqp and nats types as the
// exporters it serves are, takes their collectors, static targets and
// probe jobs: a broker and a server are targets it allocates as any other,
// the files a collector names are the replicas', and a nats target that is
// a URL is refused.
func TestTheAllocatorTakesAMQPAndNATSCollectors(t *testing.T) {
	targets := "interval: 1m\ntargets:\n  - name: broker_1\n    collector: broker\n    target: amqps://rabbit1.example.com\n  - name: bus_1\n    collector: bus\n    target: "
	checkAllocatorTakes(t, optInInputs{
		collectors: `collectors:
  - name: broker
    request:
      type: amqp
      username: monitor
      password_file: MISSING/password
      queues: [orders]
      tls:
        ca_file: MISSING/ca.pem
    transform: {type: jq}
    metrics:
      - name: amqp_queue_messages
        expression: .queues[0].messages
  - name: bus
    request:
      type: nats
      bearer_token_file: MISSING/token
      jetstream: true
      streams: [ORDERS]
    transform: {type: jq}
    metrics:
      - name: nats_rtt_seconds
        expression: .rtt_seconds
`,
		targets: targets + "nats1.example.com\n",
		probes:  "probe_jobs:\n  - name: brokers\n    collector: broker\n    targets: ['rabbit2.example.com:5672']\n  - name: buses\n    collector: bus\n    targets: ['tls://nats2.example.com']\n",
		refused: targets + "http://nats1.example.com\n",
		why:     "has the scheme http://",
	})
}
