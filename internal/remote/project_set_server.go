package remote

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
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
)

const (
	CodeProjectRegistrationConflict = "project_registration_conflict"
	CodeProjectLocalBusy            = "project_local_busy"
)

type setServerOptions struct {
	newServerURL    string
	expectCreatedAt *time.Time
	yes             bool
}

type setServerResult struct {
	ProjectID       string `json:"project_id"`
	ProjectName     string `json:"project_name"`
	OldServerURL    string `json:"old_server_url"`
	NewServerURL    string `json:"new_server_url"`
	ProjectRoot     string `json:"project_root"`
	OverlayPath     string `json:"overlay_path"`
	Unchanged       bool   `json:"unchanged"`
	OldServerStatus string `json:"old_server_status"`
	ContinuityProof string `json:"continuity_proof,omitempty"`
	PolicySynced    bool   `json:"policy_synced"`
	HostUpdated     bool   `json:"host_updated"`
	OverlayUpdated  bool   `json:"overlay_updated"`
}

type setServerBlocker struct {
	Kind        string
	ServerURL   string
	TaskID      string
	ExecutionID string
	Detail      string
}

type setServerHooks struct {
	afterConfirm     func() error
	writePolicyCache func(ctx context.Context, home, serverURL, projectID string, snapshot config.PolicySnapshot) error
	writeHostRecord  func(home string, change func(*HostRecord) error) error
	writeOverlay     func(path string, overlay, baseline map[string]any) (string, error)
}

var (
	errSetServerStepSkipped = errors.New("skipped after prior write failure")
	setServerProbeTimeout   = 2 * time.Minute
	setServerWriteTimeout   = 2 * time.Minute
	setServerSignalContext  = func() (context.Context, context.CancelFunc) {
		return signal.NotifyContext(context.Background(), os.Interrupt)
	}
)

func newProjectSetServerCommand() *cobra.Command {
	var rawCreatedAt string
	var yes bool
	var normalizedURL string
	var parsedCreatedAt *time.Time
	c := command.RequireProject(&cobra.Command{
		Use: "set-server <URL>",
		Args: func(c *cobra.Command, args []string) error {
			if err := command.Args(1, 1)(c, args); err != nil {
				return err
			}
			var err error
			normalizedURL, err = validateSetServerURL(args[0])
			return err
		},
		PreRunE: func(c *cobra.Command, _ []string) error {
			parsedCreatedAt = nil
			if c.Flags().Changed("expect-created-at") {
				parsed, err := parseExpectCreatedAt(rawCreatedAt)
				if err != nil {
					return err
				}
				parsedCreatedAt = &parsed
			}
			return nil
		},
	})
	c.RunE = func(_ *cobra.Command, _ []string) error {
		return runProjectSetServer(setServerOptions{
			newServerURL:    normalizedURL,
			expectCreatedAt: parsedCreatedAt,
			yes:             yes,
		})
	}
	command.OnceNonEmpty(c.Flags(), &rawCreatedAt, "expect-created-at", "")
	c.Flags().BoolVar(&yes, "yes", false, "")
	return c
}

func validateSetServerURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n\x00?#") {
		return "", command.Usage("project.set_server_invalid_url")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return "", command.Usage("project.set_server_invalid_url")
	}
	if strings.Contains(u.Host, "@") {
		return "", command.Usage("project.set_server_invalid_url")
	}
	if port := u.Port(); port != "" {
		if _, err := net.LookupPort("tcp", port); err != nil {
			return "", command.Usage("project.set_server_invalid_url")
		}
	}
	normalized := strings.TrimRight(u.String(), "/")
	check, err := url.Parse(normalized)
	if err != nil || (check.Scheme != "http" && check.Scheme != "https") || check.Host == "" || check.User != nil || check.ForceQuery || check.RawQuery != "" || check.Fragment != "" {
		return "", command.Usage("project.set_server_invalid_url")
	}
	return normalized, nil
}

