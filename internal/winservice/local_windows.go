// Package winservice connects to the local Service Control Manager and the
// private pipe used by Token Dashboard in the current Windows account.
package winservice

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Local derives all names from the process token, never from a node ID, a
// network address, or an identifier supplied by the WebView.
type Local struct {
	sid *windows.SID
}

func Current() (Local, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return Local{}, fmt.Errorf("read Windows account: %w", err)
	}
	return Local{sid: user.User.Sid}, nil
}

func (l Local) Name() string {
	return "TokenDashboard-" + l.sid.String()
}

func (l Local) Executable() (string, error) {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "Token Dashboard", l.sid.String(), "token-dashboard-service.exe"), nil
}

type Status struct {
	Registered bool
	StartType  uint32
	svc.Status
}

// Status only requires query rights. A stopped or inaccessible service must
// never be mistaken for an unregistered service.
func (l Local) Status() (Status, error) {
	s, config, err := l.open(0)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, fmt.Errorf("open local service: %w", err)
	}
	defer s.Close()
	state, err := s.Query()
	if err != nil {
		return Status{}, fmt.Errorf("query local service: %w", err)
	}
	return Status{Registered: true, StartType: config.StartType, Status: state}, nil
}

func (l Local) open(access uint32) (*mgr.Service, mgr.Config, error) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, mgr.Config{}, err
	}
	defer windows.CloseServiceHandle(scm)
	name := l.Name()
	h, err := windows.OpenService(scm, windows.StringToUTF16Ptr(name),
		access|windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return nil, mgr.Config{}, err
	}
	s := &mgr.Service{Name: name, Handle: h}
	config, err := s.Config()
	if err == nil {
		err = l.checkConfig(config)
	}
	if err != nil {
		s.Close()
		return nil, mgr.Config{}, fmt.Errorf("check service configuration: %w", err)
	}
	return s, config, nil
}

func (l Local) checkConfig(config mgr.Config) error {
	exe, err := l.Executable()
	if err != nil {
		return err
	}
	if config.ServiceType != windows.SERVICE_WIN32_OWN_PROCESS ||
		!strings.EqualFold(config.BinaryPathName, windows.ComposeCommandLine([]string{exe})) {
		return errors.New("unexpected Token Dashboard service executable")
	}
	account, _, _, err := windows.LookupSID("", config.ServiceStartName)
	if err != nil {
		return fmt.Errorf("resolve service account: %w", err)
	}
	if !l.sid.Equals(account) {
		return errors.New("the service is registered for a different Windows account")
	}
	return nil
}
