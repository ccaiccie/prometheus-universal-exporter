//go:build unix

package fetch

import (
	"os"
	"syscall"

	"github.com/eenchev/prometheus-universal-exporter/internal/hook"
)

// The stat of a file says which it is here: its device and inode
// (FileIdentity).
func init() {
	StatIdentity = hook.New(func(st os.FileInfo) (dev, ino uint64, ok bool) {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			return uint64(sys.Dev), sys.Ino, true //nolint:gosec,unconvert // a device number is compared, never computed with; its type differs between systems.
		}
		return 0, 0, false
	})
}
