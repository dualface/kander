package migrate

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	neturl "net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/version"
)

type AutoStatus = menu.AutoImportStatus

const (
	AutoImportNone            = menu.AutoImportNone
	AutoImportNeeded          = menu.AutoImportNeeded
	AutoImportAlreadyImported = menu.AutoImportAlreadyImported
	AutoImportBlocked         = menu.AutoImportBlocked
	AutoImportIndeterminate   = menu.AutoImportIndeterminate
)

type AutoPlan = menu.AutoImportPlan
type AutoDecision = menu.AutoImportDecision
type AutoProgress = menu.AutoImportProgress
type AutoResult = menu.AutoImportResult
type AutoRecordOptions = menu.AutoImportRecordOptions

type AutoInspectOptions struct {
	Dir                     string
	DetectV1                func(string) install.V1Detection
	ServiceManagerAvailable func(context.Context) error
	HasManagedV2Service     func(context.Context) bool
}

const autoReadOnlyClientID = "readonly-auto-import"

func InspectAuto(ctx context.Context, opts AutoInspectOptions) (AutoDecision, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	dir := opts.Dir
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return AutoDecision{Status: AutoImportNone}, nil
		}
	}
	root, boardDir, ok := resolveAutoBoardTarget(dir)
	if !ok {
		return AutoDecision{Status: AutoImportNone}, nil
	}
	cardIDs, activeCardIDs := collectV1BoardCards(boardDir)
	if len(cardIDs) == 0 {
		return AutoDecision{
			Status:      AutoImportNone,
			BoardDir:    boardDir,
			ProjectRoot: root,
		}, nil
	}

	home, homeErr := remote.Home()
	var hostRec remote.HostRecord
	if homeErr == nil && home != "" {
		if r, rerr := remote.ReadHostRecord(home); rerr == nil {
			hostRec = r
		}
	}
	if entry, found := hostRec.V1ImportOf(boardDir); found {
		switch entry.Status {
		case remote.V1ImportStatusImported:
			return AutoDecision{
				Status:      AutoImportAlreadyImported,
				BoardDir:    boardDir,
				ProjectRoot: root,
				ProjectName: entry.Project,
				ProjectID:   entry.ProjectID,
				ServerURL:   entry.ServerURL,
			}, nil
		case remote.V1ImportStatusDismissed:
			return AutoDecision{
				Status:      AutoImportNone,
				BoardDir:    boardDir,
				ProjectRoot: root,
			}, nil
		}
	}

	cand := buildCandidate(ctx, root, boardDir)
	overlayLoc, overlayErr := config.ResolveOverlayLocation(root)
	if overlayErr == nil && overlayLoc.Path != "" && !sameDir(filepath.Dir(overlayLoc.Path), root) {
		enclosing := cmp.Or(boundProjectName(filepath.Dir(overlayLoc.Path)), filepath.Dir(overlayLoc.Path))
		return AutoDecision{
			Status:           AutoImportBlocked,
			BoardDir:         boardDir,
			ProjectRoot:      root,
			ProjectName:      cand.SuggestedName,
			Reason:           config.Text("migrate.shared_overlay_conflict", root, overlayLoc.Path, enclosing),
			SuggestedCommand: "kander migrate --from " + shellQuote(root),
		}, nil
	}

	candCfg, targetURL, overlayServerOverride, _, cfgErr := loadCandidateConfig(root)
	if cfgErr != nil {
		return AutoDecision{
			Status:           AutoImportIndeterminate,
			BoardDir:         boardDir,
			ProjectRoot:      root,
			ProjectName:      cand.SuggestedName,
			Reason:           cfgErr.Error(),
			SuggestedCommand: "kander migrate --from " + shellQuote(root),
		}, nil
	}

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var serverReachable bool
	var probeClient *client.Client
	var boundServerProject *api.Project
	alreadyBound := cand.AlreadyBound || remote.RequireBinding(candCfg) == nil
	boundProjName := cmp.Or(cand.BoundProject, strings.TrimSpace(candCfg.Project.Name))
	boundProjID := cmp.Or(boundProjectID(root), strings.TrimSpace(candCfg.Project.ID))

	if alreadyBound {
		session, openErr := remote.OpenReadOnly(probeCtx, candCfg, root)
		if openErr != nil {
			switch {
			case api.IsCode(openErr, api.CodeNotFound):
				if c, cerr := newReadOnlyProbeClient(probeCtx, targetURL); cerr == nil {
					serverReachable = true
					probeClient = c
				}
			case api.IsCode(openErr, api.CodeProjectMismatch):
				return AutoDecision{
					Status:           AutoImportBlocked,
					BoardDir:         boardDir,
					ProjectRoot:      root,
					ProjectName:      boundProjName,
					ProjectID:        boundProjID,
					ServerURL:        targetURL,
					Reason:           openErr.Error(),
					SuggestedCommand: "kander project show " + shellQuote(boundProjName),
				}, nil
			default:
				return AutoDecision{
					Status:           AutoImportIndeterminate,
					BoardDir:         boardDir,
					ProjectRoot:      root,
					ProjectName:      boundProjName,
					ProjectID:        boundProjID,
					ServerURL:        targetURL,
					Reason:           config.Text("migrate.auto_indeterminate_unreachable", targetURL, openErr.Error()),
					SuggestedCommand: "kander migrate --from " + shellQuote(root),
				}, nil
			}
		} else {
			list, listErr := session.Project.List(probeCtx, "")
			if listErr != nil {
				return AutoDecision{
					Status:           AutoImportIndeterminate,
					BoardDir:         boardDir,
					ProjectRoot:      root,
					ProjectName:      session.Info.Name,
					ProjectID:        session.Info.ID,
					ServerURL:        session.ServerURL,
					Reason:           config.Text("migrate.auto_indeterminate_unreachable", targetURL, listErr.Error()),
					SuggestedCommand: "kander migrate --from " + shellQuote(root),
				}, nil
			}
			if hasAnyCardID(list.Tasks, cardIDs) {
				return AutoDecision{
					Status:                  AutoImportAlreadyImported,
					AlreadyImportedByCardID: true,
					BoardDir:                boardDir,
					ProjectRoot:             root,
					ProjectName:             session.Info.Name,
					ProjectID:               session.Info.ID,
					ServerURL:               session.ServerURL,
				}, nil
			}
			serverReachable = true
			probeClient = session.Client
			infoCopy := session.Info
			boundServerProject = &infoCopy
		}
	} else {
		if c, cerr := newReadOnlyProbeClient(probeCtx, targetURL); cerr == nil {
			serverReachable = true
			probeClient = c
		}
	}

	binding, gitRemote, explicitLocal, bindingDeferred, blockedDecision := inferBindingMode(cand, boundServerProject, root, boardDir, targetURL, len(activeCardIDs))
	if blockedDecision != nil {
		return *blockedDecision, nil
	}

	projectName := boundProjName
	tentative := false
	if !alreadyBound {
		if !serverReachable || probeClient == nil {
			projectName = SanitizeProjectName(filepath.Base(root))
			tentative = true
		} else {
			var localBinding string
			if homeErr == nil && home != "" {
				if repo, rerr := remote.ResolveRepositoryBinding(probeCtx, home, root, true); rerr == nil || errors.Is(rerr, remote.ErrUnsafeOrigin) {
					localBinding = repo.Local
				}
			}
			resolvedName, matched, nerr := inferAvailableProjectName(probeCtx, probeClient, cand, cardIDs, localBinding)
			if nerr != nil {
				return AutoDecision{
					Status:           AutoImportIndeterminate,
					BoardDir:         boardDir,
					ProjectRoot:      root,
					ProjectName:      cand.SuggestedName,
					ServerURL:        targetURL,
					Reason:           config.Text("migrate.auto_indeterminate_unreachable", targetURL, nerr.Error()),
					SuggestedCommand: "kander migrate --from " + shellQuote(root),
				}, nil
			}
			projectName = resolvedName
			if matched != nil && matched.Remote != "" {
				if api.IsLocalRemote(matched.Remote) {
					binding = "local"
					gitRemote = ""
					explicitLocal = true
					bindingDeferred = false
				} else {
					binding = "origin"
					gitRemote = matched.Remote
					explicitLocal = false
					bindingDeferred = false
				}
			}
		}
	} else if boundServerProject != nil && boundServerProject.Name != "" {
		projectName = boundServerProject.Name
		boundProjID = boundServerProject.ID
	}

	willRunInstall := needsAutoInstallSteps(probeCtx, hostRec, root, opts.DetectV1, opts.HasManagedV2Service)
	policy := install.CurrentHostInstallPolicy()
	willStartLocal := servicectl.Local(targetURL) && !serverReachable && !overlayServerOverride && !policy.NoServer
	willRegisterServices := false
	if willRunInstall && (!policy.NoServer || !policy.NoWorkerService) {
		availFn := opts.ServiceManagerAvailable
		if availFn == nil {
			availFn = menu.ServiceManagerAvailable
		}
		if availFn(probeCtx) == nil {
			willRegisterServices = true
		}
	}

	plan := AutoPlan{
		ProjectRoot:           root,
		BoardDir:              boardDir,
		TotalCards:            len(cardIDs),
		ActiveCards:           len(activeCardIDs),
		ActiveCardIDs:         activeCardIDs,
		CardIDs:               cardIDs,
		ProjectName:           projectName,
		ProjectNameTentative:  tentative,
		AlreadyBound:          alreadyBound,
		BoundProjectID:        boundProjID,
		Binding:               binding,
		GitRemote:             gitRemote,
		ExplicitLocal:         explicitLocal,
		BindingDeferred:       bindingDeferred,
		ServerURL:             targetURL,
		OverlayServerOverride: overlayServerOverride,
		WillStartLocalServer:  willStartLocal,
		WillRunInstallSteps:   willRunInstall,
		WillRegisterServices:  willRegisterServices,
	}
	plan.Summary = FormatAutoPlanSummary(plan)

	return AutoDecision{
		Status:      AutoImportNeeded,
		Plan:        &plan,
		BoardDir:    boardDir,
		ProjectRoot: root,
		ProjectName: plan.ProjectName,
		ProjectID:   boundProjID,
		ServerURL:   plan.ServerURL,
	}, nil
}

