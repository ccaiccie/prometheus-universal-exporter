//go:build request_type_ipmi

package repository

import "testing"

// The keys of an ipmi collector get one verdict from the schema and the
// exporter, left out, written "", written well and written badly.
func TestSchemaAndExporterAgreeOnIPMIKeysWrittenEmpty(t *testing.T) {
	checkSchemaKeys(t, ipmiSchemaKeys())
}
