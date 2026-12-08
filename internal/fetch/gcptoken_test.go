package fetch

import (
	"testing"
	"time"
)

// A token is kept until a minute before it expires, and one that lives two
// minutes or less for half its life, so it is kept at all.
func TestAGoogleTokenIsKeptForWhatItLives(t *testing.T) {
	for _, c := range []struct{ lifetime, kept time.Duration }{
		{time.Hour, 59 * time.Minute},
		{2 * time.Minute, time.Minute},
		{time.Minute, 30 * time.Second},
		{30 * time.Second, 15 * time.Second},
		{0, 0},
	} {
		if got := tokenKept(c.lifetime); got != c.kept {
			t.Errorf("a token living %v is kept %v, want %v", c.lifetime, got, c.kept)
		}
	}
}
