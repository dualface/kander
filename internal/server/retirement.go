package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/hooks"
)

const retiredFormat = "retired-groups-v1"

var projectDirNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)

func validProjectDirName(dir string) bool {
	return projectDirNameRe.MatchString(dir) && dir != "." && dir != ".." && !strings.HasSuffix(dir, ".")
}

type registryProject struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Dir       string             `json:"dir,omitempty"`
	Remote    string             `json:"remote,omitempty"`
	CreatedAt time.Time          `json:"created_at"`
	BoardPath string             `json:"board_path,omitempty"`
	Policy    *api.ProjectPolicy `json:"policy,omitempty"`
}

func (p registryProject) apiProject() api.Project {
	return api.Project{
		ID:        p.ID,
		Name:      p.Name,
		Remote:    p.Remote,
		CreatedAt: p.CreatedAt,
		BoardPath: p.BoardPath,
		Policy:    p.Policy,
	}
}

func registryProjectFrom(info api.Project, dir string) registryProject {
	return registryProject{
		ID:        info.ID,
		Name:      info.Name,
		Dir:       dir,
		Remote:    info.Remote,
		CreatedAt: info.CreatedAt,
	}
}

type retiredRegistry struct {
	Format  string            `json:"format"`
	Entries []registryProject `json:"entries"`
}

type registryWire struct {
	Projects         json.RawMessage   `json:"projects"`
	BindingRevisions map[string]uint64 `json:"binding_revisions,omitempty"`
	RenameRevisions  map[string]uint64 `json:"rename_revisions,omitempty"`
}

func readRegistryState(data string) (registry, bool, error) {
	reg, retired, _, err := readRegistryStateWithMeta(data)
	return reg, retired, err
}

func readRegistryStateWithMeta(data string) (registry, bool, bool, error) {
	var wire registryWire
	found, err := readJSON(data, "projects.json", &wire)
	if err != nil || !found {
		return registry{}, false, false, err
	}
	reg := registry{BindingRevisions: wire.BindingRevisions, RenameRevisions: wire.RenameRevisions}
	retired := bytes.HasPrefix(wire.Projects, []byte("{"))
	if retired {
		var value retiredRegistry
		if err := json.Unmarshal(wire.Projects, &value); err != nil || value.Format != retiredFormat || value.Entries == nil {
			return reg, false, false, errors.New("invalid projects.json retirement format")
		}
		reg.Projects = value.Entries
	} else if err := json.Unmarshal(wire.Projects, &reg.Projects); err != nil || reg.Projects == nil {
		return reg, false, false, errors.New("invalid projects.json registry")
	}
	ids := map[string]bool{}
	names := map[string]bool{}
	dirs := map[string]bool{}
	missingDir := false
	for i, info := range reg.Projects {
		if !api.ValidProjectName(info.Name) || !api.ValidProjectID(info.ID) {
			return registry{}, false, false, errors.New("server data directory " + data + " holds project " + info.ID + " (" + info.Name + ") with an invalid project identity; remove the data directory and import the boards again")
		}
		dir := info.Dir
		if dir == "" {
			missingDir = true
			dir = api.ProjectDirName(info.Name)
		}
		if !validProjectDirName(dir) {
			return registry{}, false, false, fmt.Errorf("invalid project directory %q for project %s in projects.json", dir, info.ID)
		}
		if ids[info.ID] {
			return registry{}, false, false, fmt.Errorf("duplicate project %s in projects.json", info.ID)
		}
		if names[info.Name] {
			return registry{}, false, false, fmt.Errorf("duplicate project name %s in projects.json", info.Name)
		}
		lowerDir := strings.ToLower(dir)
		if dirs[lowerDir] {
			return registry{}, false, false, fmt.Errorf("duplicate project directory %s in projects.json", dir)
		}
		ids[info.ID] = true
		names[info.Name] = true
		dirs[lowerDir] = true
		reg.Projects[i].Dir = dir
		reg.Projects[i].BoardPath = projectBoardPathForDir(data, dir)
	}
	return reg, retired, missingDir, nil
}

