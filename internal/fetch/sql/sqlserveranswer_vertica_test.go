//go:build sql_driver_vertica

package sql

import (
	"testing"

	vertigo "github.com/vertica/vertica-sql-go"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
)

// The vertica driver tells Vertica's error by its SQLSTATE; a network failure is not the server's.
func TestTheVerticaDriverTellsTheServersErrorByItsCode(t *testing.T) {
	checkServerAnswer(t, fetch.SQLDriverVertica, &vertigo.VError{Severity: "FATAL", ErrorCode: "3781", SQLState: "28000", Message: "Invalid username or password"}, "SQLSTATE 28000")
	checkNotServerAnswer(t, fetch.SQLDriverVertica, sqlRefused)
}
