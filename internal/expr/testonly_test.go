package expr

// len is how many distinct expressions the cache holds.
func (c *exprCache[T]) len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	n := len(c.recent)
	for key := range c.older {
		if _, ok := c.recent[key]; !ok {
			n++
		}
	}
	return n
}
