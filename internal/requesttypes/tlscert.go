//go:build !select_request_types || request_type_tlscert

package requesttypes

import _ "github.com/eenchev/prometheus-universal-exporter/internal/fetch/tlscert"
