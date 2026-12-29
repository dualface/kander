package migrate

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

type AutoRunOptions struct {
	OnProgress          func(AutoProgress)
	OnRemark            func(code, text string)
	LocalServerListen   string
	RunImport           func(context.Context, server.ImportOptions) (server.ImportOutcome, error)
	RunInit             func(context.Context, remote.InitOptions) (remote.InitOutcome, error)
	StartLocalServer    func(context.Context, servicectl.StartOptions) (api.ServerInfo, error)
	RunInstallSteps     func(menu.SetupOptions) (menu.SetupResult, []menu.ReportLine)
	DetectV1            func(string) install.V1Detection
	HasManagedV2Service func(context.Context) bool
	TryListen           func(string) error
	MarkGuided          func(time.Time) error
}

type AutoStepError = menu.AutoImportStepError

type projectImportBindRequest struct {
	Root              string
	BoardDir          string
	ProjectName       string
	GitRemote         string
	ExplicitLocal     bool
	TargetURL         string
	TargetDataDir     string
	ServerURLOverride string
	PolicyMode        remote.InitPolicyMode
	SkipConflicts     bool
	Stderr            io.Writer
	TTY               bool
	RunImport         func(context.Context, server.ImportOptions) (server.ImportOutcome, error)
	RunInit           func(context.Context, remote.InitOptions) (remote.InitOutcome, error)
	OnImportDone      func(server.ImportOutcome)
	OnImportError     func(error, server.ImportOptions) (server.ImportOutcome, error, bool)
	OnRemark          func(code, text string)
}

type projectImportBindResult struct {
	ImportOutcome server.ImportOutcome
	InitOutcome   remote.InitOutcome
	StartBranch   string
	RecordErr     error
	ImportFailed  bool
	InitFailed    bool
}

func executeProjectImportAndBind(ctx context.Context, req projectImportBindRequest) (projectImportBindResult, error) {
	importFn := req.RunImport
	if importFn == nil {
		importFn = server.RunImport
	}
	stderr := req.Stderr
	if stderr == nil {
		stderr = io.Discard
	}
	importOpts := server.ImportOptions{
		Target:        req.TargetURL,
		DataDir:       req.TargetDataDir,
		Project:       req.ProjectName,
		Remote:        req.GitRemote,
		From:          req.BoardDir,
		SkipConflicts: req.SkipConflicts,
		Stderr:        stderr,
		TTY:           req.TTY,
	}
	impOutcome, impErr := importFn(ctx, importOpts)
	if impOutcome.Cancelled {
		return projectImportBindResult{ImportOutcome: impOutcome, ImportFailed: true}, install.ErrWizardCancelled
	}
	if impErr != nil && req.OnImportError != nil {
		retryOutcome, retryErr, handled := req.OnImportError(impErr, importOpts)
		if handled {
			impOutcome, impErr = retryOutcome, retryErr
			if impOutcome.Cancelled {
				return projectImportBindResult{ImportOutcome: impOutcome, ImportFailed: true}, install.ErrWizardCancelled
			}
		}
	}
	res := projectImportBindResult{ImportOutcome: impOutcome}
	if impErr != nil {
		res.ImportFailed = true
		return res, impErr
	}
	if req.OnImportDone != nil {
		req.OnImportDone(impOutcome)
	}
	initFn := req.RunInit
	if initFn == nil {
		initFn = remote.RunInit
	}
	initOpts := remote.InitOptions{
		Dir:         req.Root,
		ProjectName: req.ProjectName,
		ProjectSet:  true,
		Local:       req.ExplicitLocal,
		PolicyMode:  req.PolicyMode,
		OnRemark:    req.OnRemark,
	}
	if req.ServerURLOverride != "" {
		initOpts.ServerURL = req.ServerURLOverride
		initOpts.ServerURLSet = true
	}
	initOutcome, initErr := initFn(ctx, initOpts)
	res.InitOutcome = initOutcome
	if initErr != nil {
		res.InitFailed = true
		return res, initErr
	}
	res.StartBranch = resolveEffectiveStartBranch(req.Root, initOutcome)
	finalName := cmp.Or(initOutcome.ProjectName, req.ProjectName)
	finalURL := cmp.Or(initOutcome.ServerURL, req.TargetURL)
	if req.BoardDir != "" {
		res.RecordErr = RecordAuto(AutoRecordOptions{
			BoardDir:    req.BoardDir,
			Status:      remote.V1ImportStatusImported,
			ServerURL:   finalURL,
			ProjectID:   initOutcome.ProjectID,
			ProjectName: finalName,
		})
	}
	return res, nil
}

