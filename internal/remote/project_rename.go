package remote

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientrename"
)

const (
	renameProtocolVersion      = 18
	codeProjectLocalSyncFailed = "project_local_sync_failed"
)

type renameResult struct {
	ProjectID   string `json:"project_id"`
	OldName     string `json:"old_name"`
	NewName     string `json:"new_name"`
	ServerURL   string `json:"server_url"`
	Unchanged   bool   `json:"unchanged"`
	LocalSynced bool   `json:"local_synced"`
}

func newProjectRenameCommand() *cobra.Command {
	var target projectTarget
	var yes bool
	c := command.RequireProject(&cobra.Command{
		Use: "rename <new-name>",
		Args: func(c *cobra.Command, args []string) error {
			if err := command.Args(1, 1)(c, args); err != nil {
				return err
			}
			if !api.ValidProjectName(args[0]) {
				return command.Usage("project.invalid_name", command.Escape(args[0]))
			}
			return nil
		},
	}, "project")
	c.RunE = func(_ *cobra.Command, args []string) error {
		target.serverGiven, target.projectGiven = c.Flags().Changed("server"), c.Flags().Changed("project")
		return runProjectRename(target, args[0], yes)
	}
	c.Flags().StringVar(&target.server, "server", "", "")
	c.Flags().StringVar(&target.project, "project", "", "")
	c.Flags().BoolVar(&yes, "yes", false, "")
	return c
}

func runProjectRename(target projectTarget, newName string, yes bool) error {
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	if err := target.apply(cfg); err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	p, err := openProjectClient(cfg, dir)
	if err != nil {
		return fail(err)
	}
	defer func() { p.release() }()
	protocol := renameProtocol{state: clientrename.Initial(clientrename.Params{})}
	result, err := protocol.run(p, cfg, dir, newName, yes)
	if err != nil {
		return fail(unreachableWithSources(err, cfg, dir))
	}
	return result.report()
}

type renameProtocol struct{ state clientrename.State }

func (r *renameProtocol) advance(event clientrename.Event) bool {
	next, ok := clientrename.Step(r.state, event, clientrename.Params{})
	if ok {
		r.state = next
	}
	return ok
}

func (r *renameProtocol) run(p *projectClient, cfg *config.Config, dir, newName string, yes bool) (renameResult, error) {
	info, err := p.renameSubject(cfg, newName)
	if err != nil {
		return renameResult{}, err
	}
	if !r.advance(clientrename.Inspect{Compatible: p.Protocol() >= renameProtocolVersion, Exists: info.ID != ""}) {
		return renameResult{}, errors.New(config.Text("project.rename_unsupported", p.serverURL))
	}
	result := renameResult{ProjectID: info.ID, OldName: cfg.Project.Name, NewName: newName, ServerURL: p.serverURL}
	local, err := collectRenameTargets(p.home, p.serverURL, dir, info.ID, cfg.Project.Name, newName)
	if err != nil {
		return result, err
	}
	if r.advance(clientrename.Unchanged{SameName: info.Name == newName}) {
		result.Unchanged = true
		if err := local.confirm(p, info, newName, yes); err != nil {
			return result, err
		}
	} else if err := r.change(p, info, newName, yes); err != nil {
		return result, err
	}
	synced, err := local.sync(p.home, p.serverURL, info.ID, newName)
	if !r.advance(clientrename.SyncLocal{LocalReady: err == nil}) {
		return result, err
	}
	result.LocalSynced = synced
	return result, nil
}

func (r *renameProtocol) change(p *projectClient, info api.Project, newName string, yes bool) error {
	if err := confirmProjectAction(
		p.ctx,
		ProjectChangePrompt{
			Yes:              yes,
			NeedsYesText:     config.Text("project.rename_needs_yes"),
			PreviewCode:      "project_rename",
			PreviewText:      config.Text("project.rename_preview", info.Name, newName, info.ID, p.serverURL),
			ConfirmText:      config.Text("project.rename_confirm"),
			EmitPreviewOnYes: true,
		},
		func(yes, interactive bool) bool {
			return r.advance(clientrename.Prompt{Yes: yes, Interactive: interactive})
		},
		func(confirmed, notCancelled bool) bool {
			return r.advance(clientrename.CompareSwap{Confirmed: confirmed, NameValid: api.ValidProjectName(newName), NotCancelled: notCancelled})
		},
	); err != nil {
		return err
	}
	if err := p.identify(); err != nil {
		return err
	}
	if !yes {
		p.renewBudget()
	}
	if err := recordRename(p.home, ProjectRename{ServerURL: p.serverURL, ProjectID: info.ID, OldName: info.Name, NewName: newName}); err != nil {
		return err
	}
	_, err := p.Project(info.ID).Rename(p.ctx, client.NewKey(), api.ProjectRename{ExpectedName: info.Name, NewName: newName})
	if !r.advance(clientrename.Committed{Accepted: err == nil}) {
		return err
	}
	return nil
}

func (p *projectClient) renameSubject(cfg *config.Config, newName string) (api.Project, error) {
	info, err := p.boundProject(cfg)
	if err == nil && info.Name != cfg.Project.Name && info.Name != newName {
		return api.Project{}, projectRenamedError(cfg.Project.Name, info)
	}
	if !api.IsCode(err, api.CodeNotFound) || cfg.Project.ID != "" {
		return info, err
	}
	record, readErr := ReadHostRecord(p.home)
	if readErr != nil {
		return api.Project{}, readErr
	}
	var ids []string
	for _, r := range record.Renames {
		if sameServer(r.ServerURL, p.serverURL) && r.OldName == cfg.Project.Name && r.NewName == newName {
			ids = append(ids, r.ProjectID)
		}
	}
	for _, r := range record.Projects {
		if sameServer(r.ServerURL, p.serverURL) && r.Project == cfg.Project.Name {
			ids = append(ids, r.EffectiveProjectID())
		}
	}
	for _, id := range append(ids, api.ProjectID(cfg.Project.Name)) {
		renamed, _, idErr := fetchProjectByID(p.ctx, p.Client, id, false)
		if idErr == nil && renamed.Name == newName {
			return renamed, nil
		}
	}
	return api.Project{}, err
}