func RecordAuto(opts AutoRecordOptions) error {
	if strings.TrimSpace(opts.BoardDir) == "" {
		return errors.New("board directory is required")
	}
	status := opts.Status
	if status != remote.V1ImportStatusImported && status != remote.V1ImportStatusDismissed {
		return fmt.Errorf("invalid v1 import status %q", status)
	}
	boardPath := opts.BoardDir
	if abs, err := filepath.Abs(boardPath); err == nil {
		boardPath = abs
	}
	if realPath, err := filepath.EvalSymlinks(boardPath); err == nil {
		boardPath = realPath
	}
	home, err := remote.Home()
	if err != nil {
		return err
	}
	rec := remote.V1ImportRecord{
		BoardPath:  boardPath,
		Status:     status,
		ServerURL:  opts.ServerURL,
		ProjectID:  opts.ProjectID,
		Project:    opts.ProjectName,
		RecordedAt: opts.RecordedAt,
	}
	return remote.RecordV1Import(home, rec)
}

func FormatAutoPlanSummary(plan AutoPlan) string {
	projectLabel := plan.ProjectName
	if plan.ProjectNameTentative {
		projectLabel = config.Text("migrate.auto_summary_tentative", plan.ProjectName)
	}
	bindingLabel := formatAutoBindingLabel(plan)
	yes := config.Text("migrate.auto_summary_yes")
	no := config.Text("migrate.auto_summary_no")
	startLabel := no
	if plan.WillStartLocalServer {
		startLabel = yes
	}
	serviceLabel := no
	if plan.WillRegisterServices {
		serviceLabel = yes
	}
	lines := []string{
		config.Text("migrate.auto_summary_board", plan.BoardDir),
		config.Text("migrate.auto_summary_cards", plan.TotalCards, plan.ActiveCards),
		config.Text("migrate.auto_summary_project", projectLabel),
		config.Text("migrate.auto_summary_binding", bindingLabel),
		config.Text("migrate.auto_summary_server", plan.ServerURL),
		config.Text("migrate.auto_summary_start_server", startLabel),
		config.Text("migrate.auto_summary_register_services", serviceLabel),
	}
	return strings.Join(lines, "\n")
}