func parseExpectCreatedAt(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, command.Usage("project.set_server_invalid_created_at")
	}
	parsed, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil || parsed.IsZero() {
		return time.Time{}, command.Usage("project.set_server_invalid_created_at")
	}
	return parsed.UTC(), nil
}

func runProjectSetServer(o setServerOptions) error {
	ctx, stop := setServerSignalContext()
	defer stop()
	result, err := executeProjectSetServer(ctx, o, setServerHooks{})
	if err != nil {
		return fail(err)
	}
	return result.report()
}

func resolveSetServerMainWorktree(ctx context.Context, dir string) (string, error) {
	mainRoot, ok := RegistrationRoot(dir)
	if !ok {
		return "", command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.set_server_requires_git")))
	}
	topCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := gitProcess(topCtx, "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.set_server_requires_git")))
	}
	top := strings.TrimSpace(string(out))
	if top == "" || !sameDirectory(top, mainRoot) {
		return "", command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.set_server_requires_main_worktree", mainRoot)))
	}
	return mainRoot, nil
}

func executeProjectSetServer(ctx context.Context, o setServerOptions, hooks setServerHooks) (setServerResult, error) {
	probeCtx, releaseProbe := context.WithTimeout(ctx, setServerProbeTimeout)
	defer releaseProbe()

	dir, err := os.Getwd()
	if err != nil {
		return setServerResult{}, err
	}
	mainRoot, err := resolveSetServerMainWorktree(probeCtx, dir)
	if err != nil {
		return setServerResult{}, err
	}
	location, err := config.ResolveOverlayLocation(mainRoot)
	if err != nil {
		return setServerResult{}, err
	}
	baseline, err := config.ReadOverlayFile(location.Path)
	if err != nil {
		return setServerResult{}, err
	}
	scopeRaw, err := config.LoadScopeDocument(false)
	if err != nil {
		return setServerResult{}, err
	}
	cfg, err := config.MergeOverlayOnRaw(scopeRaw, baseline)
	if err != nil {
		return setServerResult{}, err
	}
	if err := RequireBinding(cfg); err != nil {
		return setServerResult{}, err
	}
	projectID := cfg.Project.ID
	if !api.ValidProjectID(projectID) {
		return setServerResult{}, command.Coded(CodeProjectIDRequired, errors.New(config.Text("project.set_server_id_required")))
	}
	home, err := Home()
	if err != nil {
		return setServerResult{}, err
	}
	oldServerURL := config.ServerURL(cfg)
	repository, repoErr := ResolveRepositoryBinding(probeCtx, home, mainRoot, true)
	if repoErr != nil && !errors.Is(repoErr, ErrUnsafeOrigin) {
		return setServerResult{}, repoErr
	}
	known := KnownProjectBinding{
		ServerURL:   oldServerURL,
		ProjectID:   projectID,
		ProjectName: cfg.Project.Name,
		Repository:  repository,
	}

	targetLookup, ev := ProbeCrossServerContinuity(probeCtx, home, known, o.newServerURL, o.expectCreatedAt)
	if err := servicectl.CancelErr(probeCtx); err != nil {
		return setServerResult{}, err
	}
	if err := probeCtx.Err(); err != nil {
		return setServerResult{}, cmp.Or(targetLookup.Err, err)
	}
	releaseProbe()
	guard := NewProjectChangeGuard()
	if err := guard.Inspect(clientprojectchange.ModeLocalSync, projectID, targetLookup); err != nil {
		return setServerResult{}, err
	}
	if err := verifyCheckoutMatchesTargetRemote(repository, repoErr, targetLookup.Project); err != nil {
		return setServerResult{}, err
	}

	sameURL := sameServer(oldServerURL, o.newServerURL)
	oldServerStatus := "same_server"
	continuityProof := ""
	if sameURL {
		if err := guard.VerifySameServer(known, targetLookup.Project, targetLookup.ServerURL, false, true); err != nil {
			return setServerResult{}, localizeSameServerError(err, known, targetLookup.Project)
		}
	} else {
		verdict, err := guard.VerifyCrossServer(known, targetLookup.Project, ev)
		if err != nil {
			return setServerResult{}, localizeCrossServerError(err, known, targetLookup.Project, ev, verdict)
		}
		if verdict.OldServerStatus == clientprojectchange.OldServerReadable {
			oldServerStatus = "readable"
		} else {
			oldServerStatus = "offline"
		}
		continuityProof = continuityProofLabel(verdict)
	}

	hostRecord, err := ReadHostRecord(home)
	if err != nil {
		return setServerResult{}, err
	}
	if conflict, ok := findTargetRegistrationConflict(hostRecord, o.newServerURL, projectID, mainRoot); ok {
		return setServerResult{}, command.Coded(CodeProjectRegistrationConflict, errors.New(config.Text("project.set_server_registration_conflict", o.newServerURL, projectID, conflict.Root)))
	}

	sourceServerURLs := collectSourceServerURLs(hostRecord, oldServerURL, o.newServerURL, projectID, mainRoot)
	hostSnapshot := captureHostServerSnapshot(hostRecord, sourceServerURLs, o.newServerURL, projectID, cfg.Project.Name, mainRoot)
	needPolicyCache := targetLookup.Project.Policy != nil && config.ReadPolicyCache(home, o.newServerURL, projectID).Accepts(PolicySnapshot(*targetLookup.Project.Policy))
	needHostRecord := hostRecordNeedsServerSwitch(hostRecord, sourceServerURLs, o.newServerURL, projectID, cfg.Project.Name, mainRoot)
	nextOverlay := config.CloneOverlay(baseline)
	if !sameURL || oldServerURL != o.newServerURL {
		config.OverlaySet(nextOverlay, o.newServerURL, "server", "url")
		if !config.OverlayHas(nextOverlay, "project", "id") {
			config.OverlaySet(nextOverlay, projectID, "project", "id")
		}
	}
	needOverlay := !overlayMapsCanonicallyEqual(baseline, nextOverlay)

	result := setServerResult{
		ProjectID:       projectID,
		ProjectName:     cfg.Project.Name,
		OldServerURL:    oldServerURL,
		NewServerURL:    o.newServerURL,
		ProjectRoot:     mainRoot,
		OverlayPath:     location.Path,
		OldServerStatus: oldServerStatus,
		ContinuityProof: continuityProof,
	}

	if sameURL && !needPolicyCache && !needHostRecord && !needOverlay {
		guard.MarkUnchanged(true)
		result.Unchanged = true
		return result, nil
	}

	blockerURLs := append(slices.Clone(sourceServerURLs), o.newServerURL)
	blockers, err := inspectProjectLocalBlockers(home, blockerURLs, projectID)
	if err != nil {
		return setServerResult{}, err
	}
	if len(blockers) > 0 {
		return setServerResult{}, command.Coded(CodeProjectLocalBusy, errors.New(config.Text("project.set_server_local_busy", cfg.Project.Name, projectID, formatSetServerBlockers(blockers))))
	}

	authCtx, releaseAuth := servicectl.CancelOnlyContext(ctx)
	authErr := guard.Authorize(authCtx, ProjectChangePrompt{
		Yes:              o.yes,
		NeedsYesText:     config.Text("project.set_server_needs_yes"),
		PreviewCode:      "project_set_server",
		PreviewText:      config.Text("project.set_server_preview", cfg.Project.Name, projectID, oldServerURL, o.newServerURL, location.Path, filepath.Join(home, HostRecordName)),
		ConfirmText:      config.Text("project.set_server_confirm"),
		EmitPreviewOnYes: true,
	})
	releaseAuth()
	if authErr != nil {
		return setServerResult{}, authErr
	}

	writeCtx, releaseWriteBudget := freshSetServerWriteContext(ctx, setServerWriteTimeout)
	defer releaseWriteBudget()
	writeStepErr := func() error {
		if err := servicectl.CancelErr(ctx); err != nil {
			return err
		}
		return writeCtx.Err()
	}

	if hooks.afterConfirm != nil {
		if err := hooks.afterConfirm(); err != nil {
			return setServerResult{}, err
		}
	}

	latestPolicy := targetLookup.Project.Policy
	recheck := func(recheckCtx context.Context) (identityMatches, baselineMatches bool, err error) {
		if err := writeStepErr(); err != nil {
			return false, false, err
		}
		reTarget, reEv := ProbeCrossServerContinuity(recheckCtx, home, known, o.newServerURL, o.expectCreatedAt)
		if err := servicectl.CancelErr(ctx); err != nil {
			return false, false, err
		}
		if err := writeStepErr(); err != nil {
			return false, false, cmp.Or(reTarget.Err, err)
		}
		if reTarget.Status != ProjectLookupReadable || reTarget.Protocol < api.MinProtocolVersion {
			if reTarget.Status == ProjectLookupCancelled || reTarget.Status == ProjectLookupOffline || errors.Is(recheckCtx.Err(), context.DeadlineExceeded) {
				return false, false, cmp.Or(reTarget.Err, recheckCtx.Err())
			}
			return false, true, nil
		}
		reRepo, reRepoErr := ResolveRepositoryBinding(recheckCtx, home, mainRoot, true)
		if reRepoErr != nil && !errors.Is(reRepoErr, ErrUnsafeOrigin) {
			return false, false, reRepoErr
		}
		if verifyCheckoutMatchesTargetRemote(reRepo, reRepoErr, reTarget.Project) != nil {
			return false, true, nil
		}
		if !sameProjectIdentity(targetLookup.Project, reTarget.Project) {
			return false, true, nil
		}
		if !sameURL {
			reKnown := known
			reKnown.Repository = reRepo
			reVerdict := EvaluateCrossServerContinuity(reKnown, reTarget.Project, reEv)
			if !crossServerVerdictValid(reVerdict) {
				return false, true, nil
			}
		} else if reTarget.Project.Name != known.ProjectName {
			return false, true, nil
		}
		latestPolicy = reTarget.Project.Policy

		currentRecord, readErr := ReadHostRecord(home)
		if readErr != nil {
			return false, false, readErr
		}
		if conflict, ok := findTargetRegistrationConflict(currentRecord, o.newServerURL, projectID, mainRoot); ok {
			return false, false, command.Coded(CodeProjectRegistrationConflict, errors.New(config.Text("project.set_server_registration_conflict", o.newServerURL, projectID, conflict.Root)))
		}
		currentSnapshot := captureHostServerSnapshot(currentRecord, sourceServerURLs, o.newServerURL, projectID, cfg.Project.Name, mainRoot)
		if !hostServerSnapshotsEqual(hostSnapshot, currentSnapshot) {
			return true, false, nil
		}
		reBlockers, bErr := inspectProjectLocalBlockers(home, blockerURLs, projectID)
		if bErr != nil {
			return false, false, bErr
		}
		if len(reBlockers) > 0 {
			return false, false, command.Coded(CodeProjectLocalBusy, errors.New(config.Text("project.set_server_local_busy", cfg.Project.Name, projectID, formatSetServerBlockers(reBlockers))))
		}
		currentBaseline, oErr := config.ReadOverlayFile(location.Path)
		if oErr != nil {
			return false, false, oErr
		}
		if !overlayMapsCanonicallyEqual(currentBaseline, baseline) {
			return true, false, nil
		}
		if err := writeStepErr(); err != nil {
			return false, false, err
		}
		return true, true, nil
	}

	writePolicy := hooks.writePolicyCache
	if writePolicy == nil {
		writePolicy = storeTargetPolicyCache
	}
	writeHost := hooks.writeHostRecord
	if writeHost == nil {
		writeHost = UpdateHostRecord
	}
	writeOverlay := hooks.writeOverlay
	if writeOverlay == nil {
		writeOverlay = config.SaveOverlayIfUnchanged
	}

	var priorErr error
	var targets []LocalSyncTarget
	if needPolicyCache {
		targets = append(targets, LocalSyncTarget{
			Label: "policy_cache",
			Write: func() error {
				if err := writeStepErr(); err != nil {
					priorErr = err
					return err
				}
				if latestPolicy == nil {
					return nil
				}
				snapshot := PolicySnapshot(*latestPolicy)
				if err := writePolicy(writeCtx, home, o.newServerURL, projectID, snapshot); err != nil {
					priorErr = err
					return err
				}
				config.RememberServerPolicy(home, o.newServerURL, projectID, snapshot)
				result.PolicySynced = true
				return nil
			},
		})
	}
	if needHostRecord {
		targets = append(targets, LocalSyncTarget{
			Label: "host_registration",
			Write: func() error {
				if priorErr != nil {
					return errSetServerStepSkipped
				}
				if err := writeStepErr(); err != nil {
					priorErr = err
					return err
				}
				now := time.Now().UTC()
				if err := writeHost(home, func(r *HostRecord) error {
					if conflict, ok := findTargetRegistrationConflict(*r, o.newServerURL, projectID, mainRoot); ok {
						return command.Coded(CodeProjectRegistrationConflict, errors.New(config.Text("project.set_server_registration_conflict", o.newServerURL, projectID, conflict.Root)))
					}
					currentSnap := captureHostServerSnapshot(*r, sourceServerURLs, o.newServerURL, projectID, cfg.Project.Name, mainRoot)
					if !hostServerSnapshotsEqual(hostSnapshot, currentSnap) {
						return command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("project.set_server_drifted")))
					}
					if !applyHostServerSwitch(r, sourceServerURLs, o.newServerURL, projectID, cfg.Project.Name, mainRoot, now) {
						return errUnchanged
					}
					return nil
				}); err != nil && !errors.Is(err, errUnchanged) {
					priorErr = err
					return err
				}
				result.HostUpdated = true
				return nil
			},
		})
	}
	if needOverlay {
		targets = append(targets, LocalSyncTarget{
			Label: "project_overlay",
			Write: func() error {
				if priorErr != nil {
					return errSetServerStepSkipped
				}
				if err := writeStepErr(); err != nil {
					priorErr = err
					return err
				}
				if _, err := writeOverlay(location.Path, nextOverlay, baseline); err != nil {
					priorErr = err
					return err
				}
				result.OverlayUpdated = true
				return nil
			},
		})
	}

	outcome, err := guard.ExecuteLocalWrites(writeCtx, recheck, targets)
	if err != nil {
		return setServerResult{}, formatSetServerWriteError(err, outcome)
	}

	verifyPostWriteRegistration(writeCtx, home, o.newServerURL, projectID, cfg.Project.Name, mainRoot)
	return result, nil
}

func freshSetServerWriteContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if _, hasDeadline := parent.Deadline(); !hasDeadline {
		return context.WithTimeout(parent, timeout)
	}
	return servicectl.FreshTimeoutContext(parent, timeout)
}

func storeTargetPolicyCache(ctx context.Context, home, serverURL, projectID string, snapshot config.PolicySnapshot) error {
	lockCtx, cancel := context.WithTimeout(ctx, policyLockBudget(ctx))
	refresh, err := config.BeginPolicyRefresh(lockCtx, home, serverURL, projectID)
	cancel()
	if err != nil {
		return err
	}
	defer refresh.End()
	_, err = refresh.Store(snapshot)
	return err
}

func verifyPostWriteRegistration(ctx context.Context, home, serverURL, projectID, projectName, mainRoot string) {
	clientID, err := existingClientID(home)
	if err != nil {
		return
	}
	c, err := client.New(serverURL, cmp.Or(clientID, client.NewKey()))
	if err != nil {
		return
	}
	reg := ProjectRegistration{ServerURL: serverURL, ProjectID: projectID, Project: projectName, Root: mainRoot}
	if err := CheckRegistration(ctx, c, reg, home); err != nil && !RegistrationUndecided(ctx, err) {
		remark("host_registration_check_failed", config.Text("project.set_server_registration_recheck_failed", projectName, serverURL, err.Error()))
	}
}

