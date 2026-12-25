package migrate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

type ProjectImportResult struct {
	Root             string
	ProjectName      string
	Binding          string
	Tasks            int
	Existing         bool
	Skipped          bool
	SkippedConflicts []string
	RulesWritten     []string
	PolicyWritten    bool
	Remarks          []string
	HadInitWarning   bool
	Err              error
}

func runProjectStep(ctx context.Context, ui install.WizardUI, opts RunOptions, out, errOut io.Writer) ([]ProjectImportResult, error) {
	var results []ProjectImportResult
	importedRoots := map[string]bool{}
	boundOverlays := map[string]string{}
	if opts.FromDir != "" {
		cand, ok, err := InspectExplicitProjectDir(ctx, opts.FromDir)
		if err != nil {
			return results, errors.New(config.Text("migrate.manual_path_not_v1", opts.FromDir, err.Error()))
		}
		if !ok {
			return results, errors.New(config.Text("migrate.manual_path_not_v1", opts.FromDir, "kanban/"))
		}
		res, err := migrateOneProject(ctx, ui, cand, opts, boundOverlays, false, out, errOut)
		if err != nil {
			return results, err
		}
		results = append(results, res)
		return results, nil
	}
	if opts.ScanDir != "" {
		if _, err := expandDir(opts.ScanDir); err != nil {
			return results, errors.New(config.Text("migrate.scan_dir_invalid"))
		}
		if err := scanAndMigrate(ctx, ui, opts.ScanDir, opts, importedRoots, boundOverlays, &results, out, errOut); err != nil {
			return results, err
		}
		return results, nil
	}
	cwd := opts.CWD
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	for {
		var options []install.WizardOption
		var cwdCand Candidate
		hasCWDCand := false
		if cwd != "" {
			if cand, ok, err := InspectAutoCWDProjectDir(ctx, cwd); err == nil && ok && !cand.AlreadyBound && !importedRoots[cand.Root] {
				cwdCand = cand
				hasCWDCand = true
				options = append(options, install.WizardOption{
					Label: config.Text("migrate.projects_action_import_cwd", cand.Root),
					Value: "cwd",
				})
			}
		}
		options = append(options,
			install.WizardOption{Label: config.Text("migrate.projects_action_scan"), Value: "scan"},
			install.WizardOption{Label: config.Text("migrate.projects_action_manual"), Value: "manual"},
			install.WizardOption{Label: config.Text("migrate.projects_action_done"), Value: "done"},
		)
		defVal := "done"
		if hasCWDCand {
			defVal = "cwd"
		} else if len(results) == 0 {
			defVal = "scan"
		}
		action, err := ui.Select(
			config.Text("migrate.step_projects_title"),
			config.Text("migrate.projects_intro"),
			options,
			defVal,
		)
		if err != nil {
			return results, err
		}
		switch action {
		case "done":
			return results, nil
		case "cwd":
			res, err := migrateOneProject(ctx, ui, cwdCand, opts, boundOverlays, true, out, errOut)
			if err != nil {
				return results, err
			}
			results = append(results, res)
			if res.Err == nil && !res.Skipped {
				importedRoots[cwdCand.Root] = true
			}
		case "scan":
			dir, err := ui.Input(
				config.Text("migrate.scan_dir_title"),
				config.Text("migrate.scan_dir_desc"),
				filepath.Dir(cwd),
				func(v string) error {
					if _, derr := expandDir(v); derr != nil {
						return errors.New(config.Text("migrate.scan_dir_invalid"))
					}
					return nil
				},
			)
			if err != nil {
				return results, err
			}
			if err := scanAndMigrate(ctx, ui, dir, opts, importedRoots, boundOverlays, &results, out, errOut); err != nil {
				return results, err
			}
		case "manual":
			dir, err := ui.Input(
				config.Text("migrate.manual_path_title"),
				config.Text("migrate.manual_path_desc"),
				"",
				func(v string) error {
					if _, derr := expandDir(v); derr != nil {
						return errors.New(config.Text("migrate.scan_dir_invalid"))
					}
					return nil
				},
			)
			if err != nil {
				return results, err
			}
			cand, ok, err := InspectExplicitProjectDir(ctx, dir)
			if err != nil || !ok {
				reason := "kanban/"
				if err != nil {
					reason = err.Error()
				}
				fmt.Fprintln(errOut, config.Text("migrate.manual_path_not_v1", dir, reason))
				continue
			}
			res, err := migrateOneProject(ctx, ui, cand, opts, boundOverlays, false, out, errOut)
			if err != nil {
				return results, err
			}
			results = append(results, res)
			if res.Err == nil && !res.Skipped {
				importedRoots[cand.Root] = true
			}
		}
	}
}

