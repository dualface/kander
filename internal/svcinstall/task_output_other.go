//go:build !windows

package svcinstall

func taskErrorOutput(out []byte) []byte { return out }
