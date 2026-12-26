package board

import (
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
)

func HasTaskEntries(root string) (bool, error) {
	parent := filepath.Dir(root)
	if exists, err := fs.DirectoryExists(parent, root); err != nil || !exists {
		return false, err
	}
	for _, state := range States {
		dir := filepath.Join(root, state)
		exists, err := fs.DirectoryExists(root, dir)
		if err != nil {
			return false, err
		}
		if !exists {
			continue
		}
		entries, err := fs.ListDirectory(root, dir)
		if err != nil {
			return false, err
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name, ".") {
				return true, nil
			}
		}
	}
	return false, nil
}
