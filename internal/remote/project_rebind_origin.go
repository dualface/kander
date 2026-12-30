package remote

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/statemachine/clientprojectchange"
)

type originSyncResult struct {
	Directory string `json:"directory"`
	OldOrigin string `json:"old_origin"`
	Origin    string `json:"origin"`
	Updated   bool   `json:"updated"`
	Unchanged bool   `json:"unchanged"`
}

type gitConfigEntry struct {
	Scope  string
	Origin string
	Value  string
}

type gitURLRewrite struct {
	Base   string
	Prefix string
}

type gitOriginSnapshot struct {
	WorktreeRoot  string
	MainWorktree  string
	CommonDir     string
	RawURL        string
	DisplayOrigin string
}

var errOriginDriftedDuringWrite = errors.New("origin changed concurrently during git write")

func hasControlRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func safeOriginRemote(remote string) bool {
	return api.SafeGitRemote(remote) && !api.IsLocalRemote(remote) && !hasControlRune(remote)
}

func gitExecProgram() string {
	program, err := process.LookPath("git")
	if err != nil {
		return "git"
	}
	return program
}

func runGitRaw(ctx context.Context, dir string, args ...string) (probe.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, GitCommandTimeout)
	defer cancel()
	env := process.NonInteractiveGitEnv(process.Environ(), "LC_MESSAGES=C")
	return probe.CaptureWithEnvDirLimit(ctx, gitExecProgram(), gitArgs(runtime.GOOS, args), env, dir, 1<<20)
}

func sameFilePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	left, leftErr := os.Stat(a)
	right, rightErr := os.Stat(b)
	if leftErr == nil && rightErr == nil && os.SameFile(left, right) {
		return true
	}
	leftEval, leftErr := filepath.EvalSymlinks(a)
	rightEval, rightErr := filepath.EvalSymlinks(b)
	if leftErr == nil && rightErr == nil {
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			return strings.EqualFold(filepath.Clean(leftEval), filepath.Clean(rightEval))
		}
		return filepath.Clean(leftEval) == filepath.Clean(rightEval)
	}
	return false
}

func resolveGitWorktree(ctx context.Context, dir string) (worktreeRoot, mainWorktree, commonDir string, err error) {
	info, statErr := os.Stat(dir)
	if statErr != nil || !info.IsDir() {
		return "", "", "", errors.New(config.Text("remote.rebind_origin_dir_missing"))
	}
	res, runErr := runGitRaw(ctx, dir, "rev-parse", "--is-inside-work-tree", "--is-bare-repository")
	if runErr != nil {
		if cancelled(ctx) {
			return "", "", "", ctx.Err()
		}
		return "", "", "", errors.New(config.Text("remote.rebind_origin_requires_git"))
	}
	if res.Code != 0 || res.Overflow {
		return "", "", "", errors.New(config.Text("remote.rebind_origin_requires_git"))
	}
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	if len(lines) != 2 || strings.TrimSpace(lines[0]) != "true" || strings.TrimSpace(lines[1]) != "false" {
		return "", "", "", errors.New(config.Text("remote.rebind_origin_requires_git"))
	}
	topRes, topErr := runGitRaw(ctx, dir, gitPathArgs("--show-toplevel")...)
	if topErr != nil {
		if cancelled(ctx) {
			return "", "", "", ctx.Err()
		}
		return "", "", "", newGitTransportError(topErr)
	}
	if topRes.Code != 0 || topRes.Overflow {
		return "", "", "", newGitError(topRes.Stderr)
	}
	top, err := absoluteGitPath(dir, strings.TrimSuffix(strings.TrimSuffix(topRes.Stdout, "\n"), "\r"))
	if err != nil {
		return "", "", "", errors.New(config.Text("remote.rebind_origin_requires_git"))
	}
	commonRes, commonErr := runGitRaw(ctx, dir, gitPathArgs("--git-common-dir")...)
	if commonErr != nil {
		if cancelled(ctx) {
			return "", "", "", ctx.Err()
		}
		return "", "", "", newGitTransportError(commonErr)
	}
	if commonRes.Code != 0 || commonRes.Overflow {
		return "", "", "", newGitError(commonRes.Stderr)
	}
	common, err := canonicalGitCommonDir(dir, strings.TrimSuffix(strings.TrimSuffix(commonRes.Stdout, "\n"), "\r"))
	if err != nil {
		return "", "", "", errors.New(config.Text("remote.rebind_origin_requires_git"))
	}
	return top, ProjectDir(dir), common, nil
}

