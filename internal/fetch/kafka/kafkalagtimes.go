package kafka

import (
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/hook"
)

// request.lag_timestamps: a group's lag in seconds from the time the first
// message it has not read was written, as the message says, in place of
// the estimate from the scrapes' offsets (kafkalag.go). A scrape asks each
// leader for the message at each lagging group's committed offset (Fetch
// v4), and only the header of the record batch that holds it: a broker
// answers a partition's log from the batch that holds the offset asked on,
// cut at partition_max_bytes, but for the first batch of the request, which
// it answers whole. The header says when the batch's first record was
// written, or, for a topic of message.timestamp.type LogAppendTime, when
// the broker appended the batch; neither is compressed. A record later in
// the batch was written no earlier, so the lag is that of the batch, to
// within the producer's batching, milliseconds. A partition whose message
// cannot be read so keeps the estimate.

// kafkaBatchHeader is the bytes of a record batch up to its records:
// base_offset int64, batch_length int32, partition_leader_epoch int32,
// magic int8, crc uint32, attributes int16, last_offset_delta int32,
// base_timestamp int64, max_timestamp int64, producer_id int64,
// producer_epoch int16, base_sequence int32 and records count int32.
const kafkaBatchHeader = 61

// kafkaLagTimesBytes bounds what a scrape asks of a leader at once
// (Fetch's max_bytes): the headers of its partitions and the first batch
// whole. A test sets a smaller one.
var kafkaLagTimesBytes = hook.New[int32](4 << 20)

// kafkaMessageAt is a message by its partition and offset.
type kafkaMessageAt struct {
	key    kafkaPartitionKey
	offset int64
}

// messageTimes asks each leader when the message at each of wanted was
// written, in Unix milliseconds. A message whose batch does not say is left
// out, and the partitions the brokers refused, or that could not be asked,
// are one error of doc.
func (k *kafkaCluster) messageTimes(wanted []kafkaMessageAt, leaders map[kafkaPartitionKey]int32, failed func(error) bool) (map[kafkaMessageAt]int64, error) {
	byLeader := map[int32][]kafkaMessageAt{}
	for _, m := range wanted {
		if leader, ok := leaders[m.key]; ok && leader >= 0 {
			byLeader[leader] = append(byLeader[leader], m)
		}
	}
	var mu sync.Mutex
	times := map[kafkaMessageAt]int64{}
	refused, first := 0, ""
	for id, err := range k.each(slices.Sorted(maps.Keys(byLeader)), func(id int32, conn *kafkaConn) error {
		// A request asks a partition once: two groups at two offsets of it
		// are asked in two.
		for round := byLeader[id]; len(round) > 0; {
			var ask, later []kafkaMessageAt
			seen := map[kafkaPartitionKey]bool{}
			for _, m := range round {
				if seen[m.key] {
					later = append(later, m)
					continue
				}
				seen[m.key] = true
				ask = append(ask, m)
			}
			got, errs, err := fetchBatchTimes(conn, ask)
			if err != nil {
				return err
			}
			mu.Lock()
			maps.Copy(times, got)
			for _, e := range errs {
				if refused++; first == "" {
					first = e
				}
			}
			mu.Unlock()
			round = later
		}
		return nil
	}) {
		err = fmt.Errorf("asking broker %d for the messages at the groups' committed offsets: %w", id, err)
		if failed(err) {
			return nil, err
		}
	}
	if refused > 0 {
		err := fmt.Errorf("the message at %d of the groups' committed offsets could not be read, their lag_seconds estimated; the first: %s", refused, first)
		if failed(err) {
			return nil, err
		}
	}
	return times, nil
}