func scanAndMigrate(
	ctx context.Context,
	ui install.WizardUI,
	parent string,
	opts RunOptions,
	importedRoots map[string]bool,
	boundOverlays map[string]string,
	results *[]ProjectImportResult,
	out, errOut io.Writer,
) error {
	candidates, issues, err := ScanParentDirWithIssues(ctx, parent)
	if err != nil {
		fmt.Fprintln(errOut, config.Text("migrate.scan_dir_invalid"))
		return nil
	}
	for _, issue := range issues {
		retryCmd := "kander migrate --scan " + shellQuote(issue.Path)
		fmt.Fprintln(errOut, config.Text("migrate.scan_dir_read_failed", issue.Path, issue.Err.Error(), retryCmd))
	}
	if len(candidates) == 0 {
		fmt.Fprintln(out, config.Text("migrate.scan_none_found", parent))
		return nil
	}
	byRoot := make(map[string]Candidate, len(candidates))
	var options []install.WizardOption
	var defaults []string
	for _, cand := range candidates {
		byRoot[cand.Root] = cand
		label := candidateLabel(cand)
		options = append(options, install.WizardOption{Label: label, Value: cand.Root})
		if !cand.AlreadyBound && !importedRoots[cand.Root] {
			defaults = append(defaults, cand.Root)
		}
	}
	selected, err := ui.MultiSelect(
		config.Text("migrate.scan_select_title"),
		config.Text("migrate.scan_select_desc"),
		options,
		defaults,
	)
	if err != nil {
		return err
	}
	for _, root := range selected {
		cand, ok := byRoot[root]
		if !ok {
			continue
		}
		res, err := migrateOneProject(ctx, ui, cand, opts, boundOverlays, false, out, errOut)
		if err != nil {
			return err
		}
		*results = append(*results, res)
		if res.Err == nil && !res.Skipped {
			importedRoots[cand.Root] = true
		}
	}
	return nil
}

func candidateLabel(cand Candidate) string {
	switch {
	case cand.AlreadyBound:
		return config.Text("migrate.scan_candidate_bound", cand.Root, cand.BoundProject)
	case cand.HasLegacyInstall:
		return config.Text("migrate.scan_candidate_legacy", cand.Root)
	default:
		return config.Text("migrate.scan_candidate_unbound", cand.Root)
	}
}

