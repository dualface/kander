package remote

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
)

func notConfiguredMessage() string {
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return config.Text("remote.not_configured")
	}
	return notConfiguredMessageForDir(cwd)
}

func notConfiguredMessageForDir(dir string) string {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return config.Text("remote.not_configured")
	}
	realDir, err = filepath.Abs(realDir)
	if err != nil {
		return config.Text("remote.not_configured")
	}
	root := realDir
	if mainRoot, err := config.MainWorktree(realDir); err == nil && mainRoot != "" {
		if resolved, rerr := filepath.EvalSymlinks(mainRoot); rerr == nil {
			root = resolved
		} else {
			root = mainRoot
		}
	}
	boardDir := filepath.Join(root, "kanban")
	info, err := os.Lstat(boardDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || fs.IsReparsePoint(boardDir) {
		return config.Text("remote.not_configured")
	}
	if !install.IsV1BoardDir(boardDir) || !v1BoardHasTaskCard(boardDir) {
		return config.Text("remote.not_configured")
	}
	if home, err := Home(); err == nil && home != "" {
		if rec, err := ReadHostRecord(home); err == nil {
			if entry, ok := rec.V1ImportOf(boardDir); ok {
				switch entry.Status {
				case V1ImportStatusImported:
					if entry.Project != "" {
						return config.Text("remote.not_configured_imported", shellQuoteArg(entry.Project))
					}
					return config.Text("remote.not_configured")
				case V1ImportStatusDismissed:
					return config.Text("remote.not_configured")
				}
			}
		}
	}
	return config.Text("remote.not_configured_v1_board", shellQuoteArg(root))
}

func v1BoardHasTaskCard(boardDir string) bool {
	for _, state := range board.States {
		stateDir := filepath.Join(boardDir, state)
		info, err := os.Lstat(stateDir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || fs.IsReparsePoint(stateDir) {
			continue
		}
		entries, err := os.ReadDir(stateDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			entryPath := filepath.Join(stateDir, entry.Name())
			einfo, eerr := os.Lstat(entryPath)
			if eerr != nil || einfo.Mode()&os.ModeSymlink != 0 || fs.IsReparsePoint(entryPath) {
				continue
			}
			if einfo.IsDir() {
				if !board.ValidTaskID(entry.Name()) {
					continue
				}
				specPath := filepath.Join(entryPath, "spec.md")
				sinfo, serr := os.Lstat(specPath)
				if serr == nil && sinfo.Mode().IsRegular() && sinfo.Mode()&os.ModeSymlink == 0 && !fs.IsReparsePoint(specPath) {
					return true
				}
				continue
			}
			if einfo.Mode().IsRegular() {
				if id, ok := strings.CutSuffix(entry.Name(), ".md"); ok && board.ValidTaskID(id) {
					return true
				}
			}
		}
	}
	return false
}

func shellQuoteArg(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := range len(s) {
		c := s[i]
		isWinSep := runtime.GOOS == "windows" && c == '\\'
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '/' || isWinSep || c == '.' || c == '_' || c == '-' || c == ':' || c == '=' || c == '~') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
