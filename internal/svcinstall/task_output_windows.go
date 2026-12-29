package svcinstall

import (
	"golang.org/x/sys/windows"
	"unicode/utf8"
)

func taskErrorOutput(out []byte) []byte {
	cp, _ := windows.GetConsoleOutputCP()
	return decodeTaskError(out, cp)
}

func decodeTaskError(out []byte, cp uint32) []byte {
	if utf8.Valid(out) {
		return out
	}
	for _, page := range []uint32{cp, 1, 0} {
		if page == 65001 {
			continue
		}
		buf := make([]uint16, len(out))
		n, err := windows.MultiByteToWideChar(page, 8, &out[0], int32(len(out)), &buf[0], int32(len(buf)))
		if err == nil && n > 0 {
			return []byte(windows.UTF16ToString(buf[:n]))
		}
	}
	return out
}
