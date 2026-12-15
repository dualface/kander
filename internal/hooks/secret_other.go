//go:build !unix

package hooks

import "os"

func checkSecretFileMode(string, os.FileMode) error {
	return nil
}

func checkStoreFileMode(string, os.FileMode) error {
	return nil
}
