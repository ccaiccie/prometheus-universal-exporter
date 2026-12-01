package grpc

import (
	_ "google.golang.org/grpc/health/grpc_health_v1" // the health service's types, built in
	"google.golang.org/protobuf/reflect/protoregistry"
)

// size reports how many connections are kept, for tests.
func (c *grpcConnCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// get is getStamped for a reading that does not say how its files were
// before it read them: they are stamped when it has.
func (s *fileSets) get(key string, read func() (*protoregistry.Files, []string, error)) (*protoregistry.Files, error) {
	return s.getStamped(key, func() (*protoregistry.Files, []string, string, error) {
		files, paths, err := read()
		return files, paths, filesStamp(paths), err
	})
}
