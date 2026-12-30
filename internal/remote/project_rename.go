package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/statemachine/clientprojectchange"
	"github.com/dualface/kander/v2/internal/statemachine/clientrename"
)

const (
	renameProtocolVersion      = 18
	codeProjectLocalSyncFailed = "project_local_sync_failed"
)

type renameResult struct {
	ProjectID            string   `json:"project_id"`
	OldName              string   `json:"old_name"`
	NewName              string   `json:"new_name"`
	ServerURL            string   `json:"server_url"`
	Unchanged            bool     `json:"unchanged"`
	LocalSynced          bool     `json:"local_synced"`
	UpdatedFiles         []string `json:"updated_files,omitempty"`
	SkippedDirs          []string `json:"skipped_directories,omitempty"`
	currentConfigChanged bool
}

func newProjectRenameCommand() *cobra.Command {
	var target projectTarget
	var syncMode, yes bool
	c := command.RequireProject(&cobra.Command{
		Use: "rename <new-name>",
		Args: func(c *cobra.Command, args []string) error {
			if syncMode {
				if err := command.Exclusive(c, "sync", "project", "server"); err != nil {
					return err
				}
				if len(args) > 0 {
					return command.Usage("project.rename_sync_no_name")
				}
				return nil
			}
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
		if syncMode {
			return runProjectRenameSync(yes)
		}
		target.serverGiven, target.projectGiven = c.Flags().Changed("server"), c.Flags().Changed("project")
		return runProjectRename(target, args[0], yes)
	}
	c.Flags().StringVar(&target.server, "server", "", "")
	c.Flags().StringVar(&target.project, "project", "", "")
	c.Flags().BoolVar(&syncMode, "sync", false, "")
	c.Flags().BoolVar(&yes, "yes", false, "")
	return c
}

func runProjectRenameSync(yes bool) error {
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	if err := RequireBinding(cfg); err != nil {
		return fail(err)
	}
	dir, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	home, err := Home()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := commandContext()
	defer cancel()
	result, err := executeProjectRenameSync(ctx, home, cfg, dir, yes)
	if err != nil {
		return fail(unreachableWithSources(err, cfg, dir))
	}
	return result.reportSync()
}

func executeProjectRenameSync(ctx context.Context, home string, cfg *config.Config, dir string, yes bool) (renameResult, error) {
	if !api.ValidProjectID(cfg.Project.ID) {
		return renameResult{}, command.Coded(CodeProjectIDRequired, errors.New(config.Text("project.rename_sync_id_required", cfg.Project.Name)))
	}
	serverURL := config.ServerURL(cfg)
	lookup := LookupProjectByIDReadOnly(ctx, home, serverURL, cfg.Project.ID)
	guard := NewProjectChangeGuard()
	if err := guard.Inspect(clientprojectchange.ModeLocalSync, cfg.Project.ID, lookup); err != nil {
		if lookup.Status == ProjectLookupNotFound {
			return renameResult{}, projectIDMissingError(cfg, err)
		}
		return renameResult{}, err
	}
	info := lookup.Project
	known := KnownProjectBinding{
		ServerURL:   serverURL,
		ProjectID:   cfg.Project.ID,
		ProjectName: cfg.Project.Name,
	}
	if err := guard.VerifySameServer(known, info, lookup.ServerURL, true, false); err != nil {
		return renameResult{}, err
	}
	local, err := collectRenameTargetsWith(home, serverURL, dir, info.ID, cfg.Project.Name, info.Name, true)
	if err != nil {
		return renameResult{}, err
	}
	result := renameResult{
		ProjectID:            info.ID,
		OldName:              cfg.Project.Name,
		NewName:              info.Name,
		ServerURL:            serverURL,
		SkippedDirs:          local.skipped,
		currentConfigChanged: cfg.Project.Name != info.Name,
	}
	if len(local.stale) == 0 {
		if !guard.MarkUnchanged(true) {
			return result, command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.rename_sync_unchanged_refused")))
		}
		result.Unchanged = true
		return result, nil
	}
	previewOld := local.previewOldName(cfg.Project.Name, info.Name)
	result.OldName = previewOld
	if err := guard.Authorize(ctx, ProjectChangePrompt{
		Yes:              yes,
		NeedsYesText:     config.Text("project.rename_sync_needs_yes"),
		PreviewCode:      "project_rename",
		PreviewText:      config.Text("project.rename_sync_preview", previewOld, info.Name, info.ID, serverURL, strings.Join(local.stale, "\n")),
		ConfirmText:      config.Text("project.rename_local_confirm"),
		EmitPreviewOnYes: true,
	}); err != nil {
		return result, err
	}
	writeCtx := ctx
	if !yes && !cancelled(ctx) {
		var cancel context.CancelFunc
		writeCtx, cancel = servicectl.FreshTimeoutContext(ctx, 2*time.Minute)
		defer cancel()
	}
	var driftedServerName string
	recheck := func(checkCtx context.Context) (bool, bool, error) {
		again := LookupProjectByIDReadOnly(checkCtx, home, serverURL, info.ID)
		if again.Status != ProjectLookupReadable {
			if again.Status == ProjectLookupNotFound {
				return false, false, projectIDMissingError(cfg, again.Err)
			}
			return false, false, again.Err
		}
		if again.Project.ID != info.ID || again.Project.Name != info.Name {
			driftedServerName = again.Project.Name
			return false, true, nil
		}
		baselineOK, err := local.baselineMatches(home, serverURL, info.ID)
		if err != nil {
			return true, false, err
		}
		return true, baselineOK, nil
	}
	outcome, err := guard.ExecuteLocalWrites(writeCtx, recheck, local.syncTargets(home, serverURL, info.ID, info.Name))
	if err != nil {
		if code, _ := command.Describe(err); code == CodeProjectChangeDrifted {
			if driftedServerName != "" {
				return result, command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("project.rename_sync_server_drifted", info.ID, info.Name, driftedServerName)))
			}
			return result, command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("project.rename_sync_local_drifted")))
		}
		if len(outcome.Failed) > 0 {
			return result, formatRenameSyncFailure(info, local.currentRoot, outcome)
		}
		return result, err
	}
	result.LocalSynced = len(outcome.Succeeded) > 0
	result.UpdatedFiles = outcome.Succeeded
	return result, nil
}

