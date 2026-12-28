//go:build !windows

package process

func detectPackaged() bool { return false }

func detectPackageFamilyName() (string, bool) { return "", false }

func detectPackageFullName() (string, bool) { return "", false }
