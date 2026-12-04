package allocclient

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
)

// A failure that repeats at every try is logged once though its error names
// another local port each time, as a connection reset does, and counted
// each time; another failure is logged, and the stage working again is
// logged once.
func TestAFailureNamingAnotherPortEachTimeIsLoggedOnce(t *testing.T) {
	base, err := ParseURL("http://pue-allocator.monitoring.svc:9116")
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	c := &Client{o: Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}, base: base, syncErrors: map[string]uint64{StageFetch: 0}, lastLogged: map[logKey]*fetch.FailureOnce{}}
	reset := func(port int) error {
		return &url.Error{Op: "Get", URL: "http://pue-allocator.monitoring.svc:9116/v1/bundle", Err: &net.OpError{
			Op: "read", Net: "tcp",
			Source: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 5), Port: port},
			Addr:   &net.TCPAddr{IP: net.IPv4(10, 0, 0, 9), Port: 9116},
			Err:    errors.New("connection reset by peer"),
		}}
	}
	for _, port := range []int{41234, 41235, 41236} {
		c.failed(StageFetch, "", reset(port))
	}
	if n := strings.Count(logs.String(), "trying again"); n != 1 || c.syncErrors[StageFetch] != 3 {
		t.Errorf("logged %d times and counted %d, want once and 3:\n%s", n, c.syncErrors[StageFetch], logs.String())
	}
	c.failed(StageFetch, "", errors.New("the allocator answered 503"))
	if n := strings.Count(logs.String(), "trying again"); n != 2 {
		t.Errorf("another failure: logged %d times in all, want 2", n)
	}
	c.recovered(StageFetch, "")
	c.recovered(StageFetch, "")
	if n := strings.Count(logs.String(), "works again"); n != 1 {
		t.Errorf("working again was logged %d times, want once", n)
	}
}