func readGitConfigEntries(ctx context.Context, dir, key string) ([]gitConfigEntry, error) {
	res, err := runGitRaw(ctx, dir, "config", "--show-scope", "--show-origin", "--null", "--get-all", "--", key)
	if err != nil {
		if cancelled(ctx) {
			return nil, ctx.Err()
		}
		return nil, newGitTransportError(err)
	}
	if res.Overflow {
		return nil, newGitError(res.Stderr)
	}
	if res.Code == 1 && res.Stdout == "" {
		return nil, nil
	}
	if res.Code != 0 {
		return nil, newGitError(res.Stderr)
	}
	if res.Stdout == "" {
		return nil, nil
	}
	raw, trimmed := strings.CutSuffix(res.Stdout, "\x00")
	if !trimmed {
		return nil, newGitError(res.Stderr)
	}
	fields := strings.Split(raw, "\x00")
	if len(fields)%3 != 0 {
		return nil, newGitError(res.Stderr)
	}
	entries := make([]gitConfigEntry, 0, len(fields)/3)
	for i := 0; i < len(fields); i += 3 {
		entries = append(entries, gitConfigEntry{
			Scope:  fields[i],
			Origin: fields[i+1],
			Value:  fields[i+2],
		})
	}
	return entries, nil
}

func readGitURLRewrites(ctx context.Context, dir string) (insteadOf, pushInsteadOf []gitURLRewrite, err error) {
	res, runErr := runGitRaw(ctx, dir, "config", "--null", "--get-regexp", "--", `^url\..*\.(insteadof|pushinsteadof)$`)
	if runErr != nil {
		if cancelled(ctx) {
			return nil, nil, ctx.Err()
		}
		return nil, nil, newGitTransportError(runErr)
	}
	if res.Overflow {
		return nil, nil, newGitError(res.Stderr)
	}
	if res.Code == 1 && res.Stdout == "" {
		return nil, nil, nil
	}
	if res.Code != 0 {
		return nil, nil, newGitError(res.Stderr)
	}
	if res.Stdout == "" {
		return nil, nil, nil
	}
	raw, trimmed := strings.CutSuffix(res.Stdout, "\x00")
	if !trimmed {
		return nil, nil, newGitError(res.Stderr)
	}
	for record := range strings.SplitSeq(raw, "\x00") {
		key, prefix, ok := strings.Cut(record, "\n")
		if !ok {
			return nil, nil, errors.New(config.Text("remote.rebind_origin_rewrite"))
		}
		if rest, isFetch := strings.CutSuffix(key, ".insteadof"); isFetch {
			if base, hasPrefix := strings.CutPrefix(rest, "url."); hasPrefix {
				insteadOf = append(insteadOf, gitURLRewrite{Base: base, Prefix: prefix})
			}
			continue
		}
		if rest, isPush := strings.CutSuffix(key, ".pushinsteadof"); isPush {
			if base, hasPrefix := strings.CutPrefix(rest, "url."); hasPrefix {
				pushInsteadOf = append(pushInsteadOf, gitURLRewrite{Base: base, Prefix: prefix})
			}
		}
	}
	return insteadOf, pushInsteadOf, nil
}