func writeRegistryState(data string, reg registry, retired bool) error {
	entries := make([]registryProject, len(reg.Projects))
	for i, p := range reg.Projects {
		p.BoardPath = ""
		if p.Dir == "" {
			p.Dir = api.ProjectDirName(p.Name)
		}
		entries[i] = p
	}
	if !retired {
		return writeJSON(data, "projects.json", registry{
			Projects:         entries,
			BindingRevisions: reg.BindingRevisions,
			RenameRevisions:  reg.RenameRevisions,
		})
	}
	raw, err := json.Marshal(retiredRegistry{Format: retiredFormat, Entries: entries})
	if err != nil {
		return err
	}
	return writeJSON(data, "projects.json", registryWire{
		Projects:         raw,
		BindingRevisions: reg.BindingRevisions,
		RenameRevisions:  reg.RenameRevisions,
	})
}

type retirementReport struct {
	Schema         int                 `json:"schema_version"`
	ServerReady    bool                `json:"server_ready"`
	Sealed         bool                `json:"sealed"`
	HostsConfirmed bool                `json:"hosts_confirmed"`
	KnownClients   []string            `json:"known_clients"`
	Projects       []retirementProject `json:"projects"`
}

func (x retirementReport) firstBlocked() string {
	for _, p := range x.Projects {
		if p.ReadError != "" || len(p.Blockers) > 0 {
			return p.Name
		}
	}
	return ""
}

