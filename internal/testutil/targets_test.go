package testutil

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// get asks client for url and returns the status, the Content-Type and the
// body.
func get(t *testing.T, client *http.Client, url string) (status int, contentType, body string) {
	t.Helper()
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	read, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, response.Header.Get("Content-Type"), string(read)
}

// Each target answers what it is made to: its status, its Content-Type
// when it is given one and none of its own otherwise, its headers and its
// body.
func TestTheTargetsAnswerWhatTheyAreMadeTo(t *testing.T) {
	for name, tc := range map[string]struct {
		url                       string
		client                    *http.Client
		status                    int
		contentType, body, header string
	}{
		"Target":       {url: Target(t, http.StatusTeapot, "text/plain", "short").URL, status: http.StatusTeapot, contentType: "text/plain", body: "short"},
		"Serving":      {url: Serving(t, "application/json", `{"up":1}`).URL, status: http.StatusOK, contentType: "application/json", body: `{"up":1}`},
		"Failing":      {url: Failing(t, http.StatusServiceUnavailable, "down").URL, status: http.StatusServiceUnavailable, contentType: "text/plain; charset=utf-8", body: "down\n"},
		"HeaderTarget": {url: HeaderTarget(t, http.StatusFound, http.Header{"Location": {"/elsewhere"}}, "moved").URL, status: http.StatusFound, body: "moved", header: "/elsewhere"},
		"SlowTarget":   {url: SlowTarget(t, time.Millisecond, http.StatusOK, "", "value=1\n").URL, status: http.StatusOK, body: "value=1\n"},
	} {
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, tc.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		read, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		contentType := response.Header.Get("Content-Type")
		if tc.contentType == "" && tc.body != "" {
			// Go sniffs the body for a Content-Type of its own.
			tc.contentType = http.DetectContentType([]byte(tc.body))
		}
		if response.StatusCode != tc.status || contentType != tc.contentType || string(read) != tc.body || response.Header.Get("Location") != tc.header {
			t.Errorf("%s: %d %q %q, Location %q; want %d %q %q, Location %q", name, response.StatusCode, contentType, read, response.Header.Get("Location"), tc.status, tc.contentType, tc.body, tc.header)
		}
	}
	secure := TLSServing(t, "text/plain", "over tls")
	if status, contentType, body := get(t, secure.Client(), secure.URL); secure.URL[:8] != "https://" || status != http.StatusOK || contentType != "text/plain" || body != "over tls" {
		t.Errorf("TLSServing at %s: %d %q %q", secure.URL, status, contentType, body)
	}
}

// A SlowTarget answers after its delay, and not before.
func TestASlowTargetAnswersAfterItsDelay(t *testing.T) {
	const delay = 50 * time.Millisecond
	slow := SlowTarget(t, delay, http.StatusOK, "text/plain", "late")
	started := time.Now()
	if _, _, body := get(t, slow.Client(), slow.URL); body != "late" || time.Since(started) < delay {
		t.Errorf("answered %q after %s, want late after %s", body, time.Since(started), delay)
	}
}

// A Switch answers what it was last told to, keeps its Content-Type, fails
// as http.Error does, recovers its first answer, and counts the requests.
func TestASwitchAnswersWhatItWasLastToldTo(t *testing.T) {
	s := SwitchTarget(t, http.StatusOK, "text/plain", "value=1\n")
	if status, contentType, body := get(t, s.Client(), s.URL); status != http.StatusOK || contentType != "text/plain" || body != "value=1\n" {
		t.Errorf("first: %d %q %q", status, contentType, body)
	}
	s.Answer(http.StatusServiceUnavailable, "down")
	if status, contentType, body := get(t, s.Client(), s.URL); status != http.StatusServiceUnavailable || contentType != "text/plain" || body != "down" {
		t.Errorf("after Answer: %d %q %q", status, contentType, body)
	}
	s.Fail(http.StatusInternalServerError, "broken")
	if status, contentType, body := get(t, s.Client(), s.URL); status != http.StatusInternalServerError || contentType != "text/plain; charset=utf-8" || body != "broken\n" {
		t.Errorf("after Fail: %d %q %q", status, contentType, body)
	}
	s.Recover()
	if status, _, body := get(t, s.Client(), s.URL); status != http.StatusOK || body != "value=1\n" {
		t.Errorf("after Recover: %d %q", status, body)
	}
	if s.Requests() != 4 {
		t.Errorf("%d requests counted, want 4", s.Requests())
	}
}

