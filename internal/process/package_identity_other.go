//go:build !windows

package process

func detectPackaged() bool { return false }
