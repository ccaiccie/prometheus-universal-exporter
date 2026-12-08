package hook

import (
	"sync"
	"testing"
)

// A Var holds what it was made with until set, and a set's restore puts the
// value before back; reads while another goroutine sets it are no race.
func TestAVarIsSetAndRestored(t *testing.T) {
	v := New(1)
	if v.Get() != 1 {
		t.Fatalf("got %d, want 1", v.Get())
	}
	restore := v.Set(2)
	if v.Get() != 2 {
		t.Fatalf("got %d, want 2", v.Get())
	}
	restore()
	if v.Get() != 1 {
		t.Fatalf("got %d after the restore, want 1", v.Get())
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 1000 {
			_ = v.Get()
		}
	})
	for i := range 1000 {
		v.Set(i)
	}
	wg.Wait()
}
