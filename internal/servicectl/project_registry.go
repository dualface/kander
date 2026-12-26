package servicectl

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
)

const projectRegistryName = "projects.json"

type RegisteredProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Dir  string `json:"dir"`
}

func FindRegisteredProject(dataDir, id, name string) (RegisteredProject, bool, error) {
	if id == "" && name == "" {
		return RegisteredProject{}, false, nil
	}
	data, found, err := fs.ReadRegularFileIfExists(dataDir, filepath.Join(dataDir, projectRegistryName))
	if err != nil || !found {
		return RegisteredProject{}, false, err
	}
	var wire struct {
		Projects json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return RegisteredProject{}, false, err
	}
	entries := wire.Projects
	if bytes.HasPrefix(entries, []byte("{")) {
		var retired struct {
			Entries json.RawMessage `json:"entries"`
		}
		if err := json.Unmarshal(entries, &retired); err != nil {
			return RegisteredProject{}, false, err
		}
		entries = retired.Entries
	}
	var projects []RegisteredProject
	if err := json.Unmarshal(entries, &projects); err != nil {
		return RegisteredProject{}, false, err
	}
	for _, p := range projects {
		if id != "" && p.ID != id || id == "" && p.Name != name {
			continue
		}
		if p.Dir == "" {
			p.Dir = api.ProjectDirName(p.Name)
		}
		if p.Dir == "." || !filepath.IsLocal(p.Dir) || strings.ContainsAny(p.Dir, `/\`) {
			return RegisteredProject{}, false, errors.New("invalid project directory in " + projectRegistryName)
		}
		return p, true, nil
	}
	return RegisteredProject{}, false, nil
}
