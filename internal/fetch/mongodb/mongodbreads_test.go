package mongodb

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/mongotest"
)

// With compression: zlib, hello offers zlib, and a server that takes it is
// sent every command but hello and the login's compressed, and answers so;
// the document names the compressor. A server that does not take it is
// spoken to uncompressed, and none is named. Without the key, hello offers
// none.
func TestAMongoDBScrapeCompressesWithZlib(t *testing.T) {
	s := replicaServer(t)
	s.Edit(func(s *mongotest.Server) { s.Compressors = []string{"snappy", "zlib"} })
	zlib := mongoCollector(t, func(c *model.Collector, own *MongoDBConfig) {
		withAccount(t, "monitor", "s3cret")(c, own)
		own.Compression, own.CollectionStats = "zlib", true
	})
	doc, _, err := mongoDoc(t, zlib, s.Addr)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Compression != "zlib" || doc.ServerStatus == nil || len(doc.Collections) != 2 || len(doc.Errors) != 0 {
		t.Fatalf("compression %q, collections %+v, errors %q", doc.Compression, doc.Collections, doc.Errors)
	}
	compressed := s.Compressed()
	for _, name := range []string{"hello", "saslStart", "saslContinue"} {
		if slices.Contains(compressed, name) {
			t.Errorf("%s was sent compressed: %q", name, compressed)
		}
	}
	for _, name := range []string{"buildInfo", "serverStatus", "listDatabases", "aggregate", "getMore"} {
		if !slices.Contains(compressed, name) {
			t.Errorf("%s was not sent compressed: %q", name, compressed)
		}
	}

	s.Edit(func(s *mongotest.Server) { s.Compressors = nil })
	before := len(s.Compressed())
	if doc, _, err := mongoDoc(t, zlib, s.Addr); err != nil || doc.Compression != "" || doc.ServerStatus == nil || len(s.Compressed()) != before {
		t.Errorf("a server that takes no compressor: %v, compression %q", err, doc.Compression)
	}
	s.Edit(func(s *mongotest.Server) { s.Compressors = []string{"zlib"} })
	if doc, _, err := mongoDoc(t, mongoCollector(t, withAccount(t, "monitor", "s3cret")), s.Addr); err != nil || doc.Compression != "" || len(s.Compressed()) != before {
		t.Errorf("without the key: %v, compression %q", err, doc.Compression)
	}
}

// With index_stats, each chosen database's collections' indexes are read
// ($indexStats): an index's operations summed over the shards that answer
// it, since the earliest of theirs. With top, the time the server spent on
// each collection of the chosen databases and the operations it ran, by
// kind, in seconds; top's note and the databases not chosen left out. A
// server that does not answer top, as mongos, leaves it null and says so.
// Without either, neither is read.
func TestAMongoDBScrapeReadsIndexUseAndTop(t *testing.T) {
	s := replicaServer(t)
	s.Edit(func(s *mongotest.Server) {
		s.Databases[1].Indexes = map[string][]map[string]any{
			"orders": {
				{"name": "_id_", "shard": "a", "accesses": map[string]any{"ops": int64(40), "since": mongotest.Date(1_700_000_100_000)}},
				{"name": "_id_", "shard": "b", "accesses": map[string]any{"ops": int64(2), "since": mongotest.Date(1_700_000_000_000)}},
			},
			"customers": {{"name": "email_1", "accesses": map[string]any{"ops": int64(7), "since": mongotest.Date(1_700_000_000_000)}}},
		}
		s.Top = map[string]any{
			"note":        "all times in microseconds",
			"shop.orders": map[string]any{"total": map[string]any{"time": int64(2_500_000), "count": int64(30)}, "queries": map[string]any{"time": int64(500_000), "count": int64(10)}},
			"admin.users": map[string]any{"total": map[string]any{"time": int64(1), "count": int64(1)}},
		}
	})
	c := mongoCollector(t, func(c *model.Collector, own *MongoDBConfig) {
		withAccount(t, "monitor", "s3cret")(c, own)
		own.IndexStats, own.Top, own.Databases = true, true, []string{"shop"}
	})
	doc, _, err := mongoDoc(t, c, s.Addr)
	if err != nil {
		t.Fatal(err)
	}
	var indexes []string
	for _, i := range doc.Indexes {
		indexes = append(indexes, i.Database+"."+i.Collection+"."+i.Name+"="+fmtFloat(i.Accesses)+"@"+fmtFloat(*i.Since))
	}
	if want := []string{"shop.customers.email_1=7@1700000000", "shop.orders._id_=42@1700000000"}; !slices.Equal(indexes, want) || doc.Collections != nil || len(doc.Errors) != 0 {
		t.Errorf("indexes %q, want %q; collections %v, errors %q", indexes, want, doc.Collections, doc.Errors)
	}
	if len(doc.Top) != 1 || doc.Top[0].Database != "shop" || doc.Top[0].Collection != "orders" || doc.Top[0].Operations["total"] != (mongoTopUsed{2.5, 30}) || doc.Top[0].Operations["queries"] != (mongoTopUsed{0.5, 10}) || len(doc.Top[0].Operations) != 2 {
		t.Errorf("top %+v", doc.Top)
	}

	s.Edit(func(s *mongotest.Server) { s.Top = nil })
	doc, _, err = mongoDoc(t, c, s.Addr)
	if err != nil || doc.Top != nil || len(doc.Errors) != 1 || !strings.Contains(doc.Errors[0], "answered top with error 59") {
		t.Errorf("a server without top: %v, top %v, errors %q", err, doc.Top, doc.Errors)
	}
	asked := len(s.Asked())
	if doc, _, err := mongoDoc(t, mongoCollector(t, withAccount(t, "monitor", "s3cret")), s.Addr); err != nil || doc.Indexes != nil || doc.Top != nil || slices.Contains(s.Asked()[asked:], "top") || slices.Contains(s.Asked()[asked:], "aggregate") {
		t.Errorf("without the keys: %v, asked %q", err, s.Asked()[asked:])
	}
}

func fmtFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
