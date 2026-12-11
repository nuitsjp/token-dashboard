//go:build !unix

package agentconfig

import "os"

func checkSecretFilePermissions(_ os.FileInfo) error {
	return nil
}