func verifyCheckoutMatchesTargetRemote(repository RepositoryBinding, repoErr error, target api.Project) error {
	if target.Remote == "" {
		return command.Coded(api.CodeProjectMismatch, errors.New(config.Text("project.set_server_binding_mismatch", ReadableBinding(target.Remote))))
	}
	if api.IsLocalRemote(target.Remote) {
		if repository.Local == "" || repository.Local != target.Remote {
			return command.Coded(api.CodeProjectMismatch, errors.New(config.Text("project.set_server_binding_mismatch", ReadableBinding(target.Remote))))
		}
		return nil
	}
	if errors.Is(repoErr, ErrUnsafeOrigin) {
		return repoErr
	}
	if repository.Origin == "" || NormalizeGitRemote(repository.Origin) != canonicalRemoteValue(target.Remote) {
		return command.Coded(api.CodeProjectMismatch, errors.New(config.Text("project.set_server_binding_mismatch", ReadableBinding(target.Remote))))
	}
	return nil
}

func localizeSameServerError(err error, known KnownProjectBinding, target api.Project) error {
	if api.IsCode(err, api.CodeProjectMismatch) && target.Name != known.ProjectName {
		return command.Coded(api.CodeProjectMismatch, errors.New(config.Text("project.set_server_name_mismatch", known.ProjectName, target.Name)))
	}
	return err
}

