// Package grpctest runs an in-process gRPC server for the tests of the grpc
// request type. It serves a queue service defined by .proto sources compiled
// at run time, so the tests need neither protoc nor generated code. It also
// serves the health service and, as a test asks, reflection v1, v1alpha or
// none, over plaintext or TLS. Only tests import it, so no build has any
// of it.
package grpctest