func evalRewriteRules(target string, rules []gitURLRewrite) (matched, changesTarget bool) {
	maxLen := -1
	for _, rule := range rules {
		if strings.HasPrefix(target, rule.Prefix) && len(rule.Prefix) > maxLen {
			maxLen = len(rule.Prefix)
		}
	}
	if maxLen < 0 {
		return false, false
	}
	for _, rule := range rules {
		if strings.HasPrefix(target, rule.Prefix) && len(rule.Prefix) == maxLen {
			if rule.Base+target[len(rule.Prefix):] != target {
				return true, true
			}
		}
	}
	return true, false
}

func urlWouldBeRewritten(target string, insteadOf, pushInsteadOf []gitURLRewrite) bool {
	if _, changes := evalRewriteRules(target, insteadOf); changes {
		return true
	}
	if matched, changes := evalRewriteRules(target, pushInsteadOf); matched {
		return changes
	}
	return false
}

func readGitRemoteURLs(ctx context.Context, dir string, push bool) ([]string, error) {
	args := []string{"remote", "get-url", "--all"}
	if push {
		args = append(args, "--push")
	}
	args = append(args, "--", "origin")
	res, err := runGitRaw(ctx, dir, args...)
	if err != nil {
		if cancelled(ctx) {
			return nil, ctx.Err()
		}
		return nil, newGitTransportError(err)
	}
	if res.Overflow {
		return nil, newGitError(res.Stderr)
	}
	if res.Code != 0 {
		return nil, newGitError(res.Stderr)
	}
	trimmed := strings.TrimRight(res.Stdout, "\r\n")
	if trimmed == "" {
		return nil, nil
	}
	rawLines := strings.Split(trimmed, "\n")
	urls := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		urls = append(urls, strings.TrimSuffix(line, "\r"))
	}
	return urls, nil
}

func isLocalRepoConfigOrigin(worktreeRoot, commonDir, scope, origin string) bool {
	if scope != "local" {
		return false
	}
	rawPath, ok := strings.CutPrefix(origin, "file:")
	if !ok || rawPath == "" {
		return false
	}
	resolved := filepath.FromSlash(rawPath)
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(worktreeRoot, resolved)
	}
	return sameFilePath(resolved, filepath.Join(commonDir, "config"))
}

func inspectOriginForUpdate(ctx context.Context, dir, target string) (gitOriginSnapshot, error) {
	if !safeOriginRemote(target) {
		return gitOriginSnapshot{}, errors.New(config.Text("remote.rebind_origin_server_unsafe"))
	}
	worktreeRoot, mainWorktree, commonDir, err := resolveGitWorktree(ctx, dir)
	if err != nil {
		return gitOriginSnapshot{}, err
	}
	urlEntries, err := readGitConfigEntries(ctx, dir, "remote.origin.url")
	if err != nil {
		return gitOriginSnapshot{}, err
	}
	if len(urlEntries) == 0 {
		return gitOriginSnapshot{}, errors.New(config.Text("remote.rebind_origin_missing"))
	}
	if len(urlEntries) > 1 {
		return gitOriginSnapshot{}, errors.New(config.Text("remote.rebind_origin_multiple"))
	}
	entry := urlEntries[0]
	if !isLocalRepoConfigOrigin(worktreeRoot, commonDir, entry.Scope, entry.Origin) {
		return gitOriginSnapshot{}, errors.New(config.Text("remote.rebind_origin_nonlocal_config"))
	}
	pushEntries, err := readGitConfigEntries(ctx, dir, "remote.origin.pushurl")
	if err != nil {
		return gitOriginSnapshot{}, err
	}
	if len(pushEntries) > 0 {
		return gitOriginSnapshot{}, errors.New(config.Text("remote.rebind_origin_pushurl"))
	}
	rawOrigin := entry.Value
	if hasControlRune(rawOrigin) {
		return gitOriginSnapshot{}, ErrUnsafeOrigin
	}
	displayOrigin := NormalizeGitRemote(rawOrigin)
	if !safeOriginRemote(displayOrigin) {
		return gitOriginSnapshot{}, ErrUnsafeOrigin
	}
	fetchURLs, err := readGitRemoteURLs(ctx, dir, false)
	if err != nil {
		return gitOriginSnapshot{}, err
	}
	if len(fetchURLs) != 1 {
		return gitOriginSnapshot{}, errors.New(config.Text("remote.rebind_origin_multiple"))
	}
	pushURLs, err := readGitRemoteURLs(ctx, dir, true)
	if err != nil {
		return gitOriginSnapshot{}, err
	}
	if len(pushURLs) != 1 {
		return gitOriginSnapshot{}, errors.New(config.Text("remote.rebind_origin_pushurl"))
	}
	if fetchURLs[0] != rawOrigin || pushURLs[0] != rawOrigin {
		return gitOriginSnapshot{}, errors.New(config.Text("remote.rebind_origin_rewrite"))
	}
	insteadOf, pushInsteadOf, err := readGitURLRewrites(ctx, dir)
	if err != nil {
		return gitOriginSnapshot{}, err
	}
	if urlWouldBeRewritten(target, insteadOf, pushInsteadOf) {
		return gitOriginSnapshot{}, errors.New(config.Text("remote.rebind_origin_rewrite"))
	}
	return gitOriginSnapshot{
		WorktreeRoot:  worktreeRoot,
		MainWorktree:  mainWorktree,
		CommonDir:     commonDir,
		RawURL:        rawOrigin,
		DisplayOrigin: displayOrigin,
	}, nil
}

