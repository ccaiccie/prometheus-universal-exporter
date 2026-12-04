package kafka

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/kafkatest"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// commitsOf is a document's offset commits, one "group/topic=commits" each.
func commitsOf(doc kafkaDocument) []string {
	out := []string{}
	for _, c := range doc.OffsetCommits {
		out = append(out, c.Group+"/"+c.Topic+"="+strconv.FormatInt(c.Commits, 10))
	}
	return out
}

// setOffsets gives __consumer_offsets its partitions: the batches of each,
// its offsets from oldest to the last batch's end.
func setOffsets(k *kafkatest.Cluster, oldest []int64, batches ...[]kafkatest.Batch) {
	k.Edit(func(c *kafkatest.Cluster) {
		var partitions []kafkatest.Partition
		for i, b := range batches {
			p := kafkatest.Partition{Leader: int32(i + 1), Replicas: []int32{int32(i + 1)}, ISR: []int32{int32(i + 1)}, Batches: b, Oldest: oldest[i], Newest: oldest[i]} //nolint:gosec // a few partitions
			if len(b) > 0 {
				p.Newest = b[len(b)-1].Last + 1
			}
			partitions = append(partitions, p)
		}
		for i := range c.Topics {
			if c.Topics[i].Name == kafkaOffsetsTopic {
				c.Topics[i].Partitions = partitions
			}
		}
	})
}