func formatRenameSyncFailure(info api.Project, root string, outcome LocalSyncOutcome) error {
	failed := make([]string, 0, len(outcome.Failed))
	for _, f := range outcome.Failed {
		failed = append(failed, fmt.Sprintf("%s: %v", f.Label, f.Err))
	}
	if len(outcome.Succeeded) > 0 {
		return command.Coded(CodeProjectLocalSyncFailed, errors.New(config.Text(
			"project.rename_sync_partial_failed",
			info.Name,
			info.ID,
			strings.Join(outcome.Succeeded, "\n"),
			strings.Join(failed, "\n"),
			root,
		)))
	}
	return command.Coded(CodeProjectLocalSyncFailed, errors.New(config.Text(
		"project.rename_sync_failed",
		info.Name,
		info.ID,
		strings.Join(failed, "\n"),
		root,
	)))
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
	path, root, oldName string
	overlay, baseline   map[string]any
}

type hostProjectEntrySnapshot struct {
	serverURL string
	projectID string
	project   string
	root      string
}

type hostImportEntrySnapshot struct {
	boardPath string
	serverURL string
	projectID string
	project   string
}

type hostScanEntrySnapshot struct {
	serverURL string
	projectID string
	project   string
}

type hostProjectSnapshot struct {
	projects  []hostProjectEntrySnapshot
	v1Imports []hostImportEntrySnapshot
	scans     []hostScanEntrySnapshot
}

