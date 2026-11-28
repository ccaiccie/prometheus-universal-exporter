package config

// The request types that are packages of their own register when they are
// imported, which internal/requesttypes does for those of the build.
import _ "github.com/eenchev/prometheus-universal-exporter/internal/requesttypes"
