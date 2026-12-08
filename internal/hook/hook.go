// Package hook holds the package variables that tests set in place of what
// the exporter uses: a clock, a file system call, a time to wait. Work that
// outlives the test that started it, such as a login that goes on after
// its request, a dial net/http makes in the background or a client's loop,
// can read such a variable while another test sets it, which the race
// detector reports. A Var is read and set atomically, so that read is no
// race, and its Set returns what puts the value before back, for the test's
// t.Cleanup.
package hook

import "sync/atomic"

// Var is a value that tests may set.
type Var[T any] struct {
	p atomic.Pointer[T]
}

// New is a Var holding v.
func New[T any](v T) *Var[T] {
	h := &Var[T]{}
	h.p.Store(&v)
	return h
}

// Get is the value held.
func (h *Var[T]) Get() T {
	return *h.p.Load()
}

// Set holds v in place of the value held and returns what holds that value
// again.
func (h *Var[T]) Set(v T) (restore func()) {
	previous := h.p.Swap(&v)
	return func() { h.p.Store(previous) }
}
