//go:build !windows

package svcinstall

func nativeTasks(s schtasks) platform { return s }
