package sshfile

import (
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/sshclient"
)

// cacheSize reports how many connections a cache keeps, for tests.
func cacheSize(c *sshclient.ConnCache) int {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	return len(c.Entries)
}
