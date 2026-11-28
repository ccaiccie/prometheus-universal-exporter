package fetch_test

// The tests of the package know every request type of the build, as a
// program does: those that are packages of their own register when
// internal/requesttypes imports them.
import _ "github.com/eenchev/prometheus-universal-exporter/internal/requesttypes"