func inspectRetirement(ctx context.Context, data string, reg registry, retired bool) (retirementReport, error) {
	report := retirementReport{Schema: 1, Sealed: retired, HostsConfirmed: retired, KnownClients: []string{}, Projects: []retirementProject{}}
	var hosts hostRegistry
	if _, err := readJSON(data, hostsFile, &hosts); err != nil {
		return report, err
	}
	for _, h := range hosts.Hosts {
		if !api.ValidIdentity(h.ClientID) {
			return report, errors.New("invalid hosts.json identity")
		}
		report.KnownClients = append(report.KnownClients, h.ClientID)
	}
	slices.Sort(report.KnownClients)
	registered := map[string]bool{}
	for _, info := range reg.Projects {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		registered[strings.ToLower(info.Dir)] = true
		item := retirementProject{Name: info.Name, ID: info.ID}
		err := board.WithReadOnlySnapshotContext(ctx, projectBoardPathForDir(data, info.Dir), func(r *board.ReadTx) error {
			item = retirementProject{Name: info.Name, ID: info.ID}
			if value, _, err := r.GetMeta(v2BetaMigrationMetaKey); err != nil {
				return err
			} else if value == v2BetaMigrationPendingBackup {
				return errors.New("unfinished legacy board migration")
			}
			return item.scan(r, !retired)
		})
		if err != nil {
			item.ReadError = err.Error()
		}
		report.Projects = append(report.Projects, item)
	}
	entries, err := fs.ListDirectory(data, filepath.Join(data, "projects"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return report, err
	}
	for _, entry := range entries {
		if registered[strings.ToLower(entry.Name)] {
			continue
		}
		item := retirementProject{Name: entry.Name}
		root := filepath.Join(data, "projects", entry.Name)
		if entry.Kind != fs.KindDirectory {
			item.ReadError = "invalid project directory"
		} else if err := refuseOccupiedProjectDir(root, entry.Name); err != nil {
			item.ReadError = "unregistered project directory is occupied or unreadable"
		} else {
			db := filepath.Join(root, board.ProjectStoreFilename)
			if exists, err := fs.RegularFileExists(root, db); err != nil {
				item.ReadError = err.Error()
			} else if exists {
				err = board.WithReadOnlySnapshotContext(ctx, db, func(r *board.ReadTx) error {
					item = retirementProject{Name: entry.Name}
					return item.scan(r, true)
				})
				if err != nil {
					item.ReadError = err.Error()
				}
			}
		}
		if item.ReadError != "" || len(item.Blockers) > 0 {
			report.Projects = append(report.Projects, item)
		}
	}
	report.ServerReady = report.firstBlocked() == ""
	return report, nil
}

func runRetirement(ctx context.Context, data string, seal, confirmed bool) (report retirementReport, err error) {
	if seal != confirmed {
		return report, errors.New(config.Text("retirement.confirm"))
	}
	guard, err := lockOffline(data)
	if err != nil {
		return report, err
	}
	defer func() { err = errors.Join(err, guard.Close()) }()
	reg, retired, err := readRegistryState(data)
	if err != nil {
		return report, err
	}
	if !retired {
		raw, found, err := fs.ReadRegularFileIfExists(data, filepath.Join(data, "projects.json"))
		if err != nil {
			return report, err
		}
		if found {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&registry{}); err != nil {
				return report, fmt.Errorf("projects.json: %w", err)
			}
		} else if initialized, err := fs.RegularFileExists(data, filepath.Join(data, "secret.json")); err != nil || !initialized {
			return report, errors.Join(err, errors.New("missing Kander server registry"))
		}
	}
	report, err = inspectRetirement(ctx, data, reg, retired)
	if err != nil || retired || !seal || !report.ServerReady {
		return report, err
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if err := writeRegistryState(data, reg, true); err != nil {
		return report, err
	}
	if err := fs.SyncTree(data, data, []string{"projects.json"}, nil); err != nil {
		return report, err
	}
	report.Sealed = true
	report.HostsConfirmed = true
	return report, nil
}

func NewRetirementCommand() *cobra.Command {
	var data string
	var seal, confirmed bool
	c := &cobra.Command{Use: "retirement", Args: command.Args(0, 0), RunE: func(c *cobra.Command, _ []string) error {
		if !filepath.IsAbs(data) || seal != confirmed {
			return command.Usage("retirement.confirm")
		}
		report, err := runRetirement(c.Context(), filepath.Clean(data), seal, confirmed)
		if err != nil {
			if command.JSON() {
				return command.Exit(command.Fail(err))
			}
			fmt.Fprintln(os.Stderr, "kander server:", err)
			return command.Exit(1)
		}
		code := 0
		if !report.ServerReady {
			code = 1
		}
		return command.Exit(command.ObjectStatus(report, code))
	}}
	c.Flags().StringVar(&data, "data", "", "")
	c.Flags().BoolVar(&seal, "seal", false, "")
	c.Flags().BoolVar(&confirmed, "hosts-confirmed", false, "")
	return c
}

func (s *Server) requireRetiredRegistry() error {
	reg, sealed, missingDir, err := readRegistryStateWithMeta(s.data)
	if err != nil {
		return err
	}
	if sealed {
		if !missingDir {
			return nil
		}
		if err := writeRegistryState(s.data, reg, true); err != nil {
			return err
		}
		return fs.SyncTree(s.data, s.data, []string{"projects.json"}, nil)
	}
	raw, found, err := fs.ReadRegularFileIfExists(s.data, filepath.Join(s.data, "projects.json"))
	if err != nil {
		return err
	}
	if !found {
		entries, err := fs.ListDirectory(s.data, s.data)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			switch entry.Name {
			case hooks.HooksDirName, "server.lock", "server.log", "server.log.1.gz", "startup-progress.json":
			default:
				return errors.New(config.Text("retirement.required"))
			}
		}
		return writeRegistryState(s.data, registry{}, true)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&registry{}); err != nil {
		return fmt.Errorf("projects.json: %w", err)
	}
	if err := writeRegistryState(s.data, reg, true); err != nil {
		return err
	}
	if err := fs.SyncTree(s.data, s.data, []string{"projects.json"}, nil); err != nil {
		return err
	}
	s.log.Warn("sealed the project registry: task groups and orchestration are retired", "projects", len(reg.Projects))
	return nil
}

func retiredOperation() *api.Error {
	return apiError(api.CodeProtocolIncompatible, config.Text("board.groups_retired"))
}
