package testutil

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Target is a target that answers every request with status, a
// Content-Type of contentType when it is not empty, and body, whatever was
// asked. It is closed when the test ends.
func Target(t testing.TB, status int, contentType, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
		}
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// Serving is a Target that answers 200 with body, of contentType when it
// is not empty.
func Serving(t testing.TB, contentType, body string) *httptest.Server {
	t.Helper()
	return Target(t, http.StatusOK, contentType, body)
}

// ChangingTarget is a Serving target whose body the test replaces between
// requests, through the pointer it returns.
func ChangingTarget(t testing.TB, contentType, body string) (*httptest.Server, *atomic.Pointer[string]) {
	t.Helper()
	var held atomic.Pointer[string]
	held.Store(&body)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		_, _ = w.Write([]byte(*held.Load()))
	}))
	t.Cleanup(server.Close)
	return server, &held
}

// CountedTarget is a Target that counts the requests it is sent.
func CountedTarget(t testing.TB, status int, contentType, body string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
		}
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(server.Close)
	return server, &requests
}