func updateGitOriginExact(ctx context.Context, worktreeRoot, commonDir, oldRawURL, target string) error {
	oldRegex := "^" + regexp.QuoteMeta(oldRawURL) + "$"
	res, err := runGitRaw(ctx, worktreeRoot, "remote", "set-url", "--", "origin", target, oldRegex)
	if err != nil {
		if cancelled(ctx) {
			return ctx.Err()
		}
		return newGitTransportError(err)
	}
	if res.Code != 0 || res.Overflow {
		entries, checkErr := readGitConfigEntries(ctx, worktreeRoot, "remote.origin.url")
		if checkErr == nil && (len(entries) != 1 || entries[0].Value != oldRawURL || !isLocalRepoConfigOrigin(worktreeRoot, commonDir, entries[0].Scope, entries[0].Origin)) {
			return errOriginDriftedDuringWrite
		}
		diag := gitDiagnostic(res.Stderr)
		if diag == "" {
			return errors.New(config.Text("remote.git_unverified"))
		}
		return errors.New(diag)
	}
	return verifyGitOriginAfterUpdate(ctx, worktreeRoot, commonDir, target)
}

func verifyGitOriginAfterUpdate(ctx context.Context, worktreeRoot, commonDir, target string) error {
	urlEntries, err := readGitConfigEntries(ctx, worktreeRoot, "remote.origin.url")
	if err != nil {
		return err
	}
	if len(urlEntries) != 1 || !isLocalRepoConfigOrigin(worktreeRoot, commonDir, urlEntries[0].Scope, urlEntries[0].Origin) || urlEntries[0].Value != target {
		return errors.New(config.Text("remote.rebind_origin_verify_failed"))
	}
	pushEntries, err := readGitConfigEntries(ctx, worktreeRoot, "remote.origin.pushurl")
	if err != nil {
		return err
	}
	if len(pushEntries) != 0 {
		return errors.New(config.Text("remote.rebind_origin_verify_failed"))
	}
	fetchURLs, err := readGitRemoteURLs(ctx, worktreeRoot, false)
	if err != nil {
		return err
	}
	pushURLs, err := readGitRemoteURLs(ctx, worktreeRoot, true)
	if err != nil {
		return err
	}
	if len(fetchURLs) != 1 || fetchURLs[0] != target || len(pushURLs) != 1 || pushURLs[0] != target {
		return errors.New(config.Text("remote.rebind_origin_verify_failed"))
	}
	return nil
}

