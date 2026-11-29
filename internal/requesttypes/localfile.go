//go:build !select_request_types || request_type_localfile

package requesttypes

import _ "github.com/eenchev/prometheus-universal-exporter/internal/fetch/localfile"