type renameTarget struct {
	path, root        string
	overlay, baseline map[string]any
}

type renameTargets struct {
	overlays []renameTarget
	hosted   bool
	root     string
	stale    []string
}

func collectRenameTargets(home, serverURL, dir, projectID, oldName, newName string) (renameTargets, error) {
	var out renameTargets
	out.root = ProjectDir(dir)
	current, err := newRenameTarget(dir, serverURL, projectID, oldName, newName)
	if err != nil {
		return out, err
	}
	out.add(current)
	record, err := ReadHostRecord(home)
	if err != nil {
		return out, err
	}
	for _, registration := range record.Projects {
		if !sameServer(registration.ServerURL, serverURL) || registration.EffectiveProjectID() != projectID {
			continue
		}
		out.hosted, out.root = true, registration.Root
		if _, err := os.Stat(registration.Root); err != nil {
			remark("project_rename_directory_skipped", config.Text("project.rename_directory_skipped", registration.Root, err.Error(), newName))
			continue
		}
		registered, err := newRenameTarget(registration.Root, serverURL, projectID, oldName, newName)
		if err != nil {
			return out, err
		}
		out.add(registered)
	}
	for _, target := range out.overlays {
		if target.overlay != nil {
			out.stale = append(out.stale, target.path)
		}
	}
	if out.hosted && record.renameProject(serverURL, projectID, newName) {
		out.stale = append(out.stale, filepath.Join(home, HostRecordName))
	}
	return out, nil
}

func newRenameTarget(dir, serverURL, projectID, oldName, newName string) (*renameTarget, error) {
	location, err := config.ResolveOverlayLocation(dir)
	if err != nil {
		return nil, err
	}
	baseline, err := config.ReadOverlayFile(location.Path)
	if err != nil {
		return nil, err
	}
	raw, err := config.LoadScopeDocument(false)
	if err != nil {
		return nil, err
	}
	cfg, err := config.MergeOverlayOnRaw(raw, baseline)
	if err != nil {
		return nil, err
	}
	if !sameServer(config.ServerURL(cfg), serverURL) || cfg.Project.ID != projectID && (cfg.Project.ID != "" || cfg.Project.Name != oldName) {
		return nil, nil
	}
	target := &renameTarget{path: location.Path, root: location.ProjectRoot, baseline: baseline}
	if cfg.Project.Name != newName || cfg.Project.ID != projectID {
		target.overlay = config.CloneOverlay(baseline)
		config.OverlaySet(target.overlay, newName, "project", "name")
		config.OverlaySet(target.overlay, projectID, "project", "id")
	}
	return target, nil
}

func (t *renameTargets) add(target *renameTarget) {
	if target == nil || slices.ContainsFunc(t.overlays, func(known renameTarget) bool { return sameDirectory(known.root, target.root) }) {
		return
	}
	t.overlays = append(t.overlays, *target)
}

func sameDirectory(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	left, leftErr := os.Stat(a)
	right, rightErr := os.Stat(b)
	return leftErr == nil && rightErr == nil && os.SameFile(left, right)
}

func (t renameTargets) confirm(p *projectClient, info api.Project, newName string, yes bool) error {
	if len(t.stale) == 0 {
		return nil
	}
	return confirmProjectAction(
		p.ctx,
		ProjectChangePrompt{
			Yes:          yes,
			NeedsYesText: config.Text("project.rename_needs_yes"),
			PreviewCode:  "project_rename",
			PreviewText:  config.Text("project.rename_local_preview", newName, info.ID, strings.Join(t.stale, "\n")),
			ConfirmText:  config.Text("project.rename_local_confirm"),
		},
		permitLocalPrompt,
		confirmLocalPrompt,
	)
}

func (t renameTargets) sync(home, serverURL, projectID, newName string) (bool, error) {
	var failures []string
	for _, target := range t.overlays {
		if target.overlay == nil {
			continue
		}
		if _, err := config.SaveOverlayIfUnchanged(target.path, target.overlay, target.baseline); err != nil {
			failures = append(failures, config.Text("project.rename_local_failure", target.path, err.Error(), newName, target.root))
		}
	}
	if t.hosted {
		if _, err := UpdateProjectName(home, serverURL, projectID, newName); err != nil {
			failures = append(failures, config.Text("project.rename_local_failure", filepath.Join(home, HostRecordName), err.Error(), newName, t.root))
		}
	}
	if len(failures) > 0 {
		return false, command.Coded(codeProjectLocalSyncFailed, errors.New(config.Text("project.rename_local_failed", newName, strings.Join(failures, "\n"))))
	}
	return len(t.overlays) > 0 || t.hosted, nil
}

func (r renameResult) report() error {
	if !r.Unchanged {
		remark("project_rename_followup", config.Text("project.rename_followup", r.NewName, r.OldName))
	}
	id := "project.renamed"
	if r.Unchanged {
		id = "project.rename_unchanged"
	}
	if command.JSON() {
		return emitResult(r)
	}
	fmt.Fprintln(stdout, config.Text(id, r.OldName, r.NewName, r.ProjectID))
	if r.LocalSynced {
		fmt.Fprintln(stdout, config.Text("project.rename_local_synced"))
	}
	return nil
}
