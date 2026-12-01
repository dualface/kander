package config

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
)

// PolicyCacheFile describes a cache's ownership without exposing its policy values.
// DecodeError is nonempty for a damaged or unsupported record; Path always names the file.
type PolicyCacheFile struct {
	Path, Origin, ProjectID, DecodeError string
}

// ListPolicyCacheFiles lists regular policy records without creating or changing files.
func ListPolicyCacheFiles(home string) ([]PolicyCacheFile, error) {
	dir := filepath.Join(home, policyCacheDir)
	entries, err := fs.ListDirectory(home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []PolicyCacheFile
	for _, e := range entries {
		if e.Kind != fs.KindFile || !strings.HasSuffix(e.Name, ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name)
		data, found, err := fs.ReadRegularFileIfExists(home, path)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		var r policyCacheRecord
		decodeErr := json.Unmarshal(data, &r)
		item := PolicyCacheFile{Path: path, Origin: r.Origin, ProjectID: r.ProjectID}
		if decodeErr == nil {
			_, decodeErr = decodePolicyCache(data, r.Origin, r.ProjectID)
		}
		if decodeErr != nil {
			item.DecodeError = decodeErr.Error()
		}
		out = append(out, item)
	}
	return out, nil
}

// RemovePolicyCache serializes deletion with refreshes and retains the cache lock file.
// A damaged record or a record whose ownership differs from its cache key is never removed.
func RemovePolicyCache(ctx context.Context, home, serverURL, projectID string) error {
	refresh, err := BeginPolicyRefresh(ctx, home, serverURL, projectID)
	if err != nil {
		return err
	}
	defer refresh.End()
	path := PolicyCachePath(home, serverURL, projectID)
	data, found, err := fs.ReadRegularFileIfExists(home, path)
	if err != nil || !found {
		return err
	}
	if _, err := decodePolicyCache(data, serverURL, projectID); err != nil {
		return err
	}
	_, err = fs.RemoveRegularFileIfExists(home, path)
	return err
}