func localizeCrossServerError(err error, known KnownProjectBinding, target api.Project, ev CrossServerEvidenceInput, verdict ContinuityVerdict) error {
	code, _ := command.Describe(err)
	switch code {
	case CodeProjectOldServerRefused:
		detail := ""
		if ev.OldLookup != nil && ev.OldLookup.Err != nil {
			detail = ev.OldLookup.Err.Error()
		}
		return command.Coded(CodeProjectOldServerRefused, errors.New(config.Text("project.set_server_old_refused", known.ServerURL, cmp.Or(detail, err.Error()))))
	case api.CodeProjectMismatch:
		if !verdict.NameMatches {
			got := target.Name
			if ev.OldLookup != nil && ev.OldLookup.Status == ProjectLookupReadable && ev.OldLookup.Project.Name != known.ProjectName {
				got = ev.OldLookup.Project.Name
			}
			return command.Coded(api.CodeProjectMismatch, errors.New(config.Text("project.set_server_name_mismatch", known.ProjectName, got)))
		}
		return command.Coded(api.CodeProjectMismatch, errors.New(config.Text("project.set_server_binding_mismatch", ReadableBinding(target.Remote))))
	case CodeProjectEvidenceConflict:
		return command.Coded(CodeProjectEvidenceConflict, errors.New(config.Text("project.set_server_evidence_conflict", known.ProjectName, known.ProjectID)))
	case CodeProjectEvidenceMissing:
		if verdict.OldServerStatus == clientprojectchange.OldServerReadable {
			return command.Coded(CodeProjectEvidenceMissing, errors.New(config.Text("project.set_server_evidence_missing_online", known.ProjectName, known.ProjectID)))
		}
		cacheState := config.Text("project.set_server_cache_missing")
		if ev.OldPolicyCache != nil {
			switch ev.OldPolicyCache.Status {
			case config.PolicyCacheUnset:
				cacheState = config.Text("project.set_server_cache_unset")
			case config.PolicyCacheInvalid:
				cacheState = config.Text("project.set_server_cache_invalid")
			}
		}
		return command.Coded(CodeProjectEvidenceMissing, errors.New(config.Text("project.set_server_evidence_missing_offline", known.ServerURL, cacheState)))
	default:
		return err
	}
}

