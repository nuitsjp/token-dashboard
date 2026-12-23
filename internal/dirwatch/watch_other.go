//go:build !windows

// Package dirwatch notifies callers when files under a directory tree change.
package dirwatch

import (
	"context"
	"hash/fnv"
	"io/fs"
	"path/filepath"
	"strconv"
	"time"
)

const pollInterval = 5 * time.Second

// Watch polls directory metadata on non-Windows hosts without spawning external tools.
func Watch(ctx context.Context, path string, changed func()) error {
	last, err := fingerprint(path)
	if err != nil {
		return err
	}
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			next, err := fingerprint(path)
			if err != nil {
				return err
			}
			if next != last {
				last = next
				changed()
			}
		}
	}
}

func fingerprint(root string) (uint64, error) {
	h := fnv.New64a()
	var buf [64]byte
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() || isNoisePath(p) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(strconv.AppendInt(buf[:0], info.Size(), 10))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(strconv.AppendInt(buf[:0], info.ModTime().UnixNano(), 10))
		_, _ = h.Write([]byte{'\n'})
		return nil
	})
	return h.Sum64(), err
}