func migrateOneProject(
	ctx context.Context,
	ui install.WizardUI,
	cand Candidate,
	opts RunOptions,
	boundOverlays map[string]string,
	isCWD bool,
	out, errOut io.Writer,
) (ProjectImportResult, error) {
	result := ProjectImportResult{Root: cand.Root}

	overlayLoc, overlayErr := config.ResolveOverlayLocation(cand.Root)
	if overlayErr == nil && overlayLoc.Path != "" {
		overlayKey := normalizePathKey(overlayLoc.Path)
		overlayOwnerDir := filepath.Dir(overlayLoc.Path)
		if prevProject, taken := boundOverlays[overlayKey]; taken {
			msg := config.Text("migrate.shared_overlay_conflict", cand.Root, overlayLoc.Path, prevProject)
			fmt.Fprintln(errOut, msg)
			result.Err = errors.New(msg)
			return result, nil
		}
		if !sameDir(overlayOwnerDir, cand.Root) {
			enclosing := boundProjectName(overlayOwnerDir)
			if enclosing == "" {
				enclosing = overlayOwnerDir
			}
			msg := config.Text("migrate.shared_overlay_conflict", cand.Root, overlayLoc.Path, enclosing)
			fmt.Fprintln(errOut, msg)
			result.Err = errors.New(msg)
			return result, nil
		}
	}

	var name string
	var explicitLocal bool
	var gitRemote string
	policyMode := remote.InitPolicyAuto
	confirmedAuto := false
	tentativeName := false

	if isCWD {
		if decision, derr := InspectAuto(ctx, AutoInspectOptions{Dir: cand.Root}); derr == nil && decision.Status == AutoImportNeeded && decision.Plan != nil {
			choice, serr := ui.Select(
				config.Text("migrate.cwd_confirm_title", decision.Plan.ProjectName),
				decision.Plan.Summary,
				[]install.WizardOption{
					{Label: config.Text("migrate.cwd_confirm_import"), Value: "import"},
					{Label: config.Text("migrate.cwd_confirm_customize"), Value: "customize"},
					{Label: config.Text("migrate.cwd_confirm_skip"), Value: "skip"},
				},
				"import",
			)
			if serr != nil {
				return result, serr
			}
			switch choice {
			case "skip":
				result.Skipped = true
				return result, nil
			case "import":
				confirmedAuto = true
				name = decision.Plan.ProjectName
				result.ProjectName = name
				gitRemote = decision.Plan.GitRemote
				explicitLocal = decision.Plan.ExplicitLocal
				tentativeName = decision.Plan.ProjectNameTentative
				policyMode = remote.InitPolicyAuto
			}
		}
	}

	if !confirmedAuto {
		var err error
		name, err = ui.Input(
			config.Text("migrate.project_name_title", cand.Root),
			config.Text("migrate.project_name_desc"),
			cand.SuggestedName,
			func(v string) error {
				if !api.ValidProjectName(strings.TrimSpace(v)) {
					return errors.New(config.Text("migrate.project_name_invalid"))
				}
				return nil
			},
		)
		if err != nil {
			return result, err
		}
		name = strings.TrimSpace(name)
		result.ProjectName = name

		if cand.SafeOrigin {
			mode, err := ui.Select(
				config.Text("migrate.binding_mode_title", name),
				"",
				[]install.WizardOption{
					{Label: config.Text("migrate.binding_mode_origin", cand.RemoteURL), Value: "origin"},
					{Label: config.Text("migrate.binding_mode_local"), Value: "local"},
				},
				"origin",
			)
			if err != nil {
				return result, err
			}
			if mode == "local" {
				if hasV1ActiveCards(cand.BoardDir) {
					resolve, rerr := ui.Select(
						config.Text("migrate.local_working_conflict_title", name),
						config.Text("migrate.local_working_conflict_body", cand.RemoteURL),
						[]install.WizardOption{
							{Label: config.Text("migrate.binding_mode_origin", cand.RemoteURL), Value: "origin"},
							{Label: config.Text("migrate.local_working_skip"), Value: "skip"},
						},
						"origin",
					)
					if rerr != nil {
						return result, rerr
					}
					if resolve == "skip" {
						result.Skipped = true
						return result, nil
					}
					gitRemote = cand.RemoteURL
				} else {
					explicitLocal = true
				}
			} else {
				gitRemote = cand.RemoteURL
			}
		} else if cand.UnsafeOrigin {
			if hasV1ActiveCards(cand.BoardDir) {
				fmt.Fprintln(errOut, config.Text("migrate.unsafe_origin_working_blocked", name, cand.Root))
				result.Skipped = true
				return result, nil
			}
			mode, err := ui.Select(
				config.Text("migrate.unsafe_origin_title", name),
				config.Text("migrate.unsafe_origin_body"),
				[]install.WizardOption{
					{Label: config.Text("migrate.binding_mode_local"), Value: "local"},
					{Label: config.Text("migrate.local_working_skip"), Value: "skip"},
				},
				"local",
			)
			if err != nil {
				return result, err
			}
			if mode == "skip" {
				result.Skipped = true
				return result, nil
			}
			explicitLocal = true
		}

		if cand.HasLegacyInstall {
			if err := handleLegacyProjectInstall(ui, cand, out, errOut); err != nil {
				return result, err
			}
		}
		if cand.LegacyTerminalsErr != nil {
			terminalsDir := filepath.Join(cand.Root, config.LegacyProjectInstallDirname, "share", "terminals")
			retryCmd := "kander migrate --from " + shellQuote(candidateFromArg(cand))
			fmt.Fprintln(errOut, config.Text("migrate.legacy_terminals_dir_read_failed", terminalsDir, cand.LegacyTerminalsErr.Error(), retryCmd))
		} else if len(cand.LegacyTerminals) > 0 {
			if err := handleLegacyTerminals(ui, cand.LegacyTerminals, out, errOut); err != nil {
				return result, err
			}
		}

		policyChoice, err := ui.Select(
			config.Text("migrate.policy_init_title", name),
			config.Text("migrate.policy_init_desc"),
			[]install.WizardOption{
				{Label: config.Text("migrate.policy_init_yes"), Value: "auto"},
				{Label: config.Text("migrate.policy_init_skip"), Value: "skip"},
			},
			"auto",
		)
		if err != nil {
			return result, err
		}
		if policyChoice == "skip" {
			policyMode = remote.InitPolicySkip
		}
	}

	targetURL, overlayServerOverride, targetErr := resolveCandidateServerTarget(cand.Root)
	var targetDataDir string
	if targetErr == nil && servicectl.Local(targetURL) {
		var probeErr error
		targetDataDir, probeErr = probeRunningLocalDataDir(ctx, targetURL)
		if probeErr != nil && (opts.RunImport == nil || opts.StartLocalServer != nil) {
			if !overlayServerOverride && !install.CurrentHostInstallPolicy().NoServer {
				listen := resolveLocalServerListen(targetURL, opts.LocalServerListen)
				fmt.Fprintln(out, config.Text("migrate.import_server_starting", listen))
				startOpts := servicectl.StartOptions{
					Listen: listen,
					TTL:    api.DefaultTTL,
					Renew:  api.DefaultRenewInterval,
				}
				var info api.ServerInfo
				var startErr error
				if opts.StartLocalServer != nil {
					info, startErr = opts.StartLocalServer(ctx, startOpts)
				} else {
					info, startErr = defaultStartLocalServer(ctx, startOpts, errOut, opts.ErrTTY)
				}
				if startErr != nil {
					retryCmd := "kander migrate --from " + shellQuote(candidateFromArg(cand))
					fmt.Fprintln(errOut, config.Text("migrate.import_server_start_failed", name, listen, startErr.Error(), retryCmd))
					result.Err = startErr
					return result, nil
				}
				if probedDir, reProbeErr := probeRunningLocalDataDir(ctx, targetURL); reProbeErr == nil {
					targetDataDir = probedDir
					probeErr = nil
				} else if strings.TrimSpace(info.DataDir) != "" && (info.Listen == "" || sameLocalPort(info.Listen, targetURL)) {
					targetDataDir = strings.TrimSpace(info.DataDir)
					probeErr = nil
				} else {
					probeErr = reProbeErr
				}
			}
			if probeErr != nil {
				retryCmd := "kander migrate --from " + shellQuote(candidateFromArg(cand))
				fmt.Fprintln(errOut, config.Text("migrate.import_server_unreachable", name, targetURL, probeErr.Error(), retryCmd))
				result.Err = probeErr
				return result, nil
			}
		}
	}
	if confirmedAuto && tentativeName && !cand.AlreadyBound && targetErr == nil && opts.RunImport == nil {
		resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if cli, cerr := newReadOnlyProbeClient(resolveCtx, targetURL); cerr == nil {
			var localBinding string
			if home, herr := remote.Home(); herr == nil && home != "" {
				if repo, rerr := remote.ResolveRepositoryBinding(resolveCtx, home, cand.Root, false); rerr == nil || errors.Is(rerr, remote.ErrUnsafeOrigin) {
					localBinding = repo.Local
				}
			}
			cardIDs, _ := collectV1BoardCards(cand.BoardDir)
			if resolvedName, matched, nerr := inferAvailableProjectName(resolveCtx, cli, cand, cardIDs, localBinding); nerr == nil {
				name = resolvedName
				result.ProjectName = name
				if matched != nil && matched.Remote != "" {
					if api.IsLocalRemote(matched.Remote) {
						gitRemote = ""
						explicitLocal = true
					} else {
						gitRemote = matched.Remote
						explicitLocal = false
					}
				}
			}
		}
		cancel()
	}

	manualImportCmd := formatManualImportCommand(cand.Root, name, cand.BoardDir, gitRemote, targetDataDir)
	manualInitCmd := formatManualInitCommand(cand.Root, name, explicitLocal)

	if targetErr == nil && opts.RunImport == nil {
		if conflictErr := checkExistingProjectBinding(ctx, targetURL, name, cand.Root, gitRemote, explicitLocal); conflictErr != nil {
			fmt.Fprintln(errOut, conflictErr.Error())
			result.Err = conflictErr
			return result, nil
		}
	}

	fmt.Fprintln(out, config.Text("migrate.import_starting", cand.BoardDir, name))
	if targetErr != nil {
		fmt.Fprintln(errOut, config.Text("migrate.import_failed", name, targetErr.Error()))
		fmt.Fprintln(errOut, config.Text("migrate.import_manual_hint", manualImportCmd))
		result.Err = targetErr
		return result, nil
	}
	var remarks []string
	var hasFailureRemark bool
	var wizardErr error
	execRes, execErr := executeProjectImportAndBind(ctx, projectImportBindRequest{
		Root:          cand.Root,
		BoardDir:      cand.BoardDir,
		ProjectName:   name,
		GitRemote:     gitRemote,
		ExplicitLocal: explicitLocal,
		TargetURL:     targetURL,
		TargetDataDir: targetDataDir,
		PolicyMode:    policyMode,
		Stderr:        errOut,
		TTY:           opts.ErrTTY,
		RunImport:     opts.RunImport,
		RunInit:       opts.RunInit,
		OnImportError: func(impErr error, importOpts server.ImportOptions) (server.ImportOutcome, error, bool) {
			fmt.Fprintln(errOut, config.Text("migrate.import_failed", name, impErr.Error()))
			if !api.IsCode(impErr, api.CodeBoardRejected) {
				return server.ImportOutcome{}, impErr, false
			}
			retry, selErr := ui.Select(
				config.Text("migrate.import_retry_title", name),
				impErr.Error(),
				[]install.WizardOption{
					{Label: config.Text("migrate.import_retry_skip_conflicts"), Value: "retry"},
					{Label: config.Text("migrate.import_retry_skip_project"), Value: "skip"},
				},
				"skip",
			)
			if selErr != nil {
				wizardErr = selErr
				return server.ImportOutcome{}, selErr, true
			}
			if retry != "retry" {
				return server.ImportOutcome{}, impErr, true
			}
			importOpts.SkipConflicts = true
			importFn := opts.RunImport
			if importFn == nil {
				importFn = server.RunImport
			}
			retryOutcome, retryErr := importFn(ctx, importOpts)
			return retryOutcome, retryErr, true
		},
		OnImportDone: func(impOutcome server.ImportOutcome) {
			result.Tasks = impOutcome.Result.Tasks
			result.Existing = impOutcome.Result.Existing
			if len(impOutcome.Result.SkippedConflicts) > 0 {
				var skippedIDs []string
				for _, c := range impOutcome.Result.SkippedConflicts {
					if c.ID != "" {
						skippedIDs = append(skippedIDs, c.ID)
					}
				}
				result.Tasks = impOutcome.Result.AddedTasks
				result.SkippedConflicts = skippedIDs
				fmt.Fprintln(out, config.Text("migrate.import_success_with_skips", name, impOutcome.Result.AddedTasks, strings.Join(skippedIDs, ", ")))
			} else if impOutcome.Result.Existing {
				fmt.Fprintln(out, config.Text("migrate.import_existing", name, impOutcome.Result.Tasks))
			} else {
				fmt.Fprintln(out, config.Text("migrate.import_success", name, impOutcome.Result.Tasks))
			}
			if len(impOutcome.Result.Warnings) > 0 {
				fmt.Fprintln(out, config.Text("migrate.import_warnings", len(impOutcome.Result.Warnings)))
			}
			if len(impOutcome.Result.UnfinishedTaskGroups) > 0 {
				projectName := cmp.Or(impOutcome.Result.Project.Name, name)
				fmt.Fprintln(out, config.LegacyGroupImportNotice("", projectName, server.ImportUnfinishedGroupIDs(impOutcome.Result.UnfinishedTaskGroups)))
			}
		},
		OnRemark: func(code, text string) {
			remarks = append(remarks, text)
			switch code {
			case "project_rules_not_written", "project_rules_not_git", "project_policy_init_failed":
				hasFailureRemark = true
				fmt.Fprintln(errOut, config.Text("migrate.init_remark_warning", name, text, manualInitCmd))
			default:
				if text != "" {
					fmt.Fprintln(out, text)
				}
			}
		},
	})
	if errors.Is(execErr, install.ErrWizardCancelled) || wizardErr != nil {
		if wizardErr != nil {
			return result, wizardErr
		}
		return result, execErr
	}
	if execErr != nil {
		if execRes.ImportFailed {
			fmt.Fprintln(errOut, config.Text("migrate.import_manual_hint", manualImportCmd))
		} else {
			fmt.Fprintln(errOut, config.Text("migrate.init_failed", name, execErr.Error(), manualInitCmd))
		}
		result.Err = execErr
		return result, nil
	}
	initOutcome := execRes.InitOutcome
	if overlayErr == nil && overlayLoc.Path != "" {
		boundOverlays[normalizePathKey(overlayLoc.Path)] = initOutcome.ProjectName
	}
	result.Binding = initOutcome.Binding
	result.RulesWritten = initOutcome.RulesWritten
	result.PolicyWritten = initOutcome.PolicyWritten != nil
	result.Remarks = remarks
	result.HadInitWarning = hasFailureRemark
	fmt.Fprintln(out, config.Text("migrate.project_done_summary", initOutcome.ProjectName, initOutcome.ServerURL))
	if hint := formatRulesGitHints(cand.Root, initOutcome, execRes.StartBranch); hint != "" {
		fmt.Fprintln(out, hint)
	}
	fmt.Fprintln(out, config.Text("migrate.project_backup_note", cand.BoardDir))
	return result, nil
}

