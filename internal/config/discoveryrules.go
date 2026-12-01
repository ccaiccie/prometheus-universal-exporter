//go:build discovery_rules

package config

import "github.com/eenchev/prometheus-universal-exporter/internal/discovery/rules"

// A build with the discovery_rules tag has the discovery rules: observers and
// the rules that make targets of their endpoints (docs/DISCOVERY-RULES.md).
func init() { rules.Register() }
