package exporter

import (
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// A probe of a caller's target of 8 KiB that fails costs the failure log
// what one of a short target does: making its key and remembering its
// failure allocate under 1.5 KiB, the key is the digest, 32 bytes, and the
// entry holds no byte of the target. While the key held the target, making
// it alone was the 8 KiB of the target, kept for an hour.
func TestRememberingTheFailureOfAProbeOfALongTargetCostsLittle(t *testing.T) {
	f := newFailureLog()
	logger := slog.New(slog.DiscardHandler)
	const probeKey = "801c9767d942bc4f7daa0e21fc42bf212a61e040d8692d2fc6d86384e8c69def"
	pad := strings.Repeat("a", 8000)
	targets := make([]string, 6*(20+1))
	for i := range targets {
		targets[i] = "http://target.example/" + strconv.Itoa(i) + pad
	}
	next := 0
	failure := errors.New("received HTTP status 500")
	remember := func() {
		f.failed(logger, slog.LevelWarn, probeFailureKey("app", targets[next], probeKey), "probe failed", "http_status", failure)
		next++
	}
	if allocated := alloctest.BytesAtMost(20, 1536, remember); allocated > 1536 {
		t.Errorf("remembering the failure of a probe of an 8 KiB target allocates %d bytes, want at most 1536", allocated)
	}
	if len(f.entries) != next {
		t.Fatalf("%d failures are remembered of %d probes", len(f.entries), next)
	}
	for key, st := range f.entries {
		if len(key) != subjectDigestBytes || st.key.bytes != key || strings.Contains(st.key.collector+st.key.target+st.trip+st.stage+st.err, "aaaa") {
			t.Fatalf("an entry is under a key of %d bytes and holds %+v", len(key), st)
		}
	}
}
