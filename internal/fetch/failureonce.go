package fetch

import "github.com/eenchev/prometheus-universal-exporter/internal/model"

// FailureOnce tells a failure that keeps happening from a new one, so that
// one that stays the same is logged once: a discovery source, a peer's name
// or a file read again on a schedule. It goes by the text the failure is
// recognised by (model.SameFailureText), with what belongs to the one
// connection or attempt read out of it (SameFetchFailure): a resolver's
// error names the port its question went from, another at each ask, and a
// comparison of the error's own text took every repeat for a new failure.
// The zero value has no failure. It is not safe for concurrent use; its
// owner's lock guards it.
type FailureOnce struct {
	same string
}

// New records err as the failure in force and reports whether it is
// another than the one before it, the one to log.
func (f *FailureOnce) New(err error) bool {
	same := model.SameFailureText(SameFetchFailure(err))
	if same == f.same {
		return false
	}
	f.same = same
	return true
}

// Ended forgets the failure in force and reports whether there was one, so
// that its end is logged once.
func (f *FailureOnce) Ended() bool {
	failing := f.same != ""
	f.same = ""
	return failing
}

// Failing reports whether a failure is in force.
func (f *FailureOnce) Failing() bool { return f.same != "" }
