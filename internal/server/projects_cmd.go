package server

import (
	"errors"
	"os"

	"github.com/dualface/kander/v2/api"
)

func ListProjectsOffline(data string) ([]api.Project, error) {
	dir, err := dataDir(data)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return []api.Project{}, nil
	} else if err != nil {
		return nil, err
	}
	projects, err := readRegistry(dir)
	if err != nil {
		return nil, err
	}
	if projects == nil {
		projects = []api.Project{}
	}
	return projects, nil
}
