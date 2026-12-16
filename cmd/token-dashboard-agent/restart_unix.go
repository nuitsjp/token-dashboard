//go:build !windows

package main

import (
	"os"
	"syscall"
)

// Keep one previous executable beside the installed Agent. A same-filesystem
// rename makes the new executable visible atomically.
func swapBinary(exe, temp string) error {
	previous := exe + ".td-previous"
	if err := os.Remove(previous); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Link(exe, previous); err != nil {
		return err
	}
	return os.Rename(temp, exe)
}

func restartAgent(exe string) error {
	if err := syscall.Exec(exe, os.Args, os.Environ()); err != nil {
		if restoreErr := os.Rename(exe+".td-previous", exe); restoreErr != nil {
			return restoreErr
		}
		return syscall.Exec(exe, os.Args, os.Environ())
	}
	return nil
}
