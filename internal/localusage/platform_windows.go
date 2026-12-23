//go:build windows

package localusage

import (
	"context"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
	"token-monitor-turzx/internal/dirwatch"
)

// hideWindow keeps the console tokscale from opening a window from the GUI app.
func hideWindow(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

func watch(ctx context.Context, path string, changed func()) error {
	return dirwatch.Watch(ctx, path, changed)
}