func continuityProofLabel(v ContinuityVerdict) string {
	created := v.CreatedEvidence == clientprojectchange.EvidenceMatched
	epoch := v.EpochEvidence == clientprojectchange.EvidenceMatched
	switch {
	case created && epoch:
		return "created_at+policy_epoch"
	case created:
		return "created_at"
	case epoch:
		return "policy_epoch"
	default:
		return ""
	}
}

func sameProjectIdentity(a, b api.Project) bool {
	if a.ID != b.ID || a.Name != b.Name || canonicalRemoteValue(a.Remote) != canonicalRemoteValue(b.Remote) {
		return false
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return false
	}
	return policyEpochOf(a.Policy) == policyEpochOf(b.Policy)
}

func policyEpochOf(p *api.ProjectPolicy) string {
	if p == nil {
		return ""
	}
	return p.Epoch
}

func crossServerVerdictValid(v ContinuityVerdict) bool {
	if v.OldServerStatus == clientprojectchange.OldServerRefused || !v.NameMatches || !v.BindingMatches {
		return false
	}
	if v.CreatedEvidence == clientprojectchange.EvidenceConflict || v.EpochEvidence == clientprojectchange.EvidenceConflict {
		return false
	}
	return v.CreatedEvidence == clientprojectchange.EvidenceMatched || v.EpochEvidence == clientprojectchange.EvidenceMatched
}

