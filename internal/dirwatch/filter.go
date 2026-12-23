package dirwatch

import (
	"os"
	"path/filepath"
	"strings"
)

// isNoisePath reports whether a changed path is transient lock/journal/SQLite
// sidecar noise (such as -shm or empty 0-byte -wal files created on read-only
// SQLite opens) that should not trigger a rescan.
func isNoisePath(fullPath string) bool {
	base := strings.ToLower(filepath.Base(fullPath))
	if base == "" || base == "." {
		return false
	}
	if strings.HasPrefix(base, ".tmp-") || strings.HasPrefix(base, ".pricing-bin.") {
		return true
	}
	for _, suffix := range []string{"-shm", "-journal", ".tmp", ".lock", ".bincode", ".partial", ".swp"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	if strings.HasSuffix(base, "-wal") {
		info, err := os.Stat(fullPath)
		if err != nil || info.Size() == 0 {
			return true
		}
	}
	return false
}
