package filesource

import (
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
)

// The spans of the request types that read remote files, sshfile's and
// s3file's, tell how many files a read took and how many bytes they were;
// localfile's reads are no request and have no span.

// FilesRead is how many of a directory's files were read: those with a
// response, not those that failed.
func FilesRead(read *fetch.DirectoryRead) int {
	n := 0
	for i := range read.Files {
		if read.Files[i].Response != nil {
			n++
		}
	}
	return n
}
