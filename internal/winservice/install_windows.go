package winservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

const serviceFile = "token-dashboard-service.exe"

// Stage only this executable and its build-pinned collector. The desktop is
// installed per-user, so its writable directory must never be the service path.
func (l Local) stage(toolHash string) (string, string, error) {
	target, err := l.Executable()
	if err != nil {
		return "", "", err
	}
	source, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	dir := filepath.Dir(target)
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return "", "", err
	}
	if err := checkDirectory(parent); err != nil {
		return "", "", err
	}
	staged, err := os.MkdirTemp(parent, "install-")
	if err != nil {
		return "", "", err
	}
	if err := l.copyBinaries(staged, source, toolHash); err != nil {
		return "", "", errors.Join(err, cleanBinaries(staged))
	}
	return staged, dir, nil
}

func checkDirectory(path string) error {
	attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
	if err != nil {
		return err
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || attrs&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return errors.New("expected a protected service directory")
	}
	return nil
}

func (l Local) copyBinaries(dir, source, toolHash string) error {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;GRGX;;;" + l.sid.String() + ")")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return err
	}
	if _, err := copyExecutable(source, filepath.Join(dir, serviceFile)); err != nil {
		return err
	}
	hash, err := copyExecutable(filepath.Join(filepath.Dir(source), "tokscale.exe"), filepath.Join(dir, "tokscale.exe"))
	if err != nil {
		return err
	}
	if hash != toolHash {
		return errors.New("tokscale.exe does not match this version of Token Dashboard")
	}
	return nil
}

func copyExecutable(from, to string) (string, error) {
	in, err := os.Open(from)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, digest), in)
	return hex.EncodeToString(digest.Sum(nil)), errors.Join(err, out.Close())
}

// Never remove arbitrary contents, user settings, credentials, or usage data.
func cleanBinaries(dir string) error {
	if err := checkDirectory(dir); err != nil {
		return err
	}
	for _, name := range []string{serviceFile, "tokscale.exe", grantFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Remove(dir)
}

func (l Local) removeFiles() error {
	exe, err := l.Executable()
	if err != nil {
		return err
	}
	if err := checkDirectory(filepath.Dir(filepath.Dir(exe))); err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	if err := checkDirectory(dir); err != nil {
		return err
	}
	if err := l.releaseLogonRight(dir); err != nil {
		return err
	}
	return cleanBinaries(dir)
}

func (l Local) install(dataDir, toolHash string) error {
	status, err := l.Status()
	if err != nil {
		return err
	}
	if status.Registered {
		return errors.New("a service is already registered for this account")
	}
	staged, dir, err := l.stage(toolHash)
	if err != nil {
		return err
	}
	if err := os.Rename(staged, dir); err != nil {
		return errors.Join(err, cleanBinaries(staged))
	}
	if err := l.Register(dataDir); err != nil {
		if cleanupErr := l.removeFiles(); cleanupErr != nil {
			return fmt.Errorf("registration failed (%v), cleanup failed: %w", err, cleanupErr)
		}
		return err
	}
	return nil
}

func (l Local) update(ctx context.Context, toolHash string) error {
	status, err := l.Status()
	if err != nil || !status.Registered {
		return err
	}
	staged, dir, err := l.stage(toolHash)
	if err != nil {
		return err
	}
	if err := checkDirectory(dir); err != nil {
		return errors.Join(err, cleanBinaries(staged))
	}
	owned, err := l.ownsGrant(dir)
	if err != nil {
		return errors.Join(err, cleanBinaries(staged))
	}
	if owned {
		if err := os.WriteFile(filepath.Join(staged, grantFile), []byte(l.sid.String()), 0600); err != nil {
			return errors.Join(err, cleanBinaries(staged))
		}
	}
	running := status.State != svc.Stopped
	if running {
		if err := l.Stop(ctx); err != nil {
			return errors.Join(err, cleanBinaries(staged))
		}
	}
	resume := func() error {
		if !running {
			return nil
		}
		return l.Start(ctx)
	}
	old := staged + "-old"
	if err := os.Rename(dir, old); err != nil {
		return errors.Join(err, cleanBinaries(staged), resume())
	}
	restore := func() error {
		if err := os.Rename(old, dir); err != nil {
			return fmt.Errorf("restore previous service: %w", err)
		}
		return resume()
	}
	if err := os.Rename(staged, dir); err != nil {
		return errors.Join(err, cleanBinaries(staged), restore())
	}
	if err := resume(); err != nil {
		if stopErr := l.Stop(ctx); stopErr != nil {
			return errors.Join(err, stopErr)
		}
		if cleanupErr := cleanBinaries(dir); cleanupErr != nil {
			return errors.Join(err, cleanupErr)
		}
		return errors.Join(err, restore())
	}
	return cleanBinaries(old)
}

// StopPending may end just before Windows releases the executable image.
func waitForExit(ctx context.Context, process windows.Handle) error {
	for {
		status, err := windows.WaitForSingleObject(process, 200)
		if err != nil {
			return err
		}
		if status == windows.WAIT_OBJECT_0 {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("wait for service process: %w", err)
		}
	}
}
