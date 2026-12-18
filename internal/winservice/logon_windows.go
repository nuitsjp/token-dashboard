package winservice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	serviceLogon = "SeServiceLogonRight"
	grantFile    = "service-logon.sid"
)

var (
	policyDLL    = windows.NewLazySystemDLL("advapi32.dll")
	openPolicy   = policyDLL.NewProc("LsaOpenPolicy")
	closePolicy  = policyDLL.NewProc("LsaClose")
	listRights   = policyDLL.NewProc("LsaEnumerateAccountRights")
	freeRights   = policyDLL.NewProc("LsaFreeMemory")
	addRights    = policyDLL.NewProc("LsaAddAccountRights")
	removeRights = policyDLL.NewProc("LsaRemoveAccountRights")
)

type policy windows.Handle

func localPolicy() (policy, error) {
	const lookupNames, createAccount = 0x800, 0x10
	var attrs windows.OBJECT_ATTRIBUTES
	var handle policy
	status, _, _ := openPolicy.Call(0, uintptr(unsafe.Pointer(&attrs)), lookupNames|createAccount, uintptr(unsafe.Pointer(&handle)))
	if status != 0 {
		return 0, fmt.Errorf("open local security policy: %w", windows.NTStatus(status).Errno())
	}
	return handle, nil
}

func (p policy) check(sid *windows.SID) error {
	var list *windows.NTUnicodeString
	var count uint32
	status, _, _ := listRights.Call(uintptr(p), uintptr(unsafe.Pointer(sid)), uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&count)))
	if windows.NTStatus(status) == windows.STATUS_OBJECT_NAME_NOT_FOUND {
		return nil
	}
	if status != 0 {
		return fmt.Errorf("read Windows account rights: %w", windows.NTStatus(status).Errno())
	}
	defer freeRights.Call(uintptr(unsafe.Pointer(list)))
	for _, right := range unsafe.Slice(list, count) {
		switch right.String() {
		case "SeDenyServiceLogonRight":
			return errors.New("Windows policy denies service logon for this account or group. Contact your administrator")
		case serviceLogon:
			// The effective logon was refused despite an existing assignment.
			return errors.New("Windows rejected service logon despite an existing grant. Check your security policy")
		}
	}
	return nil
}

func (p policy) change(sid *windows.SID, grant bool) error {
	right, err := windows.NewNTUnicodeString(serviceLogon)
	if err != nil {
		return err
	}
	var result uintptr
	if grant {
		result, _, _ = addRights.Call(uintptr(p), uintptr(unsafe.Pointer(sid)), uintptr(unsafe.Pointer(right)), 1)
	} else {
		// AllRights is false: never remove any other assignment.
		result, _, _ = removeRights.Call(uintptr(p), uintptr(unsafe.Pointer(sid)), 0, uintptr(unsafe.Pointer(right)), 1)
		if windows.NTStatus(result) == windows.STATUS_OBJECT_NAME_NOT_FOUND {
			return nil
		}
	}
	if result != 0 {
		return fmt.Errorf("change service logon permission: %w", windows.NTStatus(result).Errno())
	}
	return nil
}

// Only a failed service logon with ERROR_LOGON_TYPE_NOT_GRANTED reaches here.
// Do not change a deny rule or take ownership of an existing assignment.
func (l Local) requestLogonRight(account, dir string) error {
	p, err := localPolicy()
	if err != nil {
		return err
	}
	defer closePolicy.Call(uintptr(p))
	if err := p.check(l.sid); err != nil {
		return err
	}
	for _, group := range l.groups {
		if err := p.check(group.Sid); err != nil {
			return err
		}
	}
	message := fmt.Sprintf("Allow %s to log on as a service on this PC?\n\nToken Dashboard needs this Windows account right while it runs as a service. It applies to all services using the account. Token Dashboard will remove the right it adds when you return to System tray or uninstall.", account)
	const yes = 6
	answer, err := windows.MessageBox(0, windows.StringToUTF16Ptr(message), windows.StringToUTF16Ptr("Token Dashboard"), windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND)
	if err != nil {
		return err
	}
	if answer != yes {
		return windows.ERROR_CANCELLED
	}
	if err := p.change(l.sid, true); err != nil {
		return err
	}
	// This marker lives beside the protected service, never in user-writable settings.
	if err := os.WriteFile(filepath.Join(dir, grantFile), []byte(l.sid.String()), 0600); err != nil {
		return errors.Join(err, p.change(l.sid, false))
	}
	return nil
}

func (l Local) ownsGrant(dir string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, grantFile))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if string(data) != l.sid.String() {
		return false, errors.New("service logon grant belongs to another account")
	}
	return true, nil
}

func (l Local) releaseLogonRight(dir string) error {
	owned, err := l.ownsGrant(dir)
	if err != nil || !owned {
		return err
	}
	p, err := localPolicy()
	if err != nil {
		return err
	}
	defer closePolicy.Call(uintptr(p))
	return p.change(l.sid, false)
}
