//go:build !select_request_types || (request_type_http && request_type_graphite)

package grpc

import (
	"net/url"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	// The graphite type registers its probe parameters when it is imported.
	_ "github.com/eenchev/prometheus-universal-exporter/internal/fetch/graphite"
)

// The probe parameters a grpc collector refuses: those of http and of
// graphite, named together. TestGRPCProbeParameters has those it takes.
func TestGRPCProbeParametersOfOtherTypesAreRefused(t *testing.T) {
	c := validGRPC(t, grpcCollector())
	err := fetch.CheckOverrideParams(c, url.Values{"method": {"GET"}, "path": {"/x"}, "body": {"b"}, "from": {"-1h"}})
	if err == nil || !strings.Contains(err.Error(), "body, from, method, path do not apply") {
		t.Fatalf("%v", err)
	}
}