func handleLegacyProjectInstall(ui install.WizardUI, cand Candidate, out, errOut io.Writer) error {
	choice, err := ui.Select(
		config.Text("migrate.legacy_project_title", cand.Root),
		config.Text("migrate.legacy_project_body"),
		[]install.WizardOption{
			{Label: config.Text("migrate.legacy_project_clean"), Value: "clean"},
			{Label: config.Text("migrate.legacy_project_skip"), Value: "skip"},
		},
		"clean",
	)
	if err != nil {
		return err
	}
	if choice != "clean" {
		return nil
	}
	plan := install.InspectLegacyProjectInstall(cand.Root)
	configFailed := false
	if plan.Config != nil && plan.Config.Err != nil {
		configFailed = true
		fmt.Fprintln(errOut, config.Text("migrate.legacy_project_config_failed", plan.Config.Path, plan.Config.Err.Error()))
	}
	repaired, rerr := install.RepairLegacyProjectInstallNoExec(plan)
	if rerr != nil {
		fmt.Fprintln(errOut, config.Text("migrate.legacy_project_failed", cand.Root, rerr.Error()))
		return nil
	}
	if !configFailed {
		migrated := "-"
		if len(repaired.Migrated) > 0 {
			migrated = strings.Join(repaired.Migrated, ", ")
		}
		fmt.Fprintln(out, config.Text("migrate.legacy_project_repaired", cand.Root, migrated))
	}
	for _, kept := range repaired.Kept {
		fmt.Fprintln(out, config.Text("migrate.legacy_project_kept", kept.Path, kept.Reason))
	}
	return nil
}

