//go:build !select_request_types || request_type_dns || request_type_graphite || request_type_grpc || request_type_http || request_type_kubernetes || request_type_ldap || request_type_redis || request_type_snmp || request_type_tcp || request_type_tlscert

package repository

import (
	"strings"
	"testing"
)

// docBlock is the block of blocks that starts with prefix.
func docBlock(t *testing.T, blocks []string, prefix string) string {
	t.Helper()
	for _, block := range blocks {
		if strings.HasPrefix(block, prefix) {
			return block
		}
	}
	t.Fatalf("no example starts %q", prefix)
	return ""
}