func RunAuto(ctx context.Context, plan AutoPlan, opts AutoRunOptions) (AutoResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	restoreQuestions := remote.SuspendServerQuestions()
	defer restoreQuestions()

	if strings.TrimSpace(plan.ProjectRoot) == "" || strings.TrimSpace(plan.BoardDir) == "" {
		return AutoResult{}, &AutoStepError{
			Step:         "invalid_plan",
			Reason:       "project root and board directory are required",
			RetryCommand: "kander migrate",
		}
	}

	var result AutoResult
	result.BoardDir = plan.BoardDir
	result.ProjectRoot = plan.ProjectRoot

	emitProgress := func(step, message string, done, total int) {
		if opts.OnProgress != nil {
			opts.OnProgress(AutoProgress{Step: step, Message: message, Done: done, Total: total})
		}
	}
	addWarning := func(code, text string) {
		if strings.TrimSpace(text) != "" {
			result.Warnings = append(result.Warnings, text)
		}
		if opts.OnRemark != nil && strings.TrimSpace(text) != "" {
			opts.OnRemark(code, text)
		}
	}
	emitRemark := func(code, text string) {
		if opts.OnRemark != nil && strings.TrimSpace(text) != "" {
			opts.OnRemark(code, text)
		}
	}

	home, homeErr := remote.Home()
	var hostRec remote.HostRecord
	if homeErr == nil && home != "" {
		if r, rerr := remote.ReadHostRecord(home); rerr == nil {
			hostRec = r
		}
	}
	_, resolvedURL, overlayServerOverride, explicitNonDefaultURL, cfgErr := loadCandidateConfig(plan.ProjectRoot)
	if cfgErr != nil {
		return AutoResult{}, &AutoStepError{
			Step:         "config",
			Reason:       cfgErr.Error(),
			RetryCommand: "kander migrate --from " + shellQuote(plan.ProjectRoot),
			Err:          cfgErr,
		}
	}
	targetURL := cmp.Or(strings.TrimSpace(plan.ServerURL), resolvedURL, config.DefaultServerURL)
	overlayOverride := plan.OverlayServerOverride || overlayServerOverride
	isLocalTarget := servicectl.Local(targetURL)
	policy := install.CurrentHostInstallPolicy()

	hasManagedSvc := false
	if opts.HasManagedV2Service != nil {
		hasManagedSvc = opts.HasManagedV2Service(ctx)
	} else {
		hasManagedSvc = menu.HasManagedV2Service(ctx)
	}
	hasV2Installed := hostRec.InstalledVersion != "" || hasManagedSvc

	chosenListen := ""
	targetDataDir := ""
	portReassigned := false
	if isLocalTarget && !policy.NoServer {
		emitProgress("port", config.Text("migrate.auto_progress_probe", targetURL), 0, 0)
		if probedDir, probeErr := probeRunningLocalDataDir(ctx, targetURL); probeErr == nil {
			targetDataDir = probedDir
		} else {
			listen := resolveLocalServerListen(targetURL, opts.LocalServerListen)
			chosenListen = listen
			if busyErr := checkListenFree(listen, opts.TryListen); busyErr != nil {
				canFallback := !hasV2Installed && !explicitNonDefaultURL && !overlayOverride
				if !canFallback {
					return AutoResult{}, &AutoStepError{
						Step:         "port",
						Reason:       config.Text("migrate.auto_port_busy", listen, busyErr.Error()),
						RetryCommand: "kander migrate --from " + shellQuote(plan.ProjectRoot),
						Err:          busyErr,
					}
				}
				freeListen, pickErr := pickFreeLocalListen(listen, opts.TryListen)
				if pickErr != nil {
					return AutoResult{}, &AutoStepError{
						Step:         "port",
						Reason:       config.Text("migrate.auto_port_busy", listen, pickErr.Error()),
						RetryCommand: "kander migrate --from " + shellQuote(plan.ProjectRoot),
						Err:          pickErr,
					}
				}
				chosenListen = freeListen
				targetURL = install.LocalServerURL(freeListen)
				portReassigned = true
				addWarning("auto_port_reassigned", config.Text("migrate.auto_port_reassigned", listen, chosenListen))
			}
		}
	}

	if needsAutoInstallSteps(ctx, hostRec, plan.ProjectRoot, opts.DetectV1, opts.HasManagedV2Service) {
		emitProgress("install", config.Text("migrate.auto_progress_install"), 0, 0)
		prepared, onConfigBackup := menu.PreparePendingV1Migration(true)
		lang := config.ResolveLanguage()
		if scopeCfg, serr := config.LoadScope(true); serr == nil && scopeCfg.Language != "" {
			lang = scopeCfg.Language
		} else if rawMap := readRawScopeJSONMap(); rawMap != nil {
			if rawLang, ok := rawMap["language"].(string); ok && slices.Contains(config.Languages, rawLang) {
				lang = rawLang
			}
		}
		serverChoice := menu.ServerChoice{Mode: menu.ServerModeRemote, URL: targetURL}
		if policy.NoServer {
			serverChoice = menu.ServerChoice{Mode: menu.ServerModeNone}
		} else if isLocalTarget {
			serverChoice = menu.ServerChoice{
				Mode:   menu.ServerModeLocal,
				Listen: cmp.Or(chosenListen, servicectl.ListenAddress(targetURL)),
				URL:    targetURL,
			}
		}
		setupOpts := menu.SetupOptions{
			Language:       lang,
			Server:         serverChoice,
			Source:         menu.SetupInstall,
			Interactive:    false,
			QuietProgress:  true,
			OnConfigBackup: onConfigBackup,
		}
		var setupRes menu.SetupResult
		var reportLines []menu.ReportLine
		if opts.RunInstallSteps != nil {
			setupRes, reportLines = opts.RunInstallSteps(setupOpts)
		} else {
			reportLines = menu.CaptureReport(func() {
				setupRes = menu.RunInstallSteps(setupOpts)
			})
		}
		backupPath := cmp.Or(prepared.SavedBackup, setupRes.ConfigBackupPath)
		menu.SavePendingV1Migration(prepared.PreSummary, backupPath)
		result.ConfigBackupPath = backupPath
		for _, failMsg := range setupRes.Failures {
			result.InstallFailures = append(result.InstallFailures, failMsg)
			addWarning("install_failure", failMsg)
		}
		for _, line := range reportLines {
			if line.Level == menu.LevelWarning || line.Level == menu.LevelError {
				addWarning("install_report", line.Text)
			}
		}
	}

	if isLocalTarget && !policy.NoServer && targetDataDir == "" {
		if probedDir, probeErr := probeRunningLocalDataDir(ctx, targetURL); probeErr == nil {
			targetDataDir = probedDir
		} else if opts.RunImport == nil || opts.StartLocalServer != nil {
			if !overlayOverride {
				listen := cmp.Or(chosenListen, resolveLocalServerListen(targetURL, opts.LocalServerListen))
				emitProgress("server", config.Text("migrate.import_server_starting", listen), 0, 0)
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
					info, startErr = startQuietLocalServer(ctx, startOpts, emitProgress)
				}
				if startErr != nil {
					retryCmd := "kander migrate --from " + shellQuote(plan.ProjectRoot)
					return AutoResult{}, &AutoStepError{
						Step:         "server",
						Reason:       config.Text("migrate.import_server_start_failed", plan.ProjectName, listen, startErr.Error(), retryCmd),
						RetryCommand: retryCmd,
						Err:          startErr,
					}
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
				retryCmd := "kander migrate --from " + shellQuote(plan.ProjectRoot)
				return AutoResult{}, &AutoStepError{
					Step:         "server",
					Reason:       config.Text("migrate.import_server_unreachable", plan.ProjectName, targetURL, probeErr.Error(), retryCmd),
					RetryCommand: retryCmd,
					Err:          probeErr,
				}
			}
		}
	}

	finalName := plan.ProjectName
	finalBinding := plan.Binding
	finalGitRemote := plan.GitRemote
	finalExplicitLocal := plan.ExplicitLocal
	finalDeferred := plan.BindingDeferred

	if plan.ProjectNameTentative && !plan.AlreadyBound && opts.RunImport == nil {
		emitProgress("resolve", config.Text("migrate.auto_progress_resolve"), 0, 0)
		resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		cli, cliErr := newReadOnlyProbeClient(resolveCtx, targetURL)
		if cliErr != nil {
			cancel()
			return AutoResult{}, &AutoStepError{
				Step:         "resolve",
				Reason:       config.Text("migrate.auto_resolve_failed", targetURL, cliErr.Error()),
				RetryCommand: "kander migrate --from " + shellQuote(plan.ProjectRoot),
				Err:          cliErr,
			}
		}
		cand := buildCandidate(resolveCtx, plan.ProjectRoot, plan.BoardDir)
		var localBinding string
		if homeErr == nil && home != "" {
			if repo, rerr := remote.ResolveRepositoryBinding(resolveCtx, home, plan.ProjectRoot, false); rerr == nil || errors.Is(rerr, remote.ErrUnsafeOrigin) {
				localBinding = repo.Local
			}
		}
		cardIDs := plan.CardIDs
		if len(cardIDs) == 0 {
			cardIDs, _ = collectV1BoardCards(plan.BoardDir)
		}
		resolvedName, matched, nerr := inferAvailableProjectName(resolveCtx, cli, cand, cardIDs, localBinding)
		cancel()
		if nerr != nil {
			return AutoResult{}, &AutoStepError{
				Step:         "resolve",
				Reason:       config.Text("migrate.auto_resolve_failed", targetURL, nerr.Error()),
				RetryCommand: "kander migrate --from " + shellQuote(plan.ProjectRoot),
				Err:          nerr,
			}
		}
		finalName = resolvedName
		if matched != nil && matched.Remote != "" {
			if api.IsLocalRemote(matched.Remote) {
				finalBinding = "local"
				finalGitRemote = ""
				finalExplicitLocal = true
				finalDeferred = false
			} else {
				finalBinding = "origin"
				finalGitRemote = matched.Remote
				finalExplicitLocal = false
				finalDeferred = false
			}
		}
	}

	if opts.RunImport == nil {
		if conflictErr := checkExistingProjectBinding(ctx, targetURL, finalName, plan.ProjectRoot, finalGitRemote, finalExplicitLocal); conflictErr != nil {
			return AutoResult{}, &AutoStepError{
				Step:         "conflict",
				Reason:       conflictErr.Error(),
				RetryCommand: "kander project show " + shellQuote(finalName),
				Err:          conflictErr,
			}
		}
	}

	emitProgress("import", config.Text("migrate.import_starting", plan.BoardDir, finalName), 0, plan.TotalCards)
	var serverURLOverride string
	if portReassigned {
		if scopeCfg, serr := config.LoadScope(true); serr != nil || config.PolicyOrigin(config.ServerURL(scopeCfg)) != config.PolicyOrigin(targetURL) {
			serverURLOverride = targetURL
		}
	}
	execRes, execErr := executeProjectImportAndBind(ctx, projectImportBindRequest{
		Root:              plan.ProjectRoot,
		BoardDir:          plan.BoardDir,
		ProjectName:       finalName,
		GitRemote:         finalGitRemote,
		ExplicitLocal:     finalExplicitLocal,
		TargetURL:         targetURL,
		TargetDataDir:     targetDataDir,
		ServerURLOverride: serverURLOverride,
		PolicyMode:        remote.InitPolicyAuto,
		Stderr:            io.Discard,
		TTY:               false,
		RunImport:         opts.RunImport,
		RunInit:           opts.RunInit,
		OnImportDone: func(impOutcome server.ImportOutcome) {
			result.Tasks = impOutcome.Result.Tasks
			result.Existing = impOutcome.Result.Existing
			if len(impOutcome.Result.SkippedConflicts) > 0 {
				result.Tasks = impOutcome.Result.AddedTasks
			}
			if len(impOutcome.Result.Warnings) > 0 {
				addWarning("import_warnings", config.Text("migrate.import_warnings", len(impOutcome.Result.Warnings)))
			}
			if len(impOutcome.Result.UnfinishedTaskGroups) > 0 {
				projectName := cmp.Or(impOutcome.Result.Project.Name, finalName)
				addWarning("legacy_task_groups", config.LegacyGroupImportNotice("", projectName, server.ImportUnfinishedGroupIDs(impOutcome.Result.UnfinishedTaskGroups)))
			}
			emitProgress("init", config.Text("migrate.auto_progress_init", finalName), plan.TotalCards, plan.TotalCards)
		},
		OnRemark: func(code, text string) {
			switch code {
			case "project_rules_not_written", "project_rules_not_git", "project_policy_init_failed", "local_binding_deferred", "worker_start_failed":
				addWarning(code, text)
			default:
				emitRemark(code, text)
			}
		},
	})
	if execErr != nil {
		if execRes.ImportFailed {
			return AutoResult{}, &AutoStepError{
				Step:         "import",
				Reason:       config.Text("migrate.import_failed", finalName, execErr.Error()),
				RetryCommand: formatManualImportCommand(plan.ProjectRoot, finalName, plan.BoardDir, finalGitRemote, targetDataDir),
				Err:          execErr,
			}
		}
		return AutoResult{}, &AutoStepError{
			Step:         "init",
			Reason:       execErr.Error(),
			RetryCommand: formatManualInitCommand(plan.ProjectRoot, finalName, finalExplicitLocal),
			Err:          execErr,
		}
	}

	initOutcome := execRes.InitOutcome
	result.ProjectName = cmp.Or(initOutcome.ProjectName, finalName)
	result.ProjectID = initOutcome.ProjectID
	result.ServerURL = cmp.Or(initOutcome.ServerURL, targetURL)
	result.RulesWritten = initOutcome.RulesWritten
	result.PolicyWritten = initOutcome.PolicyWritten != nil
	result.StartBranch = execRes.StartBranch
	if initOutcome.LocalBindingDeferred || (finalDeferred && initOutcome.Binding == "") {
		result.Binding = "deferred"
		result.BindingDeferred = true
	} else {
		result.Binding = cmp.Or(initOutcome.Binding, finalBinding)
	}
	activeIDs := plan.ActiveCardIDs
	if len(activeIDs) == 0 && plan.ActiveCards > 0 {
		_, activeIDs = collectV1BoardCards(plan.BoardDir)
	}
	for _, id := range activeIDs {
		result.TakeoverCommands = append(result.TakeoverCommands, formatTakeoverCommand(id))
	}

	if execRes.RecordErr != nil {
		return result, &AutoStepError{
			Step:         "record",
			Reason:       execRes.RecordErr.Error(),
			RetryCommand: "kander migrate --from " + shellQuote(plan.ProjectRoot),
			Err:          execRes.RecordErr,
		}
	}

	markFn := opts.MarkGuided
	if markFn == nil {
		markFn = defaultMarkGuided
	}
	if markErr := markFn(time.Now().UTC()); markErr != nil {
		addWarning("mark_guided_failed", config.Text("migrate.mark_guided_failed", markErr.Error()))
	}

	emitProgress("done", config.Text("migrate.project_done_summary", result.ProjectName, result.ServerURL), plan.TotalCards, plan.TotalCards)
	return result, nil
}