func formatAutoBindingLabel(plan AutoPlan) string {
	switch {
	case plan.Binding == "origin" && plan.GitRemote != "":
		return config.Text("migrate.auto_binding_origin", plan.GitRemote)
	case plan.BindingDeferred || plan.Binding == "deferred":
		return config.Text("migrate.auto_binding_deferred")
	default:
		return config.Text("migrate.auto_binding_local")
	}
}

func resolveAutoBoardTarget(dir string) (root, boardDir string, ok bool) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", "", false
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", "", false
	}
	realDir, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", "", false
	}
	realDir, err = filepath.Abs(realDir)
	if err != nil || !rawPathSafe(realDir) {
		return "", "", false
	}
	root = realDir
	if mainRoot, merr := safeMainWorktree(realDir); merr == nil && mainRoot != "" {
		root = mainRoot
	}
	candidate := filepath.Join(root, "kanban")
	linfo, lerr := os.Lstat(candidate)
	if lerr != nil || !linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(candidate) {
		return "", "", false
	}
	if !install.IsV1BoardDir(candidate) {
		return "", "", false
	}
	return root, candidate, true
}

func loadCandidateConfig(root string) (cfg *config.Config, targetURL string, overlayServerOverride bool, explicitNonDefaultURL bool, err error) {
	location, err := config.ResolveOverlayLocation(root)
	if err != nil {
		return nil, "", false, false, err
	}
	overlay, err := config.ReadOverlayFile(location.Path)
	if err != nil {
		return nil, "", false, false, err
	}
	raw, rawErr := config.LoadScopeDocument(true)
	if rawErr == nil {
		scopeCfg, serr := config.MergeOverlayOnRaw(raw, nil)
		mergedCfg, merr := config.MergeOverlayOnRaw(raw, overlay)
		if serr == nil && merr == nil {
			scopeURL := cmp.Or(strings.TrimSpace(scopeCfg.Server.URL), config.DefaultServerURL)
			targetURL = cmp.Or(strings.TrimSpace(mergedCfg.Server.URL), config.DefaultServerURL)
			overlayServerOverride, explicitNonDefaultURL = inspectServerURLOverrides(raw, overlay, scopeURL)
			return mergedCfg, targetURL, overlayServerOverride, explicitNonDefaultURL, nil
		}
	}
	rawMap := readRawScopeJSONMap()
	fallback := config.DefaultConfig()
	scopeURL := config.DefaultServerURL
	if rawScopeServer, ok := rawMap["server"].(map[string]any); ok {
		if s, ok := rawScopeServer["url"].(string); ok && strings.TrimSpace(s) != "" {
			scopeURL = strings.TrimSpace(s)
			fallback.Server.URL = scopeURL
		}
	}
	if rawGit, ok := rawMap["git"].(map[string]any); ok {
		if mode, ok := rawGit["branch_mode"].(string); ok && (mode == config.GitBranchModeMainDevelop || mode == config.GitBranchModeMainOnly) {
			fallback.Git.BranchMode = mode
		}
	}
	if rawURL, ok := config.OverlayGet(overlay, "server", "url"); ok {
		if s, ok := rawURL.(string); ok && strings.TrimSpace(s) != "" {
			fallback.Server.URL = strings.TrimSpace(s)
		}
	}
	if rawName, ok := config.OverlayGet(overlay, "project", "name"); ok {
		if s, ok := rawName.(string); ok {
			fallback.Project.Name = strings.TrimSpace(s)
		}
	}
	if rawID, ok := config.OverlayGet(overlay, "project", "id"); ok {
		if s, ok := rawID.(string); ok {
			fallback.Project.ID = strings.TrimSpace(s)
		}
	}
	if rawMode, ok := config.OverlayGet(overlay, "git", "branch_mode"); ok {
		if mode, ok := rawMode.(string); ok && (mode == config.GitBranchModeMainDevelop || mode == config.GitBranchModeMainOnly) {
			fallback.Git.BranchMode = mode
		}
	}
	targetURL = cmp.Or(strings.TrimSpace(fallback.Server.URL), config.DefaultServerURL)
	overlayServerOverride, explicitNonDefaultURL = inspectServerURLOverrides(rawMap, overlay, scopeURL)
	return fallback, targetURL, overlayServerOverride, explicitNonDefaultURL, nil
}