func captureHostProjectSnapshot(record HostRecord, serverURL, projectID string) hostProjectSnapshot {
	var snap hostProjectSnapshot
	for _, p := range record.Projects {
		if sameServer(p.ServerURL, serverURL) && p.EffectiveProjectID() == projectID {
			snap.projects = append(snap.projects, hostProjectEntrySnapshot{
				serverURL: p.ServerURL,
				projectID: p.EffectiveProjectID(),
				project:   p.Project,
				root:      p.Root,
			})
		}
	}
	for _, p := range record.V1Imports {
		if p.Status == V1ImportStatusImported && p.ServerURL != "" && sameServer(p.ServerURL, serverURL) && p.ProjectID != "" && p.ProjectID == projectID {
			snap.v1Imports = append(snap.v1Imports, hostImportEntrySnapshot{
				boardPath: p.BoardPath,
				serverURL: p.ServerURL,
				projectID: p.ProjectID,
				project:   p.Project,
			})
		}
	}
	if record.Scan != nil {
		for _, p := range record.Scan.Projects {
			if sameServer(p.ServerURL, serverURL) && p.EffectiveProjectID() == projectID {
				snap.scans = append(snap.scans, hostScanEntrySnapshot{
					serverURL: p.ServerURL,
					projectID: p.EffectiveProjectID(),
					project:   p.Project,
				})
			}
		}
	}
	return snap
}

type renameTargets struct {
	overlays     []renameTarget
	hosted       bool
	hostStale    bool
	hostSnapshot hostProjectSnapshot
	root         string
	currentRoot  string
	stale        []string
	skipped      []string
}

func collectRenameTargets(home, serverURL, dir, projectID, oldName, newName string) (renameTargets, error) {
	return collectRenameTargetsWith(home, serverURL, dir, projectID, oldName, newName, false)
}

func collectRenameTargetsWith(home, serverURL, dir, projectID, oldName, newName string, strictID bool) (renameTargets, error) {
	var out renameTargets
	out.root = ProjectDir(dir)
	out.currentRoot = out.root
	current, err := newRenameTarget(dir, serverURL, projectID, oldName, newName, strictID)
	if err != nil {
		return out, err
	}
	out.add(current)
	record, err := ReadHostRecord(home)
	if err != nil {
		return out, err
	}
	out.hostSnapshot = captureHostProjectSnapshot(record, serverURL, projectID)
	for _, registration := range record.Projects {
		if !sameServer(registration.ServerURL, serverURL) || registration.EffectiveProjectID() != projectID {
			continue
		}
		out.hosted, out.root = true, registration.Root
		info, err := os.Stat(registration.Root)
		if err != nil {
			remark("project_rename_directory_skipped", config.Text("project.rename_directory_skipped", registration.Root, err.Error(), newName))
			out.skipped = append(out.skipped, registration.Root)
			continue
		}
		if !info.IsDir() {
			remark("project_rename_directory_skipped", config.Text("project.rename_directory_skipped", registration.Root, "not a directory", newName))
			out.skipped = append(out.skipped, registration.Root)
			continue
		}
		if sameDirectory(registration.Root, out.currentRoot) {
			continue
		}
		registered, err := newRenameTarget(registration.Root, serverURL, projectID, oldName, newName, strictID)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
				remark("project_rename_directory_skipped", config.Text("project.rename_directory_skipped", registration.Root, err.Error(), newName))
				out.skipped = append(out.skipped, registration.Root)
				continue
			}
			return out, err
		}
		out.add(registered)
	}
	for _, target := range out.overlays {
		if target.overlay != nil {
			out.stale = append(out.stale, target.path)
		}
	}
	if record.renameProject(serverURL, projectID, newName, time.Time{}) {
		out.hostStale = true
		out.stale = append(out.stale, filepath.Join(home, HostRecordName))
	}
	return out, nil
}

func newRenameTarget(dir, serverURL, projectID, oldName, newName string, strictID bool) (*renameTarget, error) {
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
	if !sameServer(config.ServerURL(cfg), serverURL) {
		return nil, nil
	}
	if strictID {
		if cfg.Project.ID != projectID {
			return nil, nil
		}
	} else if cfg.Project.ID != projectID && (cfg.Project.ID != "" || cfg.Project.Name != oldName) {
		return nil, nil
	}
	target := &renameTarget{path: location.Path, root: location.ProjectRoot, oldName: cfg.Project.Name, baseline: baseline}
	if cfg.Project.Name != newName || cfg.Project.ID != projectID {
		target.overlay = config.CloneOverlay(baseline)
		config.OverlaySet(target.overlay, newName, "project", "name")
		config.OverlaySet(target.overlay, projectID, "project", "id")
	}
	return target, nil
}

