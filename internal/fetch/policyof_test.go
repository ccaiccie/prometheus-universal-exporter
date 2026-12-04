package fetch

import (
	"strconv"
	"sync"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// Probes that ask at once for the policy of lists no probe asked for before
// all get the same one: a policy of their own each would put each probe's
// connection under a key of its own, so a gRPC server got a reflection
// question, and a connection, per probe that started at once.
func TestProbesCompilingAPolicyAtOnceShareIt(t *testing.T) {
	const probes = 8
	for i := range 200 {
		c := &model.Collector{}
		c.Request.DeniedTargets = []string{"policy-of-" + strconv.Itoa(i) + ".example"}
		start := make(chan struct{})
		got := make([]*TargetPolicy, probes)
		var wg sync.WaitGroup
		for p := range probes {
			wg.Go(func() {
				<-start
				got[p] = PolicyOf(c)
			})
		}
		close(start)
		wg.Wait()
		for p := range probes {
			if got[p] == nil || got[p] != got[0] {
				t.Fatalf("lists %d: probe %d got policy %p, probe 0 %p", i, p, got[p], got[0])
			}
		}
	}
}