func inspectServerURLOverrides(rawScope, overlay map[string]any, scopeURL string) (overlayServerOverride, explicitNonDefaultURL bool) {
	if rawURL, ok := config.OverlayGet(overlay, "server", "url"); ok {
		if s, ok := rawURL.(string); ok && strings.TrimSpace(s) != "" {
			trimmed := strings.TrimSpace(s)
			if trimmed != scopeURL {
				overlayServerOverride = true
			}
			if config.PolicyOrigin(trimmed) != config.PolicyOrigin(config.DefaultServerURL) {
				explicitNonDefaultURL = true
			}
		}
	}
	if rawScopeServer, ok := rawScope["server"].(map[string]any); ok {
		if s, ok := rawScopeServer["url"].(string); ok && strings.TrimSpace(s) != "" {
			if config.PolicyOrigin(strings.TrimSpace(s)) != config.PolicyOrigin(config.DefaultServerURL) {
				explicitNonDefaultURL = true
			}
		}
	}
	return overlayServerOverride, explicitNonDefaultURL
}

func readRawScopeJSONMap() map[string]any {
	cfgPath, err := config.ConfigPath()
	if err != nil || cfgPath == "" {
		return nil
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return out
}

func newReadOnlyProbeClient(ctx context.Context, targetURL string) (*client.Client, error) {
	c, err := client.New(targetURL, autoReadOnlyClientID)
	if err != nil {
		return nil, err
	}
	c.Retries = 0
	if _, err := c.CheckCompatible(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func hasAnyCardID(tasks []api.TaskSummary, cardIDs []string) bool {
	if len(tasks) == 0 || len(cardIDs) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(cardIDs))
	for _, id := range cardIDs {
		set[id] = struct{}{}
	}
	for _, t := range tasks {
		if _, ok := set[t.TaskID]; ok {
			return true
		}
	}
	return false
}

func inferBindingMode(cand Candidate, boundServerProject *api.Project, root, boardDir, targetURL string, activeCards int) (binding, gitRemote string, explicitLocal, deferred bool, blocked *AutoDecision) {
	if boundServerProject != nil && boundServerProject.Remote != "" {
		if api.IsLocalRemote(boundServerProject.Remote) {
			return "local", "", true, false, nil
		}
		return "origin", boundServerProject.Remote, false, false, nil
	}
	switch {
	case cand.SafeOrigin:
		return "origin", cand.RemoteURL, false, false, nil
	case cand.UnsafeOrigin:
		if activeCards > 0 {
			return "", "", false, false, &AutoDecision{
				Status:           AutoImportBlocked,
				BoardDir:         boardDir,
				ProjectRoot:      root,
				ProjectName:      cand.SuggestedName,
				ServerURL:        targetURL,
				Reason:           config.Text("migrate.unsafe_origin_working_blocked", cand.SuggestedName, root),
				SuggestedCommand: "kander migrate --from " + shellQuote(root),
			}
		}
		return "local", "", true, false, nil
	default:
		if activeCards > 0 {
			return "deferred", "", false, true, nil
		}
		return "local", "", false, false, nil
	}
}

func inferAvailableProjectName(ctx context.Context, cli *client.Client, cand Candidate, cardIDs []string, localBinding string) (string, *api.Project, error) {
	base := SanitizeProjectName(filepath.Base(cand.Root))
	ownerRepo := ""
	if cand.SafeOrigin && cand.RemoteURL != "" {
		ownerRepo = extractOriginOwnerRepo(cand.RemoteURL)
	}
	initialCandidates := []string{base}
	if ownerRepo != "" && ownerRepo != base {
		initialCandidates = append(initialCandidates, ownerRepo)
	}
	for _, name := range initialCandidates {
		usable, matched, err := projectNameUsable(ctx, cli, name, cand, cardIDs, localBinding)
		if err != nil {
			return "", nil, err
		}
		if usable {
			return name, matched, nil
		}
	}
	suffixBase := cmp.Or(ownerRepo, base)
	for n := 2; n <= 1000; n++ {
		candidate := numberedProjectName(suffixBase, n)
		usable, matched, err := projectNameUsable(ctx, cli, candidate, cand, cardIDs, localBinding)
		if err != nil {
			return "", nil, err
		}
		if usable {
			return candidate, matched, nil
		}
	}
	return "", nil, errors.New("could not find an available project name")
}

func projectNameUsable(ctx context.Context, cli *client.Client, name string, cand Candidate, cardIDs []string, localBinding string) (bool, *api.Project, error) {
	existing, err := cli.ProjectByName(ctx, name)
	if err != nil {
		if api.IsCode(err, api.CodeNotFound) {
			return true, nil, nil
		}
		return false, nil, err
	}
	if existing.Remote != "" {
		if !api.IsLocalRemote(existing.Remote) {
			if cand.SafeOrigin && cand.RemoteURL == existing.Remote {
				return true, &existing, nil
			}
			return false, nil, nil
		}
		if localBinding != "" && localBinding == existing.Remote {
			return true, &existing, nil
		}
		return false, nil, nil
	}
	list, err := cli.Project(existing.ID).List(ctx, "")
	if err != nil {
		return false, nil, err
	}
	if len(list.Tasks) == 0 || hasAnyCardID(list.Tasks, cardIDs) {
		return true, &existing, nil
	}
	return false, nil, nil
}

func numberedProjectName(base string, n int) string {
	suffix := "-" + strconv.Itoa(n)
	maxBase := 128 - len(suffix)
	if len(base) > maxBase {
		base = strings.TrimRight(base[:maxBase], "-_")
	}
	if base == "" {
		base = "p"
	}
	return base + suffix
}

func extractOriginOwnerRepo(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var pathPart string
	if strings.Contains(raw, "://") {
		u, err := neturl.Parse(raw)
		if err != nil {
			return ""
		}
		pathPart = u.Path
	} else if _, after, ok := strings.Cut(raw, ":"); ok {
		pathPart = after
	} else {
		return ""
	}
	pathPart = strings.Trim(pathPart, "/")
	pathPart = strings.TrimSuffix(pathPart, ".git")
	pathPart = strings.Trim(pathPart, "/")
	parts := strings.Split(pathPart, "/")
	var nonEmpty []string
	for _, p := range parts {
		if p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	if len(nonEmpty) < 2 {
		return ""
	}
	owner := nonEmpty[len(nonEmpty)-2]
	repo := nonEmpty[len(nonEmpty)-1]
	return SanitizeProjectName(owner + "-" + repo)
}

func needsAutoInstallSteps(ctx context.Context, hostRec remote.HostRecord, root string, detectFn func(string) install.V1Detection, managedSvcFn func(context.Context) bool) bool {
	if hostRec.V1MigrationPending && hostRec.InstalledVersion != version.String() {
		return true
	}
	if hostRec.InstalledVersion != "" {
		return false
	}
	if managedSvcFn != nil {
		if managedSvcFn(ctx) {
			return false
		}
	} else if menu.HasManagedV2Service(ctx) {
		return false
	}
	if detectFn == nil {
		detectFn = install.DetectV1Installation
	}
	return detectFn(root).Detected
}
