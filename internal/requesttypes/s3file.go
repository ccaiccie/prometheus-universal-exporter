//go:build !select_request_types || request_type_s3file

package requesttypes

import _ "github.com/eenchev/prometheus-universal-exporter/internal/fetch/s3file"