// With request.offset_commits, a scrape reads what each partition of
// __consumer_offsets gained since the scrape before, of every leader, and
// counts the commits in it by group and topic, from the first scrape on: a
// commit's record of either key version, in a batch uncompressed or
// gzipped, counts; a deletion of one, a group's metadata and a control
// batch do not. The counts are kept from one scrape to the next, and a
// scrape that reads nothing new keeps them. A batch compressed otherwise is
// passed over and named among the errors, and those after it read; a
// partition whose log no longer holds the offset read to says so, and is
// read again from its newest offset. The groups and topics chosen are
// counted alone. Without the key Fetch is not sent and the document has no
// counts.
func TestAKafkaScrapeCountsTheOffsetCommits(t *testing.T) {
	k := kafkaCluster3(t, false)
	setOffsets(k, []int64{0, 0}, nil, nil)
	c := kafkaCollector(t, func(_ *model.Collector, own *KafkaConfig) { own.OffsetCommits = true })
	scrape := func(c *model.Collector) kafkaDocument {
		t.Helper()
		doc, err := kafkaDoc(t, c, k.Brokers[0].Addr)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	if doc := scrape(c); doc.OffsetCommits == nil || len(doc.OffsetCommits) != 0 || len(doc.Errors) != 1 {
		t.Fatalf("the first scrape: commits %v, errors %q", commitsOf(doc), doc.Errors)
	}

	orders := kafkatest.Commit{Group: "billing", Topic: "orders"}
	setOffsets(k, []int64{0, 0},
		[]kafkatest.Batch{
			kafkatest.CommitBatch(0, 0, false, orders, orders, kafkatest.Commit{Group: "audit", Topic: "payments"},
				kafkatest.Commit{Group: "billing", Topic: "orders", Tombstone: true}, kafkatest.Commit{Group: "billing", Metadata: true}),
			kafkatest.CommitBatch(5, 1, false, orders),
		},
		[]kafkatest.Batch{
			kafkatest.CommitBatch(0, 0, true, orders),
			kafkatest.CommitBatch(1, 0, false, kafkatest.Commit{Group: "billing", Topic: "payments"}),
		})
	want := []string{"audit/payments=1", "billing/orders=3", "billing/payments=1"}
	if got := commitsOf(scrape(c)); !slices.Equal(got, want) {
		t.Errorf("after the commits: %v, want %v", got, want)
	}
	if got := commitsOf(scrape(c)); !slices.Equal(got, want) {
		t.Errorf("a scrape that reads nothing new: %v, want %v", got, want)
	}

	k.Edit(func(cl *kafkatest.Cluster) {
		for i := range cl.Topics {
			if cl.Topics[i].Name == kafkaOffsetsTopic {
				p := &cl.Topics[i].Partitions[0]
				p.Batches = append(p.Batches, kafkatest.CommitBatch(6, 2, false, orders), kafkatest.CommitBatch(7, 0, false, orders))
				p.Newest = 8
				// Partition 1's log was cut past where it was read to.
				q := &cl.Topics[i].Partitions[1]
				q.Oldest, q.Newest, q.Batches = 10, 12, nil
			}
		}
	})
	doc := scrape(c)
	if got := commitsOf(doc); !slices.Equal(got, []string{"audit/payments=1", "billing/orders=4", "billing/payments=1"}) {
		t.Errorf("past a batch of snappy: %v", got)
	}
	joined := strings.Join(doc.Errors, "\n")
	if !strings.Contains(joined, "compressed with snappy, which the kafka type does not read") || !strings.Contains(joined, "partition 1 of broker 2: OFFSET_OUT_OF_RANGE") {
		t.Errorf("errors %q", doc.Errors)
	}
	k.Edit(func(cl *kafkatest.Cluster) {
		for i := range cl.Topics {
			if cl.Topics[i].Name == kafkaOffsetsTopic {
				q := &cl.Topics[i].Partitions[1]
				q.Batches = []kafkatest.Batch{kafkatest.CommitBatch(12, 0, false, kafkatest.Commit{Group: "billing", Topic: "payments"})}
				q.Newest = 13
			}
		}
	})
	if doc := scrape(c); !slices.Contains(commitsOf(doc), "billing/payments=1") || len(doc.Errors) != 1 {
		t.Errorf("started again at the newest offset, so the commit at it is not counted: %v, errors %q", commitsOf(doc), doc.Errors)
	}
	if doc := scrape(c); !slices.Contains(commitsOf(doc), "billing/payments=1") {
		t.Errorf("a scrape after it: %v", commitsOf(doc))
	}

	narrow := kafkaCollector(t, func(_ *model.Collector, own *KafkaConfig) {
		own.OffsetCommits, own.ExcludeGroups, own.ExcludeTopics = true, []string{"audit"}, []string{"payments"}
	})
	if got := commitsOf(scrape(narrow)); !slices.Equal(got, []string{"billing/orders=4"}) {
		t.Errorf("the chosen groups and topics alone: %v", got)
	}

	before := 0
	for _, a := range k.Asked() {
		if a.API == kafkatest.Fetch {
			before++
		}
	}
	if doc := scrape(kafkaCollector(t, nil)); doc.OffsetCommits != nil {
		t.Errorf("without the key: %v", commitsOf(doc))
	}
	after := 0
	for _, a := range k.Asked() {
		if a.API == kafkatest.Fetch {
			after++
		}
	}
	if after != before || before == 0 {
		t.Errorf("Fetch sent %d times before the scrape without the key and %d after", before, after)
	}
}

// A record batch that does not match its CRC is passed over and named, and
// the partition read on past it.
func TestACorruptCommitBatchIsPassedOver(t *testing.T) {
	good := kafkatest.CommitBatch(0, 0, false, kafkatest.Commit{Group: "g", Topic: "t"})
	bad := kafkatest.CommitBatch(1, 0, false, kafkatest.Commit{Group: "g", Topic: "t"})
	bad.Raw[len(bad.Raw)-1] ^= 0xff
	part := readCommits(append(append([]byte{}, bad.Raw...), good.Raw...), 0)
	if !strings.Contains(part.err, "does not match its CRC") || part.commits[kafkaCommitKey{"g", "t"}] != 1 || part.next != 1 {
		t.Errorf("err %q, commits %v, next %d", part.err, part.commits, part.next)
	}
	// A batch cut short at the end is left for the next scrape.
	part = readCommits(good.Raw[:len(good.Raw)-3], 0)
	if part.next != -1 || len(part.commits) != 0 {
		t.Errorf("a batch cut short: next %d, commits %v", part.next, part.commits)
	}
}
