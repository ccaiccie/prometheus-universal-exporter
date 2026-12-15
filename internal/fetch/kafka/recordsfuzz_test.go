package kafka

import "testing"

// FuzzKafkaRecordReadersReadAnyBatches holds readCommits and
// kafkaBatchTime to any bytes: they read the batches or pass them over,
// never panicking (go test -run=^$ -fuzz=FuzzKafkaRecordReadersReadAnyBatches ./internal/fetch/kafka).
func FuzzKafkaRecordReadersReadAnyBatches(f *testing.F) {
	batch := make([]byte, 12+49)
	batch[12+4] = 2
	batch[11] = 49
	f.Add(batch, int64(0))
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 5, 0, 0, 0, 0, 1}, int64(1))
	f.Fuzz(func(t *testing.T, b []byte, from int64) {
		readCommits(b, from)
		kafkaBatchTime(b, from)
	})
}
