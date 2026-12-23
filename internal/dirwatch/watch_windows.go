//go:build windows

// Package dirwatch notifies callers when files under a directory tree change.
package dirwatch

import (
	"context"
	"encoding/binary"
	"path/filepath"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// dirWatch is larger than 64 KiB so that it lives on the heap and does not move
// while Windows writes to it.
type dirWatch struct {
	overlapped windows.Overlapped
	buffer     [64 << 10]byte
}

// Watch calls changed whenever a relevant file or directory under path is
// created, written, removed, or renamed, until ctx is canceled.
func Watch(ctx context.Context, path string, changed func()) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(event)
	stop := context.AfterFunc(ctx, func() { windows.CancelIoEx(handle, nil) })
	defer stop()

	const filter = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
	w := new(dirWatch)
	for {
		w.overlapped = windows.Overlapped{HEvent: event}
		if err := windows.ReadDirectoryChanges(handle, &w.buffer[0], uint32(len(w.buffer)), true, filter, nil, &w.overlapped, 0); err != nil {
			return err
		}
		if ctx.Err() != nil {
			windows.CancelIoEx(handle, nil)
		}
		var n uint32
		if err := windows.GetOverlappedResult(handle, &w.overlapped, &n, true); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		// An overflow (n == 0) also means something changed.
		if n == 0 || hasRelevantNotify(path, w.buffer[:n]) {
			changed()
		}
	}
}

func hasRelevantNotify(root string, buf []byte) bool {
	if len(buf) == 0 {
		return true
	}
	offset := 0
	for offset+12 <= len(buf) {
		nextOffset := int(binary.LittleEndian.Uint32(buf[offset : offset+4]))
		nameLen := int(binary.LittleEndian.Uint32(buf[offset+8 : offset+12]))
		nameStart := offset + 12
		nameEnd := nameStart + nameLen
		if nameLen <= 0 || nameEnd > len(buf) {
			return true
		}
		u16 := make([]uint16, nameLen/2)
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(buf[nameStart+i*2 : nameStart+i*2+2])
		}
		rel := string(utf16.Decode(u16))
		if !isNoisePath(filepath.Join(root, rel)) {
			return true
		}
		if nextOffset == 0 {
			break
		}
		if nextOffset < 0 || offset+nextOffset <= offset {
			break
		}
		offset += nextOffset
	}
	return false
}
