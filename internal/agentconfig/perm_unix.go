//go:build unix

package agentconfig

import (
	"errors"
	"os"
)

func checkSecretFilePermissions(info os.FileInfo) error {
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("config file containing tokens must have owner-only permissions (0600)")
	}
	return nil
}