func (t renameTargets) previewOldName(currentName, newName string) string {
	if currentName != "" && currentName != newName {
		return currentName
	}
	for _, target := range t.overlays {
		if target.overlay != nil && target.oldName != "" && target.oldName != newName {
			return target.oldName
		}
	}
	for _, p := range t.hostSnapshot.projects {
		if p.project != "" && p.project != newName {
			return p.project
		}
	}
	for _, p := range t.hostSnapshot.v1Imports {
		if p.project != "" && p.project != newName {
			return p.project
		}
	}
	for _, p := range t.hostSnapshot.scans {
		if p.project != "" && p.project != newName {
			return p.project
		}
	}
	return currentName
}

func (t renameTargets) baselineMatches(home, serverURL, projectID string) (bool, error) {
	for _, target := range t.overlays {
		if target.overlay == nil {
			continue
		}
		current, err := config.ReadOverlayFile(target.path)
		if err != nil {
			return false, err
		}
		if !reflect.DeepEqual(current, target.baseline) {
			return false, nil
		}
	}
	if t.hostStale {
		record, err := ReadHostRecord(home)
		if err != nil {
			return false, err
		}
		if !reflect.DeepEqual(captureHostProjectSnapshot(record, serverURL, projectID), t.hostSnapshot) {
			return false, nil
		}
	}
	return true, nil
}

func (t renameTargets) syncTargets(home, serverURL, projectID, newName string) []LocalSyncTarget {
	var targets []LocalSyncTarget
	for _, item := range t.overlays {
		if item.overlay == nil {
			continue
		}
		target := item
		targets = append(targets, LocalSyncTarget{
			Label: target.path,
			Write: func() error {
				_, err := config.SaveOverlayIfUnchanged(target.path, target.overlay, target.baseline)
				return err
			},
		})
	}
	if t.hostStale {
		hostPath := filepath.Join(home, HostRecordName)
		targets = append(targets, LocalSyncTarget{
			Label: hostPath,
			Write: func() error {
				_, err := UpdateProjectName(home, serverURL, projectID, newName)
				return err
			},
		})
	}
	return targets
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
	if t.hosted || t.hostStale {
		if _, err := UpdateProjectName(home, serverURL, projectID, newName); err != nil {
			failures = append(failures, config.Text("project.rename_local_failure", filepath.Join(home, HostRecordName), err.Error(), newName, t.root))
		}
	}
	if len(failures) > 0 {
		return false, command.Coded(codeProjectLocalSyncFailed, errors.New(config.Text("project.rename_local_failed", newName, strings.Join(failures, "\n"))))
	}
	return len(t.overlays) > 0 || t.hosted || t.hostStale, nil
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

func (r renameResult) reportSync() error {
	if !r.Unchanged && r.currentConfigChanged && r.OldName != r.NewName {
		remark("project_rename_followup", config.Text("project.rename_followup", r.NewName, r.OldName))
	}
	if command.JSON() {
		return emitResult(r)
	}
	switch {
	case r.Unchanged:
		fmt.Fprintln(stdout, config.Text("project.rename_sync_unchanged", r.NewName, r.ProjectID))
	case r.currentConfigChanged && r.OldName != r.NewName:
		fmt.Fprintln(stdout, config.Text("project.rename_synced", r.OldName, r.NewName, r.ProjectID))
		fmt.Fprintln(stdout, config.Text("project.rename_local_synced"))
	default:
		fmt.Fprintln(stdout, config.Text("project.rename_synced_records", r.NewName, r.ProjectID))
		fmt.Fprintln(stdout, config.Text("project.rename_local_synced"))
	}
	return nil
}