func originRecoveryCommand(o rebindOptions, worktreeRoot string) string {
	if !o.explicitPath {
		return "kander project rebind --update-origin"
	}
	return "kander project rebind --update-origin " + shellQuoteArg(cmp.Or(worktreeRoot, o.dir))
}

func describeRecheckFailure(err error) (code, detail string) {
	code, msg := command.Describe(err)
	detail = strings.TrimSpace(msg)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status != 0 && strings.TrimSpace(apiErr.Message) == "" {
		base := strings.TrimRight(detail, ":： ")
		if base != "" {
			detail = fmt.Sprintf("%s (HTTP %d)", base, apiErr.Status)
		} else {
			detail = fmt.Sprintf("HTTP %d", apiErr.Status)
		}
	}
	return code, cmp.Or(detail, config.Text("remote.git_unverified"))
}

func isUncertainServerError(err error) bool {
	if err == nil {
		return false
	}
	return client.IsUnreachable(err) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, io.EOF)
}

func runProjectRebindUpdateOrigin(o rebindOptions) error {
	ctx, cancel := commandContext()
	defer cancel()
	if _, _, _, err := resolveGitWorktree(ctx, o.dir); err != nil {
		return fail(err)
	}
	cfg, err := config.LoadFor(o.dir)
	if err != nil {
		return fail(err)
	}
	if err := RequireBinding(cfg); err != nil {
		return fail(err)
	}
	if !api.ValidProjectID(cfg.Project.ID) {
		return fail(command.Coded(CodeProjectIDRequired, errors.New(config.Text("remote.rebind_origin_project_id_required"))))
	}
	home, err := Home()
	if err != nil {
		return fail(err)
	}
	result, err := executeRebindUpdateOrigin(ctx, home, cfg, o)
	if err != nil {
		return fail(unreachableWithSources(err, cfg, o.dir))
	}
	return result.report()
}

