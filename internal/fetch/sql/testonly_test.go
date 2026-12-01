package sql

// size reports how many pools are open, for tests.
func (c *sqlPoolCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pools)
}