func checkListenFree(listen string, tryListen func(string) error) error {
	if tryListen != nil {
		return tryListen(listen)
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	return ln.Close()
}

func pickFreeLocalListen(currentListen string, tryListen func(string) error) (string, error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(currentListen))
	if err != nil || host == "" {
		host = "127.0.0.1"
	}
	if basePort, err := strconv.Atoi(portStr); err == nil && basePort > 0 && basePort < 65535 {
		for delta := 1; delta <= 100 && basePort+delta <= 65535; delta++ {
			candidate := net.JoinHostPort(host, strconv.Itoa(basePort+delta))
			if checkListenFree(candidate, tryListen) == nil {
				return candidate, nil
			}
		}
	}
	if tryListen != nil {
		return "", errors.New("no free local port found")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return "", err
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr, nil
}

func startQuietLocalServer(ctx context.Context, startOpts servicectl.StartOptions, emitProgress func(step, message string, done, total int)) (api.ServerInfo, error) {
	ctl := servicectl.Controller{
		Progress: func(p servicectl.StartupProgress) {
			if emitProgress != nil && p.Step != "" {
				msg := p.Step
				if p.Project != "" {
					msg += ": " + p.Project
				}
				emitProgress("server", msg, p.ProjectIndex, p.ProjectTotal)
			}
		},
	}
	availCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	availErr := svcinstall.Available(availCtx)
	if availErr != nil {
		ctl.Unmanaged = true
	} else if !startOpts.ExplicitListen && strings.TrimSpace(startOpts.Listen) != "" {
		if svc, ok, err := svcinstall.ManagedFor(availCtx, svcinstall.KindServer); err == nil && ok {
			if svcListen := servicectl.ServiceListen(svc.Spec); svcListen != "" && !listenMatchesService(startOpts.Listen, svcListen) {
				startOpts.ExplicitListen = true
			}
		}
	}
	cancel()
	return ctl.Start(ctx, startOpts)
}

func listenMatchesService(requestedListen, serviceListen string) bool {
	reqHost, reqPort, reqErr := net.SplitHostPort(strings.TrimSpace(requestedListen))
	svcHost, svcPort, svcErr := net.SplitHostPort(strings.TrimSpace(serviceListen))
	if reqErr != nil || svcErr != nil || reqPort == "" || reqPort != svcPort {
		return false
	}
	reqHost = strings.ToLower(strings.TrimSpace(reqHost))
	svcHost = strings.ToLower(strings.TrimSpace(svcHost))
	if reqHost == svcHost {
		return true
	}
	switch svcHost {
	case "", "::":
		return reqHost == "" || reqHost == "127.0.0.1" || reqHost == "::1" || reqHost == "localhost" || reqHost == "0.0.0.0" || reqHost == "::"
	case "0.0.0.0":
		return reqHost == "" || reqHost == "127.0.0.1" || reqHost == "localhost" || reqHost == "0.0.0.0"
	case "127.0.0.1":
		return reqHost == "localhost"
	case "::1":
		return reqHost == "localhost"
	case "localhost":
		return reqHost == "127.0.0.1" || reqHost == "::1"
	default:
		return false
	}
}

func resolveEffectiveStartBranch(root string, initOutcome remote.InitOutcome) string {
	if initOutcome.PolicyWritten != nil && len(initOutcome.PolicyWritten.Values) > 0 {
		var vals struct {
			Git struct {
				BranchMode string `json:"branch_mode"`
			} `json:"git"`
		}
		if json.Unmarshal(initOutcome.PolicyWritten.Values, &vals) == nil && vals.Git.BranchMode != "" {
			return config.MainlineBranchFor(vals.Git.BranchMode)
		}
	}
	if cfg, err := config.LoadFor(root); err == nil && cfg != nil {
		return config.MainlineBranch(cfg)
	}
	if cfg, _, _, _, err := loadCandidateConfig(root); err == nil && cfg != nil {
		return config.MainlineBranch(cfg)
	}
	return config.MainlineBranchFor(config.GitBranchModeMainDevelop)
}

func formatTakeoverCommand(taskID string) string {
	return `kander resume --agent <agent> --base <SHA> --decision "user: take over v1 card" --message "Continue work" ` + shellQuote(taskID)
}

func formatRulesGitHints(root string, outcome remote.InitOutcome, startBranch string) string {
	if len(outcome.RulesWritten) == 0 {
		return ""
	}
	var quotedRels []string
	for _, p := range outcome.RulesWritten {
		if rel, rerr := filepath.Rel(root, p); rerr == nil && !strings.HasPrefix(rel, "..") {
			quotedRels = append(quotedRels, shellQuote(filepath.ToSlash(rel)))
		} else {
			quotedRels = append(quotedRels, shellQuote(p))
		}
	}
	quotedRoot := shellQuote(root)
	if outcome.Binding == "origin" {
		return config.Text("migrate.project_git_commit_origin", root, quotedRoot, strings.Join(quotedRels, " "), startBranch)
	}
	return config.Text("migrate.project_git_commit_local", root, quotedRoot, strings.Join(quotedRels, " "), startBranch)
}
