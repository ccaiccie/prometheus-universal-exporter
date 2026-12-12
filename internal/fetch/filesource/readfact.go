package filesource

import (
	"context"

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

// CountRead counts files read, in the family files of the type's own, and
// their bytes, in bytes_read_total (fetch.CountType).
func CountRead(ctx context.Context, files string, n, bytes int) {
	fetch.CountType(ctx, files, "", uint64(max(n, 0)))
	fetch.CountType(ctx, "bytes_read_total", "", uint64(max(bytes, 0)))
}