// A HeldTarget holds the requests it is told to until Release, answers the
// others at once, tells Arrived of every one, and counts them.
func TestAHeldTargetHoldsTheRequestsItIsToldTo(t *testing.T) {
	for name, tc := range map[string]struct {
		hold func(int64) bool
		held []bool
	}{
		"HoldAll":      {HoldAll, []bool{true, true}},
		"HoldFirst":    {HoldFirst, []bool{true, false, false}},
		"HoldAfter(2)": {HoldAfter(2), []bool{false, false, true}},
	} {
		h := HeldTarget(t, "text/plain", "value=42\n", tc.hold)
		answered := make(chan string, len(tc.held))
		waiting := 0
		for i, held := range tc.held {
			go func() {
				response, err := h.Client().Get(h.URL) //nolint:noctx // ended by the target's cleanup
				if err != nil {
					answered <- err.Error()
					return
				}
				read, _ := io.ReadAll(response.Body)
				_ = response.Body.Close()
				answered <- string(read)
			}()
			<-h.Arrived
			select {
			case body := <-answered:
				if held || body != "value=42\n" {
					t.Errorf("%s: request %d was answered %q at once, want it held: %v", name, i+1, body, held)
				}
			case <-time.After(100 * time.Millisecond):
				if !held {
					t.Errorf("%s: request %d is held", name, i+1)
				}
				waiting++
			}
		}
		h.Release()
		for range waiting {
			select {
			case body := <-answered:
				if body != "value=42\n" {
					t.Errorf("%s: a held request was answered %q", name, body)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s: a request was not answered after Release", name)
			}
		}
		if got := h.Requests(); got != int64(len(tc.held)) {
			t.Errorf("%s: %d requests counted, want %d", name, got, len(tc.held))
		}
	}
}

// A HeldTarget whose Arrived the test does not read goes on answering once
// Arrived is full. Its 1025th request waited for ever to be told of, and
// the test with it, since closing the target waits for its requests.
func TestAHeldTargetAnswersPastAFullArrived(t *testing.T) {
	h := HeldTarget(t, "text/plain", "ok", func(int64) bool { return false })
	client := h.Client()
	client.Timeout = 10 * time.Second
	for range 1100 {
		if status, _, body := get(t, client, h.URL); status != http.StatusOK || body != "ok" {
			t.Fatalf("answered %d %q", status, body)
		}
	}
	if got := h.Requests(); got != 1100 {
		t.Errorf("%d requests counted, want 1100", got)
	}
}

// An OwnServer answers its own test's requests alone: one under its URL
// reaches the handler with the server's own path taken off, and one to the
// bare origin, as a client an earlier test left running sends to a port
// given out again, is answered 404 without reaching it.
func TestAnOwnServerTakesItsOwnTestsRequestsAlone(t *testing.T) {
	var paths []string
	server := OwnServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
	}))
	origin := "http://" + server.Listener.Addr().String()
	for _, target := range []string{server.URL, server.URL + "/a/b", origin + "/", origin + "/a/b"} {
		want := http.StatusOK
		if !strings.HasPrefix(target, server.URL) {
			want = http.StatusNotFound
		}
		if status, _, _ := get(t, server.Client(), target); status != want {
			t.Errorf("%s was answered %d, want %d", target, status, want)
		}
	}
	if !slices.Equal(paths, []string{"", "/a/b"}) {
		t.Errorf("the handler was sent %q, want the own test's two requests with the own path taken off", paths)
	}
}

// ClosedUDPPort is a port of 127.0.0.1 below the range the system gives a
// socket bound to port 0, with nothing on it: a datagram sent there is
// refused.
func TestAClosedUDPPortIsBelowTheEphemeralRangeAndRefuses(t *testing.T) {
	addr := ClosedUDPPort(t)
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := strconv.Atoi(port); n < 20000 || n >= 32000 {
		t.Errorf("port %d, want one from 20000 to 32000", n)
	}
	conn, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = conn.Write([]byte("x"))
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("a datagram to %s: %v, want refused", addr, err)
	}
}

// FreeTCPAddress is a port of 127.0.0.1 below the range the system gives a
// socket bound to port 0, with nothing on it: a connection there is
// refused, and the test may listen on it.
func TestAFreeTCPAddressIsBelowTheEphemeralRangeAndFree(t *testing.T) {
	addr := FreeTCPAddress(t)
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := strconv.Atoi(port); n < 20000 || n >= 32000 {
		t.Errorf("port %d, want one from 20000 to 32000", n)
	}
	if conn, err := net.DialTimeout("tcp", addr, 2*time.Second); !errors.Is(err, syscall.ECONNREFUSED) {
		if conn != nil {
			_ = conn.Close()
		}
		t.Errorf("a connection to %s: %v, want refused", addr, err)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listening on %s: %v", addr, err)
	}
	_ = listener.Close()
}
