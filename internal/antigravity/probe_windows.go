//go:build windows

package antigravity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hasActiveCandidate checks via Win32 Toolhelp32 whether an Antigravity IDE /
// language server or a live registered agy hub exists under home. This avoids
// spawning tokscale every poll when no IDE session is running.
func defaultHasActiveCandidate(home string) bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return true
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return true
	}

	var agyPIDs map[uint32]bool
	for {
		name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		if strings.HasPrefix(name, "language") || strings.HasPrefix(name, "antigravity") {
			return true
		}
		if name == "agy.exe" {
			if agyPIDs == nil {
				agyPIDs = make(map[uint32]bool)
			}
			agyPIDs[entry.ProcessID] = true
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	if len(agyPIDs) == 0 {
		return false
	}
	// agy.exe alone is often a plain CLI process; only probe tokscale when a
	// daemon/hub_*.json registration references one of the live agy.exe PIDs.
	for _, root := range []string{"antigravity", "antigravity-ide"} {
		dir := filepath.Join(home, ".gemini", root, "daemon")
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, de := range entries {
			name := de.Name()
			if !strings.HasPrefix(name, "hub_") || !strings.HasSuffix(name, ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || len(raw) > 4096 {
				continue
			}
			var reg struct {
				PID uint32 `json:"pid"`
			}
			if json.Unmarshal(raw, &reg) == nil && agyPIDs[reg.PID] {
				return true
			}
		}
	}
	return false
}
