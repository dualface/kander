//go:build windows

package process

import (
	"errors"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetCurrentPackageFullName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentPackageFullName")

var detectPackaged = sync.OnceValue(func() bool {
	if procGetCurrentPackageFullName.Find() != nil {
		return false
	}
	var length uint32
	result, _, _ := procGetCurrentPackageFullName.Call(uintptr(unsafe.Pointer(&length)), 0)
	return errors.Is(windows.Errno(result), windows.ERROR_INSUFFICIENT_BUFFER)
})
