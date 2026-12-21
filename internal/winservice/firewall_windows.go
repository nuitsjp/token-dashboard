package winservice

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

//go:embed firewall.ps1
var firewallScript string

type firewallRequest struct {
	Port     uint16
	Profiles int
}

type firewallState struct {
	State   string
	Broader bool
	Change  bool
}

// The elevated helper derives both paths itself. No command text, paths or
// rule names arrive from the WebView or the unelevated parent.
func (l Local) firewall(req firewallRequest, write bool) (firewallState, error) {
	var state firewallState
	if req.Profiles < 0 || req.Profiles > 7 {
		return state, windows.ERROR_INVALID_PARAMETER
	}
	desktop, err := os.Executable()
	if err != nil {
		return state, err
	}
	// Windows may report an 8.3 name, while the firewall stores a long path.
	desktop, err = filepath.EvalSymlinks(desktop)
	if err != nil {
		return state, err
	}
	service, err := l.Executable()
	if err != nil {
		return state, err
	}
	program := desktop
	if req.Port != 0 {
		status, err := l.Status()
		if err != nil {
			return state, err
		}
		if status.Registered {
			program = service
		}
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return state, err
	}
	id := sha256.Sum256([]byte(strings.ToLower(desktop)))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", firewallScript)
	cmd.SysProcAttr = &windows.SysProcAttr{HideWindow: true}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PSModulePath="+filepath.Join(dir, "WindowsPowerShell", "v1.0", "Modules"),
		fmt.Sprintf("TD_FW_NAME=Token Dashboard Hub %x", id[:10]),
		"TD_FW_DESKTOP="+desktop, "TD_FW_SERVICE="+service, "TD_FW_PROGRAM="+program,
		fmt.Sprintf("TD_FW_PORT=%d", req.Port), fmt.Sprintf("TD_FW_PROFILES=%d", req.Profiles),
		fmt.Sprintf("TD_FW_WRITE=%t", write))
	data, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return state, fmt.Errorf("Windows Firewall: %w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return state, fmt.Errorf("Windows Firewall: %w", err)
	}
	err = json.Unmarshal(data, &state)
	return state, err
}

func (a *Admin) setFirewall(req firewallRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return a.call("firewall", string(data))
}

func (l Local) RemoveHubFirewall() error {
	state, err := l.firewall(firewallRequest{}, false)
	if err != nil || !state.Change {
		return err
	}
	admin, err := l.Elevate()
	if err != nil {
		return err
	}
	defer admin.Close()
	return admin.setFirewall(firewallRequest{})
}

func (a *Admin) MoveHubFirewall(port uint16, profiles int) error {
	return a.setFirewall(firewallRequest{port, profiles})
}

// Recheck under elevation and read back the rule after a successful change.
func (l Local) HubFirewall(port uint16, profiles int, apply bool) (string, bool) {
	req := firewallRequest{port, profiles}
	state, err := l.firewall(req, false)
	if err != nil {
		return "Unavailable", false
	}
	if apply && state.Change {
		admin, err := l.Elevate()
		if err == nil {
			defer admin.Close()
			err = admin.setFirewall(req)
		}
		if err == nil {
			state, err = l.firewall(req, false)
			if err != nil {
				return "Unavailable", false
			}
		} else if !errors.Is(err, windows.ERROR_CANCELLED) && port != 0 {
			return "Could not update rule", state.Broader
		}
	}
	return state.State, state.Broader
}