func handleLegacyTerminals(ui install.WizardUI, files []string, out, errOut io.Writer) error {
	var lines []string
	for _, f := range files {
		lines = append(lines, "  - "+filepath.Base(f))
	}
	choice, err := ui.Select(
		config.Text("migrate.legacy_terminals_title"),
		config.Text("migrate.legacy_terminals_body", strings.Join(lines, "\n")),
		[]install.WizardOption{
			{Label: config.Text("migrate.legacy_terminals_copy"), Value: "copy"},
			{Label: config.Text("migrate.legacy_terminals_skip"), Value: "skip"},
		},
		"copy",
	)
	if err != nil {
		return err
	}
	if choice != "copy" {
		return nil
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		fmt.Fprintln(errOut, err.Error())
		return nil
	}
	destDir := filepath.Join(paths.ShareDir, "terminals")
	if err := kfs.EnsureInheritedDirectoryPath(destDir); err != nil {
		fmt.Fprintln(errOut, config.Text("migrate.legacy_terminals_write_failed", files[0], destDir, err.Error()))
		return nil
	}
	copied := 0
	skippedExisting := 0
	failed := 0
	for _, src := range files {
		if !rawPathSafe(src) {
			failed++
			fmt.Fprintln(errOut, config.Text("migrate.legacy_terminals_read_failed", src, "path contains symlink or reparse point"))
			continue
		}
		anchor, err := volumeAnchor(src)
		if err != nil {
			failed++
			fmt.Fprintln(errOut, config.Text("migrate.legacy_terminals_read_failed", src, err.Error()))
			continue
		}
		data, found, err := kfs.ReadRegularFileIfExists(anchor, src)
		if err != nil {
			failed++
			fmt.Fprintln(errOut, config.Text("migrate.legacy_terminals_read_failed", src, err.Error()))
			continue
		}
		if !found {
			failed++
			fmt.Fprintln(errOut, config.Text("migrate.legacy_terminals_read_failed", src, os.ErrNotExist.Error()))
			continue
		}
		dest := filepath.Join(destDir, filepath.Base(src))
		if werr := kfs.WriteBytesAtomicInherited(paths.ShareDir, dest, data, false); werr != nil {
			if errors.Is(werr, os.ErrExist) {
				skippedExisting++
				continue
			}
			failed++
			fmt.Fprintln(errOut, config.Text("migrate.legacy_terminals_write_failed", src, dest, werr.Error()))
			continue
		}
		copied++
	}
	if copied > 0 {
		fmt.Fprintln(out, config.Text("migrate.legacy_terminals_copied", copied, destDir))
	}
	if skippedExisting > 0 && failed == 0 && copied == 0 {
		fmt.Fprintln(out, config.Text("migrate.legacy_terminals_skipped_existing", skippedExisting, destDir))
	}
	return nil
}

