package fetch

// IntFact makes a TraceFact of a number, for the request types that tell
// numbers of their requests (TracedRequest.Facts).
func IntFact(key string, value int) TraceFact { return TraceFact{Key: key, Int: int64(value)} }