func executeRebindUpdateOrigin(ctx context.Context, home string, cfg *config.Config, o rebindOptions) (rebindResult, error) {
	serverURL := config.ServerURL(cfg)
	lookup := LookupProjectByIDReadOnly(ctx, home, serverURL, cfg.Project.ID)
	guard := NewProjectChangeGuard()
	info := lookup.Project

	var target string
	var serverNeedsWrite bool
	mode := clientprojectchange.ModeLocalSync
	if o.remoteGiven {
		target = o.remote
		if lookup.Status == ProjectLookupReadable && info.Remote != "" && info.Remote != target {
			serverNeedsWrite = true
			mode = clientprojectchange.ModeServerThenLocal
		}
	}

	if err := guard.Inspect(mode, cfg.Project.ID, lookup); err != nil {
		return rebindResult{}, err
	}
	known := KnownProjectBinding{
		ServerURL:   serverURL,
		ProjectID:   cfg.Project.ID,
		ProjectName: cfg.Project.Name,
	}
	if err := guard.VerifySameServer(known, info, lookup.ServerURL, false, false); err != nil {
		return rebindResult{}, err
	}
	if info.Remote == "" {
		return rebindResult{}, errors.New(config.Text("remote.rebind_project_unbound"))
	}
	if !o.remoteGiven {
		if api.IsLocalRemote(info.Remote) {
			return rebindResult{}, errors.New(config.Text("remote.rebind_origin_server_local", info.Name, info.ID))
		}
		if !safeOriginRemote(info.Remote) {
			return rebindResult{}, errors.New(config.Text("remote.rebind_origin_server_unsafe"))
		}
		target = info.Remote
	} else if !api.IsLocalRemote(info.Remote) && !safeOriginRemote(info.Remote) {
		return rebindResult{}, errors.New(config.Text("remote.rebind_origin_server_unsafe"))
	}

	gitSnap, err := inspectOriginForUpdate(ctx, o.dir, target)
	if err != nil {
		return rebindResult{}, err
	}

	originNeedsWrite := gitSnap.DisplayOrigin != target
	oldServerRemote := info.Remote

	if !serverNeedsWrite && !originNeedsWrite {
		guard.MarkUnchanged(true)
		serverChanged := false
		originChanged := false
		res := rebindResult{
			ProjectID:     info.ID,
			ProjectName:   info.Name,
			ServerURL:     lookup.ServerURL,
			OldRemote:     oldServerRemote,
			Remote:        info.Remote,
			Binding:       bindingKind(info.Remote),
			Unchanged:     true,
			ServerChanged: &serverChanged,
			OriginChanged: &originChanged,
			OriginSync: &originSyncResult{
				Directory: gitSnap.WorktreeRoot,
				OldOrigin: gitSnap.DisplayOrigin,
				Origin:    gitSnap.DisplayOrigin,
				Updated:   false,
				Unchanged: true,
			},
		}
		reg, regErr := registerOriginCheckout(ctx, home, lookup.ServerURL, info, target, gitSnap.DisplayOrigin, o, gitSnap.WorktreeRoot, true)
		res.Registration = reg
		return res, regErr
	}

	serverLine := config.Text("remote.rebind_origin_unchanged_value", ReadableBinding(info.Remote))
	if serverNeedsWrite {
		serverLine = config.Text("remote.rebind_origin_change_pair", ReadableBinding(info.Remote), ReadableBinding(target))
	}
	originLine := config.Text("remote.rebind_origin_unchanged_value", gitSnap.DisplayOrigin)
	if originNeedsWrite {
		originLine = config.Text("remote.rebind_origin_change_pair", gitSnap.DisplayOrigin, target)
	}
	confirmKey := "remote.rebind_origin_confirm_local"
	switch {
	case serverNeedsWrite && originNeedsWrite:
		confirmKey = "remote.rebind_origin_confirm_both"
	case serverNeedsWrite && !originNeedsWrite:
		confirmKey = "remote.rebind_confirm"
	}

	if err := guard.Authorize(ctx, ProjectChangePrompt{
		Yes:              o.yes,
		NeedsYesText:     config.Text("remote.rebind_needs_yes"),
		ConfirmText:      config.Text(confirmKey),
		EmitPreviewOnYes: true,
		BeforePreview: func() error {
			if serverNeedsWrite {
				repoBinding, repoErr := ResolveRepositoryBinding(ctx, home, o.dir, true)
				if repoErr != nil && !errors.Is(repoErr, ErrUnsafeOrigin) {
					return repoErr
				}
				if info.Policy != nil {
					config.ApplyServerPolicy(cfg, PolicySnapshot(*info.Policy))
				}
				rebindWarnings(ctx, o.dir, repoBinding.Local, info.Remote, target, cfg.Git.BranchMode)
			}
			remark("binding_change", config.Text("remote.rebind_origin_preview", gitSnap.WorktreeRoot, serverLine, originLine))
			return nil
		},
	}); err != nil {
		return rebindResult{}, err
	}

	if !o.yes {
		var renewCancel context.CancelFunc
		ctx, renewCancel = servicectl.FreshTimeoutContext(ctx, 2*time.Minute)
		defer renewCancel()
	}

	checkCheckoutBaseline := func(checkCtx context.Context) (identityOK, baselineOK bool) {
		curCfg, cfgErr := config.LoadFor(o.dir)
		if cfgErr != nil {
			return false, false
		}
		identityOK = sameServer(config.ServerURL(curCfg), serverURL) &&
			curCfg.Project.ID == cfg.Project.ID &&
			curCfg.Project.Name == cfg.Project.Name
		curGit, gitErr := inspectOriginForUpdate(checkCtx, o.dir, target)
		if gitErr != nil {
			return identityOK, false
		}
		baselineOK = sameFilePath(curGit.CommonDir, gitSnap.CommonDir) && curGit.RawURL == gitSnap.RawURL
		return identityOK, baselineOK
	}

	serverChanged := false
	if serverNeedsWrite {
		idOK, baseOK := checkCheckoutBaseline(ctx)
		if err := guard.BeginServerWrite(ctx, idOK, baseOK); err != nil {
			if code, _ := command.Describe(err); code == CodeProjectChangeDrifted {
				return rebindResult{}, command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("remote.rebind_origin_drifted")))
			}
			return rebindResult{}, err
		}
		clientID, err := ClientID(home)
		if err != nil {
			return rebindResult{}, err
		}
		c, err := client.New(lookup.ServerURL, clientID)
		if err != nil {
			return rebindResult{}, err
		}
		bound, rebindErr := c.Project(info.ID).Rebind(ctx, client.NewKey(), api.ProjectBindingUpdate{
			ExpectedRemote: info.Remote,
			Remote:         target,
		})
		accepted := rebindErr == nil && bound.ID == info.ID && bound.Remote == target
		if commitErr := guard.CommitServerWrite(accepted, rebindErr); commitErr != nil {
			if isUncertainServerError(commitErr) {
				return rebindResult{}, fmt.Errorf("%s: %w", config.Text("remote.rebind_origin_server_uncertain"), commitErr)
			}
			return rebindResult{}, commitErr
		}
		info = bound
		serverChanged = true
	}

	recoveryCmd := originRecoveryCommand(o, gitSnap.WorktreeRoot)
	var writeAttempted bool
	var writeErrDetail error
	recheckBeforeLocal := func(checkCtx context.Context) (bool, bool, error) {
		live := LookupProjectByIDReadOnly(checkCtx, home, serverURL, cfg.Project.ID)
		if live.Status != ProjectLookupReadable {
			if live.Err != nil {
				return false, false, live.Err
			}
			return false, false, errors.New(config.Text("remote.rebind_origin_drifted"))
		}
		idOK, baseOK := checkCheckoutBaseline(checkCtx)
		serverMatches := live.Project.ID == cfg.Project.ID &&
			live.Project.Name == cfg.Project.Name &&
			live.Project.Remote == target
		return idOK && serverMatches, baseOK, nil
	}

	var targets []LocalSyncTarget
	if originNeedsWrite {
		targets = []LocalSyncTarget{{
			Label: "git-origin",
			Write: func() error {
				writeAttempted = true
				err := updateGitOriginExact(ctx, gitSnap.WorktreeRoot, gitSnap.CommonDir, gitSnap.RawURL, target)
				writeErrDetail = err
				return err
			},
		}}
	}

	if _, err := guard.ExecuteLocalWrites(ctx, recheckBeforeLocal, targets); err != nil {
		if !serverChanged && cancelled(ctx) {
			return rebindResult{}, ctx.Err()
		}
		if errors.Is(writeErrDetail, errOriginDriftedDuringWrite) {
			if serverChanged {
				return rebindResult{}, command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("remote.rebind_origin_drifted_after_server", info.Name, target, recoveryCmd)))
			}
			return rebindResult{}, command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("remote.rebind_origin_drifted")))
		}
		code, _ := command.Describe(err)
		if code == CodeProjectChangeDrifted {
			if serverChanged {
				return rebindResult{}, command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("remote.rebind_origin_drifted_after_server", info.Name, target, recoveryCmd)))
			}
			return rebindResult{}, command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("remote.rebind_origin_drifted")))
		}
		if !writeAttempted {
			recheckCode, detail := describeRecheckFailure(err)
			var message string
			switch {
			case !serverChanged:
				message = config.Text("remote.rebind_origin_local_recheck_failed", detail, recoveryCmd)
			case !originNeedsWrite:
				message = config.Text("remote.rebind_origin_recheck_failed_aligned", info.Name, target, detail, recoveryCmd)
			default:
				message = config.Text("remote.rebind_origin_recheck_failed", info.Name, target, detail, recoveryCmd)
			}
			return rebindResult{}, &command.Failure{Code: recheckCode, Message: message, Err: err}
		}
		detail := cmp.Or(err.Error(), config.Text("remote.git_unverified"))
		if writeErrDetail != nil {
			detail = writeErrDetail.Error()
		}
		if serverChanged {
			return rebindResult{}, command.Coded(CodeProjectLocalSyncFailed, errors.New(config.Text("remote.rebind_origin_partial_failed", info.Name, target, gitSnap.WorktreeRoot, detail, recoveryCmd)))
		}
		return rebindResult{}, command.Coded(CodeProjectLocalSyncFailed, errors.New(config.Text("remote.rebind_origin_write_failed", gitSnap.WorktreeRoot, detail, recoveryCmd)))
	}

	originChanged := originNeedsWrite
	finalOrigin := gitSnap.DisplayOrigin
	if originChanged {
		finalOrigin = target
	}
	res := rebindResult{
		ProjectID:     info.ID,
		ProjectName:   info.Name,
		ServerURL:     lookup.ServerURL,
		OldRemote:     oldServerRemote,
		Remote:        info.Remote,
		Binding:       bindingKind(info.Remote),
		Unchanged:     !serverChanged && !originChanged,
		ServerChanged: &serverChanged,
		OriginChanged: &originChanged,
		OriginSync: &originSyncResult{
			Directory: gitSnap.WorktreeRoot,
			OldOrigin: gitSnap.DisplayOrigin,
			Origin:    finalOrigin,
			Updated:   originChanged,
			Unchanged: !originChanged,
		},
	}
	reg, regErr := registerOriginCheckout(ctx, home, lookup.ServerURL, info, target, finalOrigin, o, gitSnap.WorktreeRoot, false)
	res.Registration = reg
	return res, regErr
}

