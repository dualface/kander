package install

var packaged = detectPackaged

func Packaged() bool { return packaged() }
