//go:build request_type_chrony

package repository

import "testing"

// The keys of a chrony collector get one verdict from the schema and the
// exporter, left out, written "", written well and written badly.
func TestSchemaAndExporterAgreeOnChronyKeysWrittenEmpty(t *testing.T) {
	checkSchemaKeys(t, chronySchemaKeys())
}
