//go:build !windows

package install

import "errors"

func openStoreUpdates() error { return errors.ErrUnsupported }
