//go:build !windows

package tokscale

import "os/exec"

func hideWindow(*exec.Cmd) {}
