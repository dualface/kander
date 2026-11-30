package board

import (
	"context"
	"path/filepath"

	"github.com/dualface/kander/v2/internal/fs"
)

// ListCoordinatorCheckpoints reads existing checkpoints, including groups whose
// cards are missing, so callers cannot mistake damaged membership for completion.
func ListCoordinatorCheckpoints(ctx context.Context, root string) ([]CoordinatorCheckpoint, error) {
	path := control(root, "groups")
	exists, err := fs.DirectoryExists(root, path)
	if err != nil || !exists {
		return nil, err
	}
	entries, err := fs.ListDirectory(root, path)
	if err != nil {
		return nil, err
	}
	var result []CoordinatorCheckpoint
	for _, entry := range entries {
		if !ValidTaskGroup(entry.Name) {
			continue
		}
		if entry.Kind != fs.KindDirectory {
			return nil, coordinatorError("invalid group directory: " + filepath.Join(path, entry.Name))
		}
		checkpoint, found, err := LookupCoordinatorCheckpoint(ctx, root, entry.Name)
		if err != nil {
			return nil, err
		}
		if found {
			result = append(result, checkpoint)
		}
	}
	return result, nil
}
