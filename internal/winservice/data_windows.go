package winservice

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Machine-scoped DPAPI relies on file permissions for isolation. Apply the
// protected DACL at creation, before writing even the first settings file.
func (l Local) dataACL() (*windows.SECURITY_DESCRIPTOR, error) {
	return windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + l.sid.String() + ")(A;OICI;0x1301bf;;;" + serviceSID + ")")
}

func (l Local) DataDirectory(appID string) (string, error) {
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, appID)
	sd, err := l.dataACL()
	if err != nil {
		return "", err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err := windows.CreateDirectory(windows.StringToUTF16Ptr(dir), &sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return "", fmt.Errorf("create the protected data directory: %w", err)
	}
	return dir, l.checkDataDir(dir)
}

// Do not accept an arbitrary path supplied by a client of the elevated helper.
// The sole directory below ProgramData must be protected for this operator.
func (l Local) checkDataDir(dir string) error {
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Dir(dir), base) || filepath.Clean(dir) != dir {
		return errors.New("Windows service data must be stored directly under ProgramData")
	}
	if err := checkDirectory(dir); err != nil {
		return err
	}
	want, err := l.dataACL()
	if err != nil {
		return err
	}
	have, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	// Windows may set the auto-inherited flag on a protected ACL.
	if strings.Replace(have.String(), "D:PAI", "D:P", 1) != want.String() {
		return errors.New("the data directory is not protected for this Windows user and Token Dashboard")
	}
	return nil
}
