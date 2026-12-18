package winservice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Register is only called in an elevated process. Windows prompts for the
// service account password there, so it never crosses a process boundary in
// application messages, settings, arguments or environment variables.
func (l Local) Register(dataDir string) error {
	if !filepath.IsAbs(dataDir) || len(filepath.VolumeName(dataDir)) != 2 {
		return errors.New("the service needs a local absolute data directory")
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
	user, domain, _, err := l.sid.LookupAccount("")
	if err != nil {
		return err
	}
	account := domain + `\` + user
	password, err := l.password(account)
	if err != nil {
		return err
	}
	defer clear(password)
	// Verify both the password and the effective service logon right. Do not
	// silently change local or domain security policy.
	if err := l.verifyServiceLogon(user, domain, &password[0]); err != nil {
		if !errors.Is(err, windows.ERROR_LOGON_TYPE_NOT_GRANTED) {
			return err
		}
		if err := l.requestLogonRight(account, filepath.Dir(exe)); err != nil {
			return err
		}
		if err := l.verifyServiceLogon(user, domain, &password[0]); err != nil {
			return err
		}
	}
	s, err := windows.CreateService(scm, windows.StringToUTF16Ptr(l.Name()),
		windows.StringToUTF16Ptr("Token Dashboard ("+account+")"), windows.SERVICE_QUERY_STATUS,
		windows.SERVICE_WIN32_OWN_PROCESS, windows.SERVICE_DEMAND_START, windows.SERVICE_ERROR_NORMAL,
		windows.StringToUTF16Ptr(windows.ComposeCommandLine([]string{exe, "--service", dataDir})), nil, nil, nil,
		windows.StringToUTF16Ptr(account), &password[0])
	if err != nil {
		return fmt.Errorf("register local service: %w", err)
	}
	return windows.CloseServiceHandle(s)
}

var (
	credUI            = windows.NewLazySystemDLL("credui.dll")
	promptCredentials = credUI.NewProc("CredUIPromptForWindowsCredentialsW")
	unpackCredentials = credUI.NewProc("CredUnPackAuthenticationBufferW")
	logonUser         = windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW")
)

type credUIInfo struct {
	size           uint32
	parent         windows.HWND
	message, title *uint16
	banner         windows.Handle
}

// password returns a mutable, NUL-terminated UTF-16 buffer. The caller clears
// it after CreateService. Never convert it to an immutable Go string.
func (l Local) password(account string) ([]uint16, error) {
	const credUIWinGeneric = 1
	var ui credUIInfo
	ui.size = uint32(unsafe.Sizeof(ui))
	ui.title = windows.StringToUTF16Ptr("Token Dashboard")
	ui.message = windows.StringToUTF16Ptr("Enter the Windows password for " + account + " to run Token Dashboard as a service.")
	var authPackage, size uint32
	var packed unsafe.Pointer
	result, _, _ := promptCredentials.Call(uintptr(unsafe.Pointer(&ui)), 0,
		uintptr(unsafe.Pointer(&authPackage)), 0, 0, uintptr(unsafe.Pointer(&packed)),
		uintptr(unsafe.Pointer(&size)), 0, credUIWinGeneric)
	if result != 0 {
		return nil, fmt.Errorf("prompt for service credentials: %w", windows.Errno(result))
	}
	defer windows.CoTaskMemFree(packed)
	defer clear(unsafe.Slice((*byte)(packed), size))

	var userLen, domainLen, passwordLen uint32
	unpack := func(user, domain, password []uint16) (uintptr, error) {
		ok, _, err := unpackCredentials.Call(0, uintptr(packed), uintptr(size),
			uintptr(unsafe.Pointer(unsafe.SliceData(user))), uintptr(unsafe.Pointer(&userLen)),
			uintptr(unsafe.Pointer(unsafe.SliceData(domain))), uintptr(unsafe.Pointer(&domainLen)),
			uintptr(unsafe.Pointer(unsafe.SliceData(password))), uintptr(unsafe.Pointer(&passwordLen)))
		return ok, err
	}
	if ok, err := unpack(nil, nil, nil); ok != 0 || !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
		return nil, fmt.Errorf("measure Windows credentials: %w", err)
	}
	user := make([]uint16, userLen)
	domain := make([]uint16, domainLen)
	password := make([]uint16, passwordLen)
	if ok, err := unpack(user, domain, password); ok == 0 {
		clear(password)
		return nil, fmt.Errorf("read Windows credentials: %w", err)
	}
	name := windows.UTF16ToString(user)
	if group := windows.UTF16ToString(domain); group != "" {
		name = group + `\` + name
	}
	if l.checkAccount(name) != nil || len(password) == 0 || password[0] == 0 {
		clear(password)
		return nil, errors.New("enter the password for the current Windows account")
	}
	return password, nil
}

func (l Local) verifyServiceLogon(user, domain string, password *uint16) error {
	const logon32LogonService = 5
	var token windows.Token
	ok, _, err := logonUser.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(user))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(domain))), uintptr(unsafe.Pointer(password)),
		logon32LogonService, 0, uintptr(unsafe.Pointer(&token)))
	runtime.KeepAlive(password)
	if ok == 0 {
		return fmt.Errorf("verify Windows service logon: %w", err)
	}
	defer token.Close()
	info, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	if !l.sid.Equals(info.User.Sid) {
		return errors.New("Windows logged on a different service account")
	}
	return nil
}
