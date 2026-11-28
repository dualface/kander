package install

import (
	"fmt"
	"path/filepath"
	"runtime"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

// Request is a complete, non-interactive binary installation request.
type Request struct {
	Source       string
	DeleteLegacy bool
	// CopyBinary opts into the binary copy into the global bin directory.
	CopyBinary bool
}

// Result records what Perform wrote.
type Result struct {
	Paths         config.InstallPaths
	DestBinary    string
	RunBinary     string
	Copied        bool
	Legacy        []string
	LegacyRemoved bool
	// StaleRemoved lists the rename-aside copies removed after the copy.
	StaleRemoved []string
}

// Perform copies the binary into the global bin directory when requested and removes the
// legacy entries. RunBinary is the entry used afterward. Everything else an installation
// writes (the rules, the configuration, the legacy cleanup, the services, the host record) is
// the work of the install steps kander install runs after Perform, which doctor and the
// version refresh share.
func Perform(req Request) (Result, error) {
	var result Result
	copyBinary := req.CopyBinary
	source, err := resolveSource(req.Source, copyBinary)
	if err != nil {
		return result, err
	}
	result.RunBinary = source
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return result, err
	}
	result.Paths = paths
	dest := filepath.Join(paths.BinDir, binaryName())
	if copyBinary {
		result.DestBinary = dest
		if err := rejectDest(dest); err != nil {
			return result, err
		}
	}
	legacy, err := scanLegacy(paths.BinDir)
	if err != nil {
		return result, err
	}
	result.Legacy = legacy
	dirs := []string{paths.ShareDir}
	if copyBinary {
		dirs = append([]string{paths.BinDir}, dirs...)
	}
	for _, dir := range dirs {
		if err := fs.EnsureInheritedDirectoryPath(dir); err != nil {
			return result, err
		}
	}
	if copyBinary {
		result.Copied, err = installBinary(source, dest)
		if err != nil {
			return result, fmt.Errorf("%s", config.Text("install.failed_to_write_binary", err.Error()))
		}
		result.RunBinary = dest

	}
	if req.DeleteLegacy && len(result.Legacy) > 0 {
		if !destIsExecutable(result.RunBinary) {
			return result, fmt.Errorf("%s", config.Text("install.new_entry_not_executable", result.RunBinary))
		}
		if err := removeLegacy(paths.BinDir, result.Legacy); err != nil {
			return result, err
		}
		result.LegacyRemoved = true
	}
	if copyBinary {
		result.StaleRemoved = CleanupStaleBinary(paths)
	}
	return result, nil
}

func installBinary(source, dest string) (bool, error) {
	if sameFile(source, dest) {
		return false, nil
	}
	data, err := readSource(source)
	if err != nil {
		return false, err
	}
	if err := writeBinary(dest, data); err != nil {
		return false, err
	}
	return true, nil
}

func readSource(path string) ([]byte, error) {
	if err := rejectSource(path); err != nil {
		return nil, err
	}
	anchor, err := fileAnchor(path)
	if err != nil {
		return nil, err
	}
	return fs.ReadRegularFile(anchor, path)
}

var (
	writeExec   = fs.WriteExecutableAtomicInherited
	fileIsBusy  = fs.IsBusyFile
	asideOnBusy = windowsBusyAside
)

func windowsBusyAside() bool {
	return runtime.GOOS == "windows"
}

func writeBinary(dest string, data []byte) error {
	anchor, err := fileAnchor(dest)
	if err != nil {
		return err
	}
	CleanupStaleBinary(config.InstallPaths{BinDir: filepath.Dir(dest)})
	err = writeExec(anchor, dest, data, true)
	if err == nil {
		return nil
	}
	if !asideOnBusy() || !fileIsBusy(err) {
		return err
	}
	aside := dest + ".old"
	_, _ = fs.RemoveNonDirectoryIfExists(anchor, aside)
	if renameErr := fs.Rename(anchor, dest, aside); renameErr != nil {
		return err
	}
	if writeErr := writeExec(anchor, dest, data, false); writeErr != nil {
		if restoreErr := fs.Rename(anchor, aside, dest); restoreErr != nil {
			return fmt.Errorf("write replacement: %w; restore original: %v", writeErr, restoreErr)
		}
		return writeErr
	}
	return nil
}
