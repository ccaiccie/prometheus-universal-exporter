//go:build !select_request_types || request_type_http || request_type_graphite

package fetch

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// checkTargetFilesAreRead checks FileWarnings of static targets of c, a
// collector whose own files, if any, are missing
// (testutil.CheckTargetFilesAreRead).
func checkTargetFilesAreRead(t *testing.T, c *model.Collector, password bool) {
	t.Helper()
	account := func(file string) model.TargetRequestConfig { return model.TargetRequestConfig{PasswordFile: file} }
	testutil.CheckTargetFilesAreRead(t, c.Name, password, account, func(s *model.StaticTarget) []string { return FileWarnings(c, s) })
}
