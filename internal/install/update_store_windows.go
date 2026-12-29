package install

import "golang.org/x/sys/windows"

func openStoreUpdates() error {
	uri, err := windows.UTF16PtrFromString("ms-windows-store://downloadsandupdates")
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, uri, nil, nil, windows.SW_SHOWNORMAL)
}
