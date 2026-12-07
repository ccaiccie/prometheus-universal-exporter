package gcpmonitoring

import (
	"fmt"
	"os"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/fetchtest"
)

// TestMain runs the tests as internal/fetch's run (fetchtest.Main).
// gcpmonitoring is built on the http type's parts (fetch.HTTP), which a
// build with none of http, graphite, jmx and gcpmonitoring, such as one
// with dns alone, leaves out; such a build has no gcpmonitoring to test.
func TestMain(m *testing.M) {
	if fetch.HTTP.ValidateRequest == nil {
		fmt.Println("this build has no http parts (fetch.HTTP), so no gcpmonitoring: its tests are not run")
		os.Exit(0)
	}
	os.Exit(fetchtest.Main(m))
}
