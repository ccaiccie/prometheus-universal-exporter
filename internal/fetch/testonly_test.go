package fetch

import (
	"reflect"
	"slices"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// size is how many buckets are kept.
func (s *rateLimiterSet) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.buckets)
}

// Keys are every request key the type accepts: the keys of the common part
// it lists (Fields) and those of its own struct.
func (rt *RequestType) Keys() []string {
	return append(slices.Clip(rt.Fields), rt.OwnKeys()...)
}

// secretTypeKeys are the keys of an entry that are of a type of store, by
// their yaml names: the fields of model.SecretStore but those every type
// takes.
func secretTypeKeys() []string {
	var keys []string
	t := reflect.TypeOf(model.SecretStore{})
	for i := range t.NumField() {
		key, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		if key != "" && key != "-" && !slices.Contains(secretCommonKeys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// size reports how many transports are cached, for tests.
func (c *transportCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