func overlayMapsCanonicallyEqual(a, b map[string]any) bool {
	ab, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ab) == string(bb)
}

func formatSetServerWriteError(err error, outcome LocalSyncOutcome) error {
	code, _ := command.Describe(err)
	if code == CodeProjectChangeDrifted {
		return command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("project.set_server_drifted")))
	}
	if len(outcome.Failed) == 0 {
		return err
	}
	if len(outcome.Succeeded) == 0 && len(outcome.Failed) > 0 {
		if errors.Is(outcome.Failed[0].Err, context.Canceled) {
			return outcome.Failed[0].Err
		}
		firstCode, _ := command.Describe(outcome.Failed[0].Err)
		if firstCode == CodeProjectChangeDrifted || firstCode == CodeProjectRegistrationConflict {
			return outcome.Failed[0].Err
		}
		if strings.Contains(outcome.Failed[0].Err.Error(), config.Text("config.configuration_changed_while_editing")) {
			return command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("project.set_server_drifted")))
		}
	}
	completed := config.Text("project.set_server_none")
	if len(outcome.Succeeded) > 0 {
		completed = strings.Join(outcome.Succeeded, ", ")
	}
	var failedParts []string
	for _, f := range outcome.Failed {
		if errors.Is(f.Err, errSetServerStepSkipped) {
			failedParts = append(failedParts, fmt.Sprintf("%s (%s)", f.Label, config.Text("project.set_server_step_skipped")))
		} else {
			failedParts = append(failedParts, fmt.Sprintf("%s (%s)", f.Label, f.Err.Error()))
		}
	}
	return command.Coded(CodeProjectLocalSyncFailed, errors.New(config.Text("project.set_server_partial_failed", completed, strings.Join(failedParts, "; "))))
}

func (r setServerResult) report() error {
	if command.JSON() {
		return emitResult(r)
	}
	if r.Unchanged {
		fmt.Fprintln(stdout, config.Text("project.set_server_unchanged", r.ProjectName, r.ProjectID, r.NewServerURL))
		return nil
	}
	fmt.Fprintln(stdout, config.Text("project.set_server_done", r.ProjectName, r.ProjectID, r.OldServerURL, r.NewServerURL))
	return nil
}
