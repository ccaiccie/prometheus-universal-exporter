//go:build !select_request_types || request_type_kubernetes

package requesttypes

import _ "github.com/eenchev/prometheus-universal-exporter/internal/fetch/kubernetes"
