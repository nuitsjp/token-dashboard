// Package winservice connects to the local Service Control Manager and the
// private pipe between the LocalSystem service and the registered desktop.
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

// The widget-only E2E build sets a private name at link time so its worker
// does not share the installed application's service or mutex.
var serviceName = "TokenDashboard"

// Stable service SID from "sc.exe showsid TokenDashboard". The data directory
// must have its ACL even before the service is installed or can be looked up.
const serviceSID = "S-1-5-80-1967178238-15548282-2577738124-2447988969-4258842471"

type Local struct {
	sid  *windows.SID
	home string
}

func Current() (Local, error) {
	return forToken(windows.GetCurrentProcessToken())
}

func forToken(token windows.Token) (Local, error) {
	user, err := token.GetTokenUser()
	if err != nil {
		return Local{}, fmt.Errorf("read Windows account: %w", err)
	}
	home, err := token.GetUserProfileDirectory()
	if err != nil {
		return Local{}, fmt.Errorf("locate Windows profile: %w", err)
	}
	return Local{sid: user.User.Sid, home: home}, nil
}

func (l Local) Name() string {
	return serviceName
}

func (l Local) Executable() (string, error) {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "Token Dashboard", "Service", serviceFile), nil
}

type Status struct {
	Registered bool
	StartType  uint32
	DataDir    string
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
	args, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil {
		return Status{}, err
	}
	return Status{Registered: true, StartType: config.StartType, Status: state, DataDir: args[2]}, nil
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

// ForService is called before Wails starts, with the arguments written by
// the administrator during registration.
func ForService(dir, operator, home string) (Local, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return Local{}, err
	}
	if !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) || !filepath.IsAbs(home) {
		return Local{}, windows.ERROR_ACCESS_DENIED
	}
	sid, err := windows.StringToSid(operator)
	if err != nil {
		return Local{}, err
	}
	l := Local{sid: sid, home: home}
	return l, l.checkDataDir(dir)
}

func (l Local) checkConfig(config mgr.Config) error {
	exe, err := l.Executable()
	if err != nil {
		return err
	}
	args, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil || config.ServiceType != windows.SERVICE_WIN32_OWN_PROCESS ||
		len(args) != 5 || !strings.EqualFold(args[0], exe) || args[1] != "--service" ||
		!filepath.IsAbs(args[2]) || !strings.EqualFold(config.BinaryPathName, windows.ComposeCommandLine(args)) {
		return errors.New("unexpected Token Dashboard service executable")
	}
	if !strings.EqualFold(config.ServiceStartName, "LocalSystem") || config.SidType != windows.SERVICE_SID_TYPE_RESTRICTED {
		return errors.New("unexpected service account or permissions")
	}
	if args[3] != l.sid.String() || !strings.EqualFold(args[4], l.home) {
		return errors.New("the service is registered for another Windows profile")
	}
	return nil
}
