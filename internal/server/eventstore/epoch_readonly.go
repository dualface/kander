package eventstore

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
)

func ReadEpochReadOnly(ctx context.Context, dataDir string) (string, bool, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", false, errors.New("eventstore: data directory is required")
	}
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		return "", false, err
	}
	dirExists, err := fs.DirectoryExists(absDir, absDir)
	if err != nil {
		return "", false, err
	}
	if !dirExists {
		return "", false, nil
	}

	path := filepath.Join(absDir, filename)
	files, err := inspectDatabaseFiles(absDir, path)
	if err != nil {
		return "", false, err
	}
	if !files.main {
		if files.anySidecar() {
			return "", false, corruptError(path, "database file is missing while SQLite sidecar files exist")
		}
		return "", false, nil
	}

	var epoch string
	err = withReadOnlySnapshot(ctx, absDir, path, files, func(q queryRunner) error {
		if err := checkQuickCheck(ctx, q, path); err != nil {
			return err
		}
		ep, _, err := verifySchemaMeta(ctx, q, path)
		if err != nil {
			return err
		}
		epoch = ep
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return epoch, true, nil
}
