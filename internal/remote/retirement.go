package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

type retirementRecord struct {
	Kind        string   `json:"kind"`
	Namespace   string   `json:"namespace"`
	ProjectID   string   `json:"project_id,omitempty"`
	ExecutionID string   `json:"execution_id"`
	Tasks       []string `json:"tasks,omitempty"`
	Phase       string   `json:"phase,omitempty"`
}

type hostRetirement struct {
	Schema      int                   `json:"schema_version"`
	ClientID    string                `json:"client_id,omitempty"`
	ManualCheck bool                  `json:"manual_check_required"`
	Records     []retirementRecord    `json:"records"`
	Config      config.RetirementKeys `json:"config_keys"`
	Registered  map[string][]string   `json:"registered_overlay_keys"`
}

func inspectHostRetirement(home, cwd string) (hostRetirement, error) {
	report := hostRetirement{Schema: 1, ManualCheck: true, Records: []retirementRecord{}, Registered: map[string][]string{}}
	var err error
	report.Config, err = config.InspectRetirementKeys(cwd)
	if err != nil {
		return report, err
	}
	if exists, err := fs.DirectoryExists(filepath.Dir(home), home); err != nil || !exists {
		return report, errors.Join(err, errors.New(config.Text("retirement.home")))
	}
	report.ClientID, _, err = readClientID(home, false)
	if err != nil {
		return report, err
	}
	host, err := ReadHostRecord(home)
	if err != nil {
		return report, err
	}
	for _, p := range host.Projects {
		if !api.ValidProjectName(p.Project) || !filepath.IsAbs(p.Root) {
			return report, errors.New(config.Text("retirement.home"))
		}
		id := api.ProjectID(p.Project)
		ns := projectNamespace(p.ServerURL, id)
		if stat, err := os.Stat(p.Root); err != nil || !stat.IsDir() {
			return report, fmt.Errorf("%s: %w", id, errors.Join(err, errors.New(config.Text("retirement.home"))))
		}
		keys, err := config.InspectRetirementKeys(p.Root)
		if err != nil {
			return report, fmt.Errorf("%s: %w", id, err)
		}
		report.Registered[ns] = keys.Overlay
	}
	for _, tree := range []string{"sessions", "projects"} {
		dir := filepath.Join(home, tree)
		entries, err := fs.ListDirectory(home, dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return report, err
		}
		for _, entry := range entries {
			if entry.Kind != fs.KindDirectory {
				continue
			}
			root := filepath.Join(dir, entry.Name)
			if tree == "projects" {
				root = filepath.Join(root, "launch-actions")
			}
			err = walkJSONEntries(home, root, false, func(name, path string) error {
				data, ok, err := fs.ReadRegularFileIfExists(home, path)
				if err != nil || !ok {
					return errors.Join(err, errors.New(config.Text("retirement.home")))
				}
				record := retirementRecord{Namespace: entry.Name}
				if tree == "sessions" {
					var value ExecutionContext
					if json.Unmarshal(data, &value) != nil || !api.ValidIdentity(value.ExecutionID) || !api.ValidIdentity(value.ProjectID) || !api.ValidIdentity(value.ClientID) || executionContextPath(home, value.ServerURL, value.ProjectID, value.ExecutionID) != path || slices.ContainsFunc(value.Tasks, func(id string) bool { return !api.ValidIdentity(id) }) {
						return fmt.Errorf("%s/%s: %s", tree, name, config.Text("retirement.home"))
					}
					record.Kind, record.ProjectID, record.ExecutionID, record.Tasks = "session", value.ProjectID, value.ExecutionID, value.Tasks
				} else {
					var value LocalAction
					if json.Unmarshal(data, &value) != nil || value.Schema != 1 || value.Kind == "" || !api.ValidIdentity(value.ExecutionID) {
						return fmt.Errorf("%s/%s: %s", tree, name, config.Text("remote.launch_receipt_damaged"))
					}
					if value.Kind != "orchestrate" {
						return nil
					}
					record.Kind, record.ExecutionID, record.Phase = "launch", value.ExecutionID, value.Phase
				}
				report.Records = append(report.Records, record)
				return nil
			})
			if err != nil {
				return report, err
			}
		}
	}
	credentials, err := Credentials(home)
	if err != nil {
		return report, err
	}
	for _, c := range credentials {
		if c.ResourceKind != "group" {
			continue
		}
		if !api.ValidIdentity(c.ExecutionID) || !api.ValidIdentity(c.ProjectID) || !api.ValidIdentity(c.TaskID) {
			return report, errors.New(config.Text("retirement.home"))
		}
		report.Records = append(report.Records, retirementRecord{Kind: "group_credential", Namespace: projectNamespace(c.ServerURL, c.ProjectID), ExecutionID: c.ExecutionID, ProjectID: c.ProjectID, Tasks: []string{c.TaskID}})
	}
	slices.SortFunc(report.Records, func(a, b retirementRecord) int {
		return strings.Compare(a.Namespace+"/"+a.ExecutionID+"/"+a.Kind, b.Namespace+"/"+b.ExecutionID+"/"+b.Kind)
	})
	return report, nil
}

func newHostRetirementCommand() *cobra.Command {
	return &cobra.Command{Use: "retirement", Args: command.Args(0, 0), RunE: func(*cobra.Command, []string) error {
		home, err := Home()
		if err != nil {
			return fail(err)
		}
		report, err := inspectHostRetirement(home, "")
		if err != nil {
			return fail(err)
		}
		return command.Exit(command.Object(report))
	}}
}
