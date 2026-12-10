package fetch

import (
	"bufio"
	"errors"
	"io"
)

// ErrNetLineTooLong is a line past its limit, which each type words.
var ErrNetLineTooLong = errors.New("the server sent a line longer than a reply may be")

// NetLine reads one line, its line feed included, of at most limit bytes:
// a server that sends no line feed is not read into memory until the
// scrape's deadline, as bufio's ReadString would read it.
func NetLine(r *bufio.Reader, limit int) (string, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > limit {
			return "", ErrNetLineTooLong
		}
		line = append(line, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return string(line), err
		}
	}
}

// ErrServerClosed is a read that found the connection closed by the server:
// io.EOF, said as a reader of a mail or file server's replies says it, so a
// connection closed before its greeting is still one ConnectRetried retries.
var ErrServerClosed error = serverClosed{}

type serverClosed struct{}

func (serverClosed) Error() string { return "the server closed the connection" }
func (serverClosed) Unwrap() error { return io.EOF }
