package main

import (
	"os"
	"os/exec"
)

// Windows allows renaming a running executable but not overwriting it.
func swapBinary(exe, temp string) error {
	previous := exe + ".td-previous"
	if err := os.Rename(exe, previous); err != nil {
		return err
	}
	if err := os.Rename(temp, exe); err != nil {
		if restoreErr := os.Rename(previous, exe); restoreErr != nil {
			return restoreErr
		}
		return err
	}
	return nil
}

func restartAgent(exe string) error {
	start := func() error {
		cmd := exec.Command(exe, os.Args[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	if err := start(); err != nil {
		if restoreErr := os.Rename(exe+".td-previous", exe); restoreErr != nil {
			return restoreErr
		}
		return start()
	}
	return nil
}
