package winservice

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only the short-lived elevated installer calls CreateService. A nil service
// account selects LocalSystem. Neither the operator nor SCM needs a password.
func (l Local) Register(dataDir string) error {
	if err := l.checkDataDir(dataDir); err != nil {
		return err
	}
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CREATE_SERVICE)
	if err != nil {
		return fmt.Errorf("open local service manager for registration: %w", err)
	}
	defer windows.CloseServiceHandle(scm)
	exe, err := l.Executable()
	if err != nil {
		return err
	}
	if file, err := os.Lstat(exe); err != nil {
		return fmt.Errorf("locate installed service: %w", err)
	} else if !file.Mode().IsRegular() {
		return errors.New("expected an installed service executable")
	}
	// The operator and profile come from the unelevated caller's Windows
	// token. No path or identity from a remote configuration can select them.
	args := []string{exe, "--service", dataDir, l.sid.String(), l.home}
	s, err := windows.CreateService(scm, windows.StringToUTF16Ptr(l.Name()),
		windows.StringToUTF16Ptr("Token Dashboard"), windows.SERVICE_CHANGE_CONFIG|windows.DELETE,
		windows.SERVICE_WIN32_OWN_PROCESS, windows.SERVICE_DEMAND_START, windows.SERVICE_ERROR_NORMAL,
		windows.StringToUTF16Ptr(windows.ComposeCommandLine(args)), nil, nil, nil, nil, nil)
	if err != nil {
		return fmt.Errorf("register local service: %w", err)
	}
	defer windows.CloseServiceHandle(s)
	// Keep directory traversal, drop the other default LocalSystem privileges,
	// and require the service SID for writes to the shared application data.
	privileges := append(windows.StringToUTF16("SeChangeNotifyPrivilege"), 0)
	priv := &privileges[0]
	err = windows.ChangeServiceConfig2(s, windows.SERVICE_CONFIG_REQUIRED_PRIVILEGES_INFO, (*byte)(unsafe.Pointer(&priv)))
	if err == nil {
		sidType := uint32(windows.SERVICE_SID_TYPE_RESTRICTED)
		err = windows.ChangeServiceConfig2(s, windows.SERVICE_CONFIG_SERVICE_SID_INFO, (*byte)(unsafe.Pointer(&sidType)))
	}
	if err != nil {
		return errors.Join(fmt.Errorf("restrict service privileges: %w", err), windows.DeleteService(s))
	}
	return nil
}
