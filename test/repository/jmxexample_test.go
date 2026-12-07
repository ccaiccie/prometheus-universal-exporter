//go:build request_type_jmx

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
	"github.com/eenchev/prometheus-universal-exporter/internal/jolokiatest"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// examples/jmx writes a JVM's memory, threads, classes and garbage
// collectors by its jq rules, in a build with the type, the collection time
// in seconds; and every MBean in jmx_exporter's names through its
// jmx_exporter collector, the garbage collectors' last collection left out.
func TestTheJMXExampleWritesAJVMsSeries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	raw, err := os.ReadFile("examples/jmx/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	agent := jolokiatest.Start(t)
	agent.Edit(func(a *jolokiatest.Agent) {
		a.MBeans = map[string]map[string]any{
			"java.lang:type=Memory": {
				"HeapMemoryUsage":    map[string]any{"init": 100, "used": 4000, "committed": 8000, "max": 16000},
				"NonHeapMemoryUsage": map[string]any{"init": 10, "used": 300, "committed": 500, "max": -1},
			},
			"java.lang:type=Threading":    {"ThreadCount": 21, "DaemonThreadCount": 17, "PeakThreadCount": 23},
			"java.lang:type=ClassLoading": {"LoadedClassCount": 4200},
			"java.lang:name=G1 Young Generation,type=GarbageCollector": {
				"CollectionCount": 12, "CollectionTime": 40,
				"LastGcInfo": map[string]any{"duration": 3, "memoryUsageAfterGc": map[string]any{"G1 Eden Space": map[string]any{"used": 0}}},
			},
			"kafka.server:type=BrokerTopicMetrics,name=MessagesInPerSec": {"Count": 1500},
		}
	})
	exp := exporter.NewServer(config.NewManager(cfg, path, testutil.QuietLogger(t)), "python3", testutil.QuietLogger(t))
	probe := func(collector string) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		exp.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/probe?collector="+collector+"&target="+agent.URL, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", collector, recorder.Code, recorder.Body)
		}
		return recorder.Body.String()
	}
	body := probe("jvm")
	for _, want := range []string{
		`jvm_memory_used_bytes{area="heap"} 4000`, `jvm_memory_used_bytes{area="nonheap"} 300`,
		`jvm_memory_committed_bytes{area="heap"} 8000`, `jvm_memory_max_bytes{area="nonheap"} -1`,
		"jvm_threads_current 21", "jvm_threads_daemon 17", "jvm_threads_peak 23", "jvm_classes_currently_loaded 4200",
		`jvm_gc_collection_count_total{gc="G1 Young Generation"} 12`, `jvm_gc_collection_seconds_total{gc="G1 Young Generation"} 0.04`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("no %q in\n%s", want, body)
		}
	}
	if strings.Contains(body, "rule_failures") {
		t.Errorf("a rule failed:\n%s", body)
	}
	body = probe("jmx_exporter")
	for _, want := range []string{
		"java_lang_Memory_HeapMemoryUsage_used 4000", "java_lang_Threading_ThreadCount 21",
		`java_lang_G1_Young_Generation_CollectionCount{type="GarbageCollector"} 12`,
		`kafka_server_BrokerTopicMetrics_Count{name="MessagesInPerSec"} 1500`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("no %q in\n%s", want, body)
		}
	}
	if strings.Contains(body, "LastGcInfo") {
		t.Errorf("the last collection is not left out:\n%s", body)
	}
}