func registerOriginCheckout(ctx context.Context, home, serverURL string, info api.Project, target, origin string, o rebindOptions, worktreeRoot string, askIfChanging bool) (*registrationResult, error) {
	if !o.explicitPath {
		return nil, nil
	}
	root, ok := RegistrationRoot(o.dir)
	if ok && origin != target {
		return &registrationResult{Skipped: config.Text("remote.rebind_registration_skipped", o.dir)}, nil
	}
	recoveryCmd := originRecoveryCommand(o, worktreeRoot)
	if ok {
		wanted := ProjectRegistration{ServerURL: serverURL, ProjectID: info.ID, Project: info.Name, Root: root}
		if _, err := registrationConfig(wanted); err != nil {
			return &registrationResult{Skipped: err.Error()}, nil
		}
		record, err := ReadHostRecord(home)
		if err != nil {
			return nil, command.Coded(CodeProjectLocalSyncFailed, errors.New(config.Text("remote.rebind_origin_registration_failed", info.Name, ReadableBinding(info.Remote), err.Error(), recoveryCmd)))
		}
		known, _ := record.Registration(serverURL, info.ID)
		if known.Root == root && known.Project == info.Name {
			return &registrationResult{Root: root}, nil
		}
		if askIfChanging {
			if err := confirmProjectAction(
				ctx,
				ProjectChangePrompt{
					Yes:          o.yes,
					NeedsYesText: config.Text("remote.rebind_needs_yes"),
					PreviewCode:  "host_registration_change",
					PreviewText:  config.Text("remote.rebind_registration_preview", info.Name, cmp.Or(known.Root, "-"), root),
					ConfirmText:  config.Text("remote.rebind_registration_confirm"),
				},
				permitLocalPrompt,
				confirmLocalPrompt,
			); err != nil {
				return nil, err
			}
		}
	}
	registration, err := registerCheckout(home, serverURL, info, o.dir)
	if err != nil {
		return nil, command.Coded(CodeProjectLocalSyncFailed, errors.New(config.Text("remote.rebind_origin_registration_failed", info.Name, ReadableBinding(info.Remote), err.Error(), recoveryCmd)))
	}
	return &registration, nil
}
