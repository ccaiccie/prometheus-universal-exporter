//go:build !select_request_types || request_type_dns

package requesttypes

import _ "github.com/eenchev/prometheus-universal-exporter/internal/fetch/dns"
