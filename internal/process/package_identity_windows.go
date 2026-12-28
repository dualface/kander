//go:build windows

package process

import (
	"errors"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32Package                 = windows.NewLazySystemDLL("kernel32.dll")
	procGetCurrentPackageFullName   = kernel32Package.NewProc("GetCurrentPackageFullName")
	procGetCurrentPackageFamilyName = kernel32Package.NewProc("GetCurrentPackageFamilyName")
)

func queryCurrentPackageString(proc *windows.LazyProc) (string, bool) {
	if proc.Find() != nil {
		return "", false
	}
	var length uint32
	result, _, _ := proc.Call(uintptr(unsafe.Pointer(&length)), 0)
	if !errors.Is(windows.Errno(result), windows.ERROR_INSUFFICIENT_BUFFER) || length == 0 {
		return "", false
	}
	buf := make([]uint16, length)
	result, _, _ = proc.Call(uintptr(unsafe.Pointer(&length)), uintptr(unsafe.Pointer(&buf[0])))
	if windows.Errno(result) != windows.ERROR_SUCCESS {
		return "", false
	}
	name := windows.UTF16ToString(buf)
	if name == "" {
		return "", false
	}
	return name, true
}

var detectPackaged = sync.OnceValue(func() bool {
	if procGetCurrentPackageFullName.Find() != nil {
		return false
	}
	var length uint32
	result, _, _ := procGetCurrentPackageFullName.Call(uintptr(unsafe.Pointer(&length)), 0)
	return errors.Is(windows.Errno(result), windows.ERROR_INSUFFICIENT_BUFFER)
})

var detectPackageFamilyName = sync.OnceValues(func() (string, bool) {
	return queryCurrentPackageString(procGetCurrentPackageFamilyName)
})

var detectPackageFullName = sync.OnceValues(func() (string, bool) {
	return queryCurrentPackageString(procGetCurrentPackageFullName)
})
