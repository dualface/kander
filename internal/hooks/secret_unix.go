//go:build unix

package hooks

import (
	"fmt"
	"os"
)

func checkSecretFileMode(path string, mode os.FileMode) error {
	perm := mode.Perm()
	if perm&0o077 != 0 {
		return fmt.Errorf("secret_file %q has overly permissive mode %04o; must not be accessible by group or others (expected 0600 or stricter)", path, perm)
	}
	return nil
}