func resolveCandidateServerTarget(root string) (targetURL string, overlayServerOverride bool, err error) {
	location, err := config.ResolveOverlayLocation(root)
	if err != nil {
		return "", false, err
	}
	overlay, err := config.ReadOverlayFile(location.Path)
	if err != nil {
		return "", false, err
	}
	raw, err := config.LoadScopeDocument(true)
	if err != nil {
		return "", false, err
	}
	scopeCfg, err := config.MergeOverlayOnRaw(raw, nil)
	if err != nil {
		return "", false, err
	}
	cfg, err := config.MergeOverlayOnRaw(raw, overlay)
	if err != nil {
		return "", false, err
	}
	scopeURL := cmp.Or(strings.TrimSpace(scopeCfg.Server.URL), config.DefaultServerURL)
	targetURL = cmp.Or(strings.TrimSpace(cfg.Server.URL), config.DefaultServerURL)
	if rawURL, ok := config.OverlayGet(overlay, "server", "url"); ok {
		if s, ok := rawURL.(string); ok && strings.TrimSpace(s) != "" && strings.TrimSpace(s) != scopeURL {
			overlayServerOverride = true
		}
	}
	return targetURL, overlayServerOverride, nil
}

func resolveLocalServerListen(targetURL, chosenListen string) string {
	chosenListen = strings.TrimSpace(chosenListen)
	if chosenListen != "" && sameLocalPort(chosenListen, targetURL) {
		return chosenListen
	}
	return servicectl.ListenAddress(targetURL)
}

