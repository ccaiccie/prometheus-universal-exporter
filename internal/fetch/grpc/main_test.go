package grpc

import (
	"os"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/fetchtest"
)

// testsGRPCConnectTimeout is what an attempt to connect to a grpc target
// has in the tests (fetchtest.Main), where the exporter gives it twenty
// seconds.
const testsGRPCConnectTimeout = 30 * time.Second

// TestMain runs the tests as internal/fetch's run (fetchtest.Main).
func TestMain(m *testing.M) {
	os.Exit(fetchtest.Main(m))
}
