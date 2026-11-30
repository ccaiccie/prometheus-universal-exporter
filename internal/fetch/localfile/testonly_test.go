package localfile

import (
	"io/fs"
	"os"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/filesource"
)

// abandoned reports how many abandoned reads of a collector have not
// returned, for tests.
func (a *abandonedReads) abandoned(collector string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.count[collector]
}

// readOpenedFile opens name in root and reads it (ReadOpened).
func readOpenedFile(root *os.Root, name, full string, limit int64) ([]byte, fs.FileInfo, error) {
	return filesource.ReadOpened(rootSource{root}, name, full, limit)
}
