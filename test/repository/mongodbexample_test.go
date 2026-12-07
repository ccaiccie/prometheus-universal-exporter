//go:build request_type_mongodb

package repository

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/exporter"
	"github.com/eenchev/prometheus-universal-exporter/internal/mongotest"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// examples/mongodb writes a server's series as mongodb_exporter names them,
// in a build with the type: its version, uptime, connections, operation
// counters and memory, its replica set's state and members, each
// database's dbStats and, with collection_stats, each collection's storage
// stats. A server outside a replica set, and a database whose dbStats is
// refused, write none of theirs, and no rule of them fails.
func TestTheMongoDBExampleWritesMongoDBExportersSeries(t *testing.T) {
	raw, err := os.ReadFile("examples/mongodb/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	password := testutil.WriteFile(t, "password", "s3cret\n")
	text := strings.Replace(string(raw), "/etc/exporter/mongodb-password", password, 1)
	text = strings.Replace(text, "# collection_stats: true writes", "collection_stats: true # writes", 1)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s := mongotest.Start(t)
	s.Edit(func(s *mongotest.Server) {
		s.Users = map[string]string{"monitor": "s3cret"}
		s.ServerStatus["opcounters"] = map[string]any{"insert": int64(12), "query": int64(40)}
		s.ServerStatus["mem"] = map[string]any{"bits": int32(64), "resident": int32(210)}
		s.ReplSet = map[string]any{"set": "rs0", "myState": int32(1), "members": []any{
			map[string]any{"name": "db1:27017", "stateStr": "PRIMARY", "health": 1.0, "optimeDate": mongotest.Date(1_700_000_000_000)},
			map[string]any{"name": "db2:27017", "stateStr": "(not reachable/healthy)", "health": 0.0},
		}}
		s.Databases = []mongotest.Database{
			{Name: "admin", SizeOnDisk: 40960, Stats: map[string]any{"collections": int32(1), "objects": int64(3), "dataSize": 1024.0, "storageSize": 4096.0, "indexSize": 4096.0}},
			{Name: "shop", SizeOnDisk: 1 << 20, Stats: map[string]any{"collections": int32(1), "objects": int64(1000), "dataSize": 512000.0, "storageSize": 409600.0, "indexSize": 36864.0}, Collections: map[string]map[string]any{
				"orders": {"count": int32(1000), "size": 512000, "storageSize": 409600, "nindexes": int32(1), "totalIndexSize": 36864, "indexSizes": map[string]any{"_id_": 36864}},
			}},
		}
	})
	exp := exporter.NewServer(config.NewManager(cfg, path, testutil.QuietLogger(t)), "python3", testutil.QuietLogger(t))
	probe := func() string {
		t.Helper()
		recorder := httptest.NewRecorder()
		exp.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/probe?collector=mongodb&target="+s.Addr, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%d %s", recorder.Code, recorder.Body)
		}
		return recorder.Body.String()
	}
	body := probe()
	for _, want := range []string{
		`mongodb_version_info{mongodb="7.0.14"} 1`, "mongodb_ss_uptime 3600",
		`mongodb_ss_connections{conn_type="current"} 5`, `mongodb_ss_connections{conn_type="available"} 814`,
		`mongodb_ss_opcounters{legacy_op_type="insert"} 12`, "mongodb_ss_mem_resident 210",
		"mongodb_rs_myState 1",
		`mongodb_rs_members_health{member_idx="db1:27017",member_state="PRIMARY"} 1`,
		`mongodb_rs_members_health{member_idx="db2:27017",member_state="(not reachable/healthy)"} 0`,
		`mongodb_rs_members_optimeDate{member_idx="db1:27017",member_state="PRIMARY"} 1.7e+09`,
		`mongodb_dbstats_dataSize{database="shop"} 512000`, `mongodb_dbstats_objects{database="admin"} 3`,
		`mongodb_dbstats_storageSize{database="shop"} 409600`, `mongodb_dbstats_indexSize{database="shop"} 36864`,
		`mongodb_dbstats_collections{database="shop"} 1`,
		`mongodb_collstats_storageStats_count{collection="orders",database="shop"} 1000`,
		`mongodb_collstats_storageStats_storageSize{collection="orders",database="shop"} 409600`,
		`mongodb_collstats_storageStats_totalIndexSize{collection="orders",database="shop"} 36864`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("no %q in\n%s", want, body)
		}
	}
	if strings.Contains(body, "rule_failures") || strings.Contains(body, `member_idx="db2:27017",member_state="(not reachable/healthy)"} 1.7`) {
		t.Errorf("a rule failed, or a member without an optime has one:\n%s", body)
	}
	s.Edit(func(s *mongotest.Server) { s.ReplSet, s.Refuse["dbStats"] = nil, true })
	body = probe()
	for _, absent := range []string{"mongodb_rs_", "mongodb_dbstats_", "rule_failures"} {
		if strings.Contains(body, absent) {
			t.Errorf("%q outside a replica set and without dbStats:\n%s", absent, body)
		}
	}
	if !strings.Contains(body, `mongodb_collstats_storageStats_count{collection="orders",database="shop"} 1000`+"\n") {
		t.Errorf("no collection's stats without dbStats:\n%s", body)
	}
}
