//go:build windows

package server

func setImportUmask(int) int { return 0 }
