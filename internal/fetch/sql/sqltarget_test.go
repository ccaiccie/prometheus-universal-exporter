package sql

import (
	"context"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A probe's sql target that ends in a colon, with no port after it, fails
// the scrape saying what to write, and makes no connection; an IPv6
// address keeps its brackets wherever the target is written again, without
// a port too, as a collector whose driver names none has it.
func TestASQLTargetWithAnEmptyPortIsRefusedAndIPv6KeepsItsBrackets(t *testing.T) {
	f := newSQLFixture(t)
	c := f.collector(t, "db", fetch.SQLDriverPostgres, "q")
	for _, target := range []string{"db.example:", "[::1]:", "[2001:db8::1]:"} {
		want := `target "` + target + `" ends in a colon with no port after it; write the port after the colon, or leave the colon out for the driver's port`
		if _, err := fetch.FetchCollector(context.Background(), target, c, fetch.RequestOverrides{}, nil); err == nil || err.Error() != want {
			t.Errorf("%s: %v\nwant %s", target, err, want)
		}
	}
	if opened := f.db.Opened(); opened != 0 {
		t.Errorf("%d connections made to targets with no port", opened)
	}
	unknown := &model.Collector{Name: "x", Request: model.RequestConfig{Type: fetch.RequestTypeSQL, Own: SQLConfig{Driver: "db2"}}}
	for target, want := range map[string]string{"[::1]": "[::1]", "[2001:DB8::1]": "[2001:db8::1]", "[::1]:7": "[::1]:7", "db.example": "db.example"} {
		if address, err := parseSQLTarget(unknown, target); err != nil || address.hostPort != want {
			t.Errorf("%s: %q %v, want %q", target, address.hostPort, err, want)
		}
	}
}
