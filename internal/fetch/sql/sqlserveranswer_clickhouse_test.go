//go:build sql_driver_clickhouse

package sql

import (
	"testing"

	chproto "github.com/ClickHouse/clickhouse-go/v2/lib/proto"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
)

// The clickhouse driver tells ClickHouse's exception, whose message quotes the statement, by its code; a network failure is not the server's.
func TestTheClickHouseDriverTellsTheServersErrorByItsCode(t *testing.T) {
	checkServerAnswer(t, fetch.SQLDriverClickHouse, &chproto.Exception{Code: 62, Name: "DB::Exception", Message: "Syntax error: failed at position 8 (secret_column): SELECT secret_column FROM"}, "code 62")
	checkNotServerAnswer(t, fetch.SQLDriverClickHouse, sqlRefused)
}