// fetchBatchTimes asks a leader for the header of the record batch holding
// each message of ask (Fetch v4), each partition once, and returns when
// each was written, as the batch says, and why a partition could not be
// read. A partition whose log no longer holds the offset, cut by its
// retention, has its lag estimated without an error.
func fetchBatchTimes(conn *kafkaConn, ask []kafkaMessageAt) (map[kafkaMessageAt]int64, []string, error) {
	byTopic := map[string][]kafkaMessageAt{}
	for _, m := range ask {
		byTopic[m.key.topic] = append(byTopic[m.key.topic], m)
	}
	w := kafkaWriter{}
	w.int32(-1)                       // replica_id: a client
	w.int32(0)                        // max_wait_ms: what there is now
	w.int32(0)                        // min_bytes
	w.int32(kafkaLagTimesBytes.Get()) // max_bytes
	w.int8(0)                         // isolation_level: read uncommitted
	topics := slices.Sorted(maps.Keys(byTopic))
	w.array(len(topics))
	for _, topic := range topics {
		w.string(topic)
		w.array(len(byTopic[topic]))
		for _, m := range byTopic[topic] {
			w.int32(m.key.partition)
			w.int64(m.offset)
			w.int32(kafkaBatchHeader)
		}
	}
	r, err := conn.roundTrip(kafkaFetch, kafkaFetch.version, w.b)
	if err != nil {
		return nil, nil, err
	}
	offsets := map[kafkaPartitionKey]int64{}
	for _, m := range ask {
		offsets[m.key] = m.offset
	}
	times := map[kafkaMessageAt]int64{}
	var errs []string
	r.int32() // throttle_time_ms
	for n := r.array(6); n > 0; n-- {
		topic := r.string()
		for m := r.array(30); m > 0; m-- {
			key := kafkaPartitionKey{topic, r.int32()}
			code := r.int16()
			r.int64() // high_watermark
			r.int64() // last_stable_offset
			for a := r.array(16); a > 0; a-- {
				r.int64() // producer_id
				r.int64() // first_offset
			}
			records := r.bytes()
			offset, asked := offsets[key]
			switch {
			case r.err != nil || !asked:
			case code == 0:
				if at, ok := kafkaBatchTime(records, offset); ok {
					times[kafkaMessageAt{key, offset}] = at
				}
			case code != 1: // OFFSET_OUT_OF_RANGE: retention cut the log past it
				errs = append(errs, fmt.Sprintf("%s partition %d: %s", key.topic, key.partition, kafkaError(code)))
			}
		}
	}
	if err := conn.decoded(kafkaFetch, r); err != nil {
		return nil, nil, err
	}
	return times, errs, nil
}

// kafkaBatchTime is when the message at offset was written, in Unix
// milliseconds, as the header of the first batch of records says, which a
// broker answers from the batch that holds the offset, or from the next one
// when compaction took the offset's record out: that batch's first record
// is then the first the group has not read. false when it does not say: no
// batch, one of message format v0 or v1, which Kafka wrote before 0.11, one
// that ends before the offset, or one without a time.
func kafkaBatchTime(records []byte, offset int64) (int64, bool) {
	if len(records) < 43 || records[16] != 2 {
		return 0, false
	}
	base := int64(binary.BigEndian.Uint64(records))                    //nolint:gosec // the field's bits
	last := base + int64(int32(binary.BigEndian.Uint32(records[23:]))) //nolint:gosec // the field's bits
	attributes := binary.BigEndian.Uint16(records[21:])
	at := int64(binary.BigEndian.Uint64(records[27:])) //nolint:gosec // the field's bits
	if attributes&0x08 != 0 {                          // LogAppendTime: the broker's, in max_timestamp
		at = int64(binary.BigEndian.Uint64(records[35:])) //nolint:gosec // the field's bits
	}
	if offset > last || at < 0 {
		return 0, false
	}
	return at, true
}

// kafkaLagSince is the seconds from the Unix milliseconds written to at,
// none for a time past it, as a producer's clock ahead of the exporter's
// gives.
func kafkaLagSince(written int64, at time.Time) *float64 {
	lag := max(float64(at.UnixMilli()-written)/1000, 0)
	return &lag
}