func sameLocalPort(listen, targetURL string) bool {
	_, listenPort, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil || listenPort == "" {
		return false
	}
	_, targetPort, err := net.SplitHostPort(servicectl.ListenAddress(targetURL))
	if err != nil || targetPort == "" {
		return false
	}
	return listenPort == targetPort
}

func defaultStartLocalServer(ctx context.Context, startOpts servicectl.StartOptions, errOut io.Writer, errTTY bool) (api.ServerInfo, error) {
	ctl := servicectl.Controller{}
	availCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	availErr := svcinstall.Available(availCtx)
	cancel()
	if availErr != nil {
		ctl.Unmanaged = true
	}
	if errOut != nil {
		display := servicectl.NewStartupDisplay(errOut, errTTY)
		defer display.Finish()
		ctl.Progress = display.Update
	}
	return ctl.Start(ctx, startOpts)
}

func probeRunningLocalDataDir(ctx context.Context, targetURL string) (string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	info, err := servicectl.Info(probeCtx, targetURL)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(info.DataDir), nil
}

func checkExistingProjectBinding(ctx context.Context, targetURL, name, root, gitRemote string, explicitLocal bool) error {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	home, err := remote.Home()
	if err != nil {
		return nil
	}
	id, err := remote.ClientID(home)
	if err != nil {
		id = "kander-migrate"
	}
	cli, err := client.New(targetURL, id)
	if err != nil {
		return nil
	}
	existing, err := cli.ProjectByName(probeCtx, name)
	if err != nil || existing.Remote == "" {
		return nil
	}
	if !api.IsLocalRemote(existing.Remote) {
		if explicitLocal || gitRemote == "" || gitRemote != existing.Remote {
			return errors.New(config.Text("migrate.import_binding_conflict", name, existing.Remote))
		}
		return nil
	}
	if gitRemote != "" {
		return errors.New(config.Text("migrate.import_binding_conflict", name, existing.Remote))
	}
	repo, rerr := remote.ResolveRepositoryBinding(probeCtx, home, root, false)
	if rerr != nil && !errors.Is(rerr, remote.ErrUnsafeOrigin) {
		return nil
	}
	if repo.Local == "" || repo.Local != existing.Remote {
		return errors.New(config.Text("migrate.import_binding_conflict", name, existing.Remote))
	}
	return nil
}

func candidateFromArg(cand Candidate) string {
	if cand.BoardDir == "" {
		return cand.Root
	}
	defaultBoard := filepath.Join(cand.Root, "kanban")
	if filepath.Clean(cand.BoardDir) == filepath.Clean(defaultBoard) {
		return cand.Root
	}
	boardInfo, err := os.Lstat(cand.BoardDir)
	if err == nil {
		if defaultInfo, derr := os.Lstat(defaultBoard); derr == nil && os.SameFile(boardInfo, defaultInfo) {
			return cand.Root
		}
	}
	return cand.BoardDir
}

func formatManualImportCommand(root, name, boardDir, gitRemote, dataDir string) string {
	cmd := "cd " + shellQuote(root) + " && kander server import --project " + shellQuote(name) + " --from " + shellQuote(boardDir)
	if dataDir != "" {
		if defDir, err := servicectl.DataDir(""); err != nil || normalizePathKey(defDir) != normalizePathKey(dataDir) {
			cmd += " --data " + shellQuote(dataDir)
		}
	}
	if gitRemote != "" {
		cmd += " --git-remote " + shellQuote(gitRemote)
	}
	return cmd
}

func formatManualInitCommand(root, name string, localMode bool) string {
	cmd := "cd " + shellQuote(root) + " && kander init --project " + shellQuote(name)
	if localMode {
		cmd += " --local"
	}
	return cmd
}

func normalizePathKey(p string) string {
	clean := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := range len(s) {
		c := s[i]
		isWinSep := runtime.GOOS == "windows" && c == '\\'
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '/' || isWinSep || c == '.' || c == '_' || c == '-' || c == ':' || c == '=' || c == '~') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func hasV1ActiveCards(boardDir string) bool {
	_, active := collectV1BoardCards(boardDir)
	return len(active) > 0
}
