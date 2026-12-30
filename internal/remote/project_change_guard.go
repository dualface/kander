package remote

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientprojectchange"
)

const (
	CodeProjectIDRequired       = "project_id_required"
	CodeProjectEvidenceMissing  = "project_evidence_missing"
	CodeProjectEvidenceConflict = "project_evidence_conflict"
	CodeProjectOldServerRefused = "project_old_server_refused"
	CodeProjectChangeDrifted    = "project_change_drifted"
	CodeProjectChangeRefused    = "project_change_refused"
	CodeProjectLocalSyncFailed  = codeProjectLocalSyncFailed
)

type ProjectLookupStatus int

const (
	ProjectLookupReadable ProjectLookupStatus = iota
	ProjectLookupOffline
	ProjectLookupInvalidID
	ProjectLookupProtocolIncompatible
	ProjectLookupNotFound
	ProjectLookupInvalidResponse
	ProjectLookupCancelled
	ProjectLookupError
)

type ProjectLookupResult struct {
	Status    ProjectLookupStatus
	ServerURL string
	Project   api.Project
	Protocol  int
	Err       error
}

func classifyProjectLookupError(ctx context.Context, err error) ProjectLookupStatus {
	switch {
	case cancelled(ctx):
		return ProjectLookupCancelled
	case api.IsCode(err, api.CodeProtocolIncompatible):
		return ProjectLookupProtocolIncompatible
	case api.IsCode(err, api.CodeNotFound):
		return ProjectLookupNotFound
	case client.IsUnreachable(err):
		return ProjectLookupOffline
	default:
		return ProjectLookupError
	}
}

func fetchProjectByID(ctx context.Context, c *client.Client, projectID string, strictID bool) (api.Project, ProjectLookupStatus, error) {
	if projectID == "" || (strictID && !api.ValidProjectID(projectID)) {
		return api.Project{}, ProjectLookupInvalidID, command.Coded(CodeProjectIDRequired, errors.New(config.Text("project.guard_id_required")))
	}
	info, err := c.Project(projectID).Info(ctx)
	if err != nil {
		return api.Project{}, classifyProjectLookupError(ctx, err), err
	}
	idOK := info.ID != "" && info.ID == projectID && (!strictID || api.ValidProjectID(info.ID))
	nameOK := !strictID || api.ValidProjectName(info.Name)
	if !idOK || !nameOK {
		return api.Project{}, ProjectLookupInvalidResponse, &api.Error{
			Code:    api.CodeProjectMismatch,
			Message: config.Text("project.guard_invalid_identity", info.ID, info.Name, projectID),
		}
	}
	return info, ProjectLookupReadable, nil
}

func LookupProjectByIDReadOnly(ctx context.Context, home, serverURL, projectID string) ProjectLookupResult {
	normalizedURL := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if !api.ValidProjectID(projectID) {
		return ProjectLookupResult{
			Status:    ProjectLookupInvalidID,
			ServerURL: normalizedURL,
			Err:       command.Coded(CodeProjectIDRequired, errors.New(config.Text("project.guard_id_required"))),
		}
	}
	var clientID string
	if home != "" {
		known, err := existingClientID(home)
		if err != nil {
			return ProjectLookupResult{Status: ProjectLookupError, ServerURL: normalizedURL, Err: err}
		}
		clientID = known
	}
	c, err := client.New(normalizedURL, cmp.Or(clientID, client.NewKey()))
	if err != nil {
		return ProjectLookupResult{Status: ProjectLookupError, ServerURL: normalizedURL, Err: err}
	}
	if _, err := c.CheckCompatible(ctx); err != nil {
		return ProjectLookupResult{
			Status:    classifyProjectLookupError(ctx, err),
			ServerURL: c.ServerURL(),
			Protocol:  c.Protocol(),
			Err:       err,
		}
	}
	info, status, err := fetchProjectByID(ctx, c, projectID, true)
	return ProjectLookupResult{
		Status:    status,
		ServerURL: c.ServerURL(),
		Project:   info,
		Protocol:  c.Protocol(),
		Err:       err,
	}
}

type ProjectChangePrompt struct {
	Yes              bool
	NeedsYesText     string
	PreviewCode      string
	PreviewText      string
	ConfirmText      string
	EmitPreviewOnYes bool
	BeforePreview    func() error
}

func confirmProjectAction(
	ctx context.Context,
	prompt ProjectChangePrompt,
	permit func(yes, interactive bool) bool,
	confirm func(confirmed, notCancelled bool) bool,
) error {
	interactive := !prompt.Yes && policyInteractive()
	if !permit(prompt.Yes, interactive) {
		return command.Interactive(prompt.NeedsYesText)
	}
	if prompt.BeforePreview != nil {
		if err := prompt.BeforePreview(); err != nil {
			return err
		}
	}
	if prompt.PreviewText != "" && (!prompt.Yes || prompt.EmitPreviewOnYes) {
		remark(prompt.PreviewCode, prompt.PreviewText)
	}
	confirmed := confirmChange(ctx, prompt.ConfirmText, prompt.Yes)
	if !confirm(confirmed, !cancelled(ctx)) {
		return refusedChange(ctx, confirmed)
	}
	return nil
}

func permitLocalPrompt(yes, interactive bool) bool {
	return yes || interactive
}

func confirmLocalPrompt(confirmed, notCancelled bool) bool {
	return confirmed && notCancelled
}

type KnownProjectBinding struct {
	ServerURL      string
	ProjectID      string
	ProjectName    string
	Repository     RepositoryBinding
	ExpectedRemote string
}

type CrossServerEvidenceInput struct {
	OldLookup           *ProjectLookupResult
	OldPolicyCache      *config.PolicyCache
	KnownCreatedAt      time.Time
	KnownCreatedAtGiven bool
}

type ContinuityVerdict struct {
	OldServerStatus clientprojectchange.OldServer
	CreatedEvidence clientprojectchange.Evidence
	EpochEvidence   clientprojectchange.Evidence
	NameMatches     bool
	BindingMatches  bool
}

func canonicalRemoteValue(remote string) string {
	if remote == "" || api.IsLocalRemote(remote) {
		return remote
	}
	return NormalizeGitRemote(remote)
}

func remoteMatchesKnown(known KnownProjectBinding, targetRemote string, oldRemote *string) bool {
	canonicalTarget := canonicalRemoteValue(targetRemote)
	if oldRemote != nil && canonicalRemoteValue(*oldRemote) != canonicalTarget {
		return false
	}
	if known.ExpectedRemote != "" {
		return canonicalRemoteValue(known.ExpectedRemote) == canonicalTarget
	}
	hasLocalRepo := known.Repository.Origin != "" || known.Repository.Local != ""
	if !hasLocalRepo {
		return oldRemote != nil && canonicalRemoteValue(*oldRemote) == canonicalTarget
	}
	if canonicalTarget == "" {
		return false
	}
	if api.IsLocalRemote(canonicalTarget) {
		return known.Repository.Local != "" && known.Repository.Local == canonicalTarget
	}
	return known.Repository.Origin != "" && NormalizeGitRemote(known.Repository.Origin) == canonicalTarget
}

func EvaluateCrossServerContinuity(known KnownProjectBinding, target api.Project, ev CrossServerEvidenceInput) ContinuityVerdict {
	verdict := ContinuityVerdict{
		OldServerStatus: clientprojectchange.OldServerRefused,
		CreatedEvidence: clientprojectchange.EvidenceAbsent,
		EpochEvidence:   clientprojectchange.EvidenceAbsent,
	}
	var oldProject *api.Project
	if ev.OldLookup != nil {
		switch ev.OldLookup.Status {
		case ProjectLookupReadable:
			if api.ValidProjectID(ev.OldLookup.Project.ID) && ev.OldLookup.Project.ID == known.ProjectID {
				verdict.OldServerStatus = clientprojectchange.OldServerReadable
				oldCopy := ev.OldLookup.Project
				oldProject = &oldCopy
			}
		case ProjectLookupOffline:
			verdict.OldServerStatus = clientprojectchange.OldServerOffline
		default:
			verdict.OldServerStatus = clientprojectchange.OldServerRefused
		}
	}

	verdict.NameMatches = api.ValidProjectName(known.ProjectName) &&
		api.ValidProjectName(target.Name) &&
		target.Name == known.ProjectName &&
		(oldProject == nil || oldProject.Name == known.ProjectName)

	var oldRemote *string
	if oldProject != nil {
		r := oldProject.Remote
		oldRemote = &r
	}
	verdict.BindingMatches = remoteMatchesKnown(known, target.Remote, oldRemote)

	verdict.CreatedEvidence = evaluateCreatedAtEvidence(oldProject, target, ev.KnownCreatedAt, ev.KnownCreatedAtGiven)
	verdict.EpochEvidence = evaluatePolicyEpochEvidence(oldProject, target, ev.OldPolicyCache)
	return verdict
}

func evaluateCreatedAtEvidence(oldProject *api.Project, target api.Project, knownCreatedAt time.Time, knownGiven bool) clientprojectchange.Evidence {
	matched := false
	if oldProject != nil && !oldProject.CreatedAt.IsZero() {
		if target.CreatedAt.IsZero() || !oldProject.CreatedAt.Equal(target.CreatedAt) {
			return clientprojectchange.EvidenceConflict
		}
		matched = true
	}
	if knownGiven {
		if knownCreatedAt.IsZero() || target.CreatedAt.IsZero() || !knownCreatedAt.Equal(target.CreatedAt) {
			return clientprojectchange.EvidenceConflict
		}
		if oldProject != nil && !oldProject.CreatedAt.IsZero() && !knownCreatedAt.Equal(oldProject.CreatedAt) {
			return clientprojectchange.EvidenceConflict
		}
		matched = true
	}
	if matched {
		return clientprojectchange.EvidenceMatched
	}
	return clientprojectchange.EvidenceAbsent
}

func evaluatePolicyEpochEvidence(oldProject *api.Project, target api.Project, oldCache *config.PolicyCache) clientprojectchange.Evidence {
	targetEpoch := ""
	if target.Policy != nil {
		targetEpoch = target.Policy.Epoch
	}
	matched := false
	if oldProject != nil && oldProject.Policy != nil && oldProject.Policy.Epoch != "" {
		if targetEpoch == "" || targetEpoch != oldProject.Policy.Epoch {
			return clientprojectchange.EvidenceConflict
		}
		matched = true
	}
	if oldCache != nil && oldCache.Status == config.PolicyCacheSet && oldCache.Snapshot.Epoch != "" {
		cachedEpoch := oldCache.Snapshot.Epoch
		if targetEpoch == "" || targetEpoch != cachedEpoch {
			return clientprojectchange.EvidenceConflict
		}
		if oldProject != nil && (oldProject.Policy == nil || oldProject.Policy.Epoch != cachedEpoch) {
			return clientprojectchange.EvidenceConflict
		}
		matched = true
	}
	if matched {
		return clientprojectchange.EvidenceMatched
	}
	return clientprojectchange.EvidenceAbsent
}

var crossServerOldProbeTimeout = 5 * time.Second

func ProbeCrossServerContinuity(
	ctx context.Context,
	home string,
	known KnownProjectBinding,
	targetServerURL string,
	knownCreatedAt *time.Time,
) (ProjectLookupResult, CrossServerEvidenceInput) {
	target := LookupProjectByIDReadOnly(ctx, home, targetServerURL, known.ProjectID)
	var ev CrossServerEvidenceInput
	if knownCreatedAt != nil {
		ev.KnownCreatedAt = *knownCreatedAt
		ev.KnownCreatedAtGiven = true
	}
	if sameServer(known.ServerURL, targetServerURL) {
		return target, ev
	}
	if err := ctx.Err(); err != nil {
		status := ProjectLookupError
		if errors.Is(err, context.Canceled) {
			status = ProjectLookupCancelled
		}
		ev.OldLookup = &ProjectLookupResult{
			Status:    status,
			ServerURL: strings.TrimRight(strings.TrimSpace(known.ServerURL), "/"),
			Err:       err,
		}
	} else {
		oldCtx, oldCancel := context.WithTimeout(ctx, crossServerOldProbeTimeout)
		old := LookupProjectByIDReadOnly(oldCtx, home, known.ServerURL, known.ProjectID)
		oldCancel()
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.Canceled) {
				old.Status = ProjectLookupCancelled
			} else {
				old.Status = ProjectLookupError
			}
			old.Err = err
		}
		ev.OldLookup = &old
	}
	if home != "" && api.ValidProjectID(known.ProjectID) && strings.TrimSpace(known.ServerURL) != "" {
		cache := config.ReadPolicyCache(home, known.ServerURL, known.ProjectID)
		ev.OldPolicyCache = &cache
	}
	return target, ev
}

type LocalSyncTarget struct {
	Label string
	Write func() error
}

type LocalSyncFailure struct {
	Label string
	Err   error
}

type LocalSyncOutcome struct {
	Succeeded []string
	Failed    []LocalSyncFailure
}

type PartialLocalSyncError struct {
	Outcome LocalSyncOutcome
}

func (e *PartialLocalSyncError) Error() string {
	var parts []string
	for _, f := range e.Outcome.Failed {
		parts = append(parts, fmt.Sprintf("%s: %v", f.Label, f.Err))
	}
	if len(e.Outcome.Succeeded) > 0 {
		return config.Text("project.guard_local_sync_partial_failed", strings.Join(e.Outcome.Succeeded, ", "), strings.Join(parts, "; "))
	}
	return config.Text("project.guard_local_sync_failed", strings.Join(parts, "; "))
}

type ProjectChangeGuard struct {
	state clientprojectchange.State
}

func NewProjectChangeGuard() *ProjectChangeGuard {
	return &ProjectChangeGuard{state: clientprojectchange.Initial(clientprojectchange.Params{})}
}

func (g *ProjectChangeGuard) advance(ev clientprojectchange.Event) bool {
	next, ok := clientprojectchange.Step(g.state, ev, clientprojectchange.Params{})
	if ok {
		g.state = next
	}
	return ok
}

func (g *ProjectChangeGuard) State() clientprojectchange.State { return g.state }

func (g *ProjectChangeGuard) CanWriteServer() bool {
	return clientprojectchange.CanWriteServer(g.state, clientprojectchange.Params{})
}

func (g *ProjectChangeGuard) CanWriteLocal() bool {
	return clientprojectchange.CanWriteLocal(g.state, clientprojectchange.Params{})
}

func (g *ProjectChangeGuard) NeedsFreshSnapshot() bool {
	return clientprojectchange.NeedsFreshSnapshot(g.state, clientprojectchange.Params{})
}

func (g *ProjectChangeGuard) IsSettled() bool {
	return clientprojectchange.IsSettled(g.state, clientprojectchange.Params{})
}

func (g *ProjectChangeGuard) Inspect(mode clientprojectchange.Mode, expectedID string, lookup ProjectLookupResult) error {
	hasID := api.ValidProjectID(expectedID)
	compatible := lookup.Status != ProjectLookupProtocolIncompatible && lookup.Protocol >= api.MinProtocolVersion
	targetReadable := lookup.Status == ProjectLookupReadable
	idMatches := hasID && api.ValidProjectID(lookup.Project.ID) && lookup.Project.ID == expectedID
	nameValid := api.ValidProjectName(lookup.Project.Name)
	if g.advance(clientprojectchange.Inspect{
		Mode:           mode,
		HasID:          hasID,
		Compatible:     compatible,
		TargetReadable: targetReadable,
		IdMatches:      idMatches,
		NameValid:      nameValid,
	}) {
		return nil
	}
	if !hasID {
		return command.Coded(CodeProjectIDRequired, errors.New(config.Text("project.guard_id_required")))
	}
	if lookup.Err != nil {
		return lookup.Err
	}
	if !compatible {
		return &api.Error{Code: api.CodeProtocolIncompatible, Message: config.Text("project.guard_protocol_incompatible", lookup.Protocol, api.MinProtocolVersion)}
	}
	if !idMatches || !nameValid {
		return &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("project.guard_target_id_mismatch", lookup.Project.ID, lookup.Project.Name, expectedID)}
	}
	return command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_inspect_refused")))
}

func (g *ProjectChangeGuard) VerifySameServer(known KnownProjectBinding, target api.Project, targetServerURL string, allowRenamed, requireBindingMatch bool) error {
	same := sameServer(known.ServerURL, targetServerURL)
	nameAllowed := api.ValidProjectName(target.Name) && (allowRenamed || target.Name == known.ProjectName)
	bindingMatches := !requireBindingMatch || remoteMatchesKnown(known, target.Remote, nil)
	if g.advance(clientprojectchange.VerifySameServer{
		SameServer:     same,
		BindingMatches: bindingMatches,
		NameAllowed:    nameAllowed,
	}) {
		return nil
	}
	if !same {
		return &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("project.guard_server_mismatch", targetServerURL, known.ServerURL)}
	}
	if !nameAllowed {
		return projectRenamedError(known.ProjectName, target)
	}
	if !bindingMatches {
		return &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("project.guard_binding_mismatch", target.ID, target.Remote)}
	}
	return command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_same_server_refused")))
}

func (g *ProjectChangeGuard) VerifyCrossServer(known KnownProjectBinding, target api.Project, ev CrossServerEvidenceInput) (ContinuityVerdict, error) {
	verdict := EvaluateCrossServerContinuity(known, target, ev)
	if g.advance(clientprojectchange.VerifyCrossServer{
		OldServer:       verdict.OldServerStatus,
		NameMatches:     verdict.NameMatches,
		BindingMatches:  verdict.BindingMatches,
		CreatedEvidence: verdict.CreatedEvidence,
		EpochEvidence:   verdict.EpochEvidence,
	}) {
		return verdict, nil
	}
	if g.state.Phase != clientprojectchange.PhaseInspected || g.state.Mode != clientprojectchange.ModeLocalSync {
		return verdict, command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_cross_server_state_refused")))
	}
	if verdict.OldServerStatus == clientprojectchange.OldServerRefused {
		if ev.OldLookup != nil && ev.OldLookup.Err != nil {
			return verdict, command.Coded(CodeProjectOldServerRefused, fmt.Errorf("%s: %w", config.Text("project.guard_old_server_refused"), ev.OldLookup.Err))
		}
		return verdict, command.Coded(CodeProjectOldServerRefused, errors.New(config.Text("project.guard_old_server_refused")))
	}
	if !verdict.NameMatches {
		if ev.OldLookup != nil && ev.OldLookup.Status == ProjectLookupReadable && ev.OldLookup.Project.Name != known.ProjectName {
			return verdict, &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("project.guard_old_server_name_mismatch", ev.OldLookup.Project.ID, ev.OldLookup.Project.Name, known.ProjectName)}
		}
		return verdict, &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("project.guard_target_name_mismatch", target.Name, known.ProjectName)}
	}
	if !verdict.BindingMatches {
		return verdict, &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("project.guard_target_binding_mismatch", target.Remote)}
	}
	if verdict.CreatedEvidence == clientprojectchange.EvidenceConflict || verdict.EpochEvidence == clientprojectchange.EvidenceConflict {
		return verdict, command.Coded(CodeProjectEvidenceConflict, errors.New(config.Text("project.guard_evidence_conflict")))
	}
	return verdict, command.Coded(CodeProjectEvidenceMissing, errors.New(config.Text("project.guard_evidence_missing")))
}

func (g *ProjectChangeGuard) MarkUnchanged(alreadyAligned bool) bool {
	return g.advance(clientprojectchange.Unchanged{AlreadyAligned: alreadyAligned})
}

func (g *ProjectChangeGuard) Authorize(ctx context.Context, prompt ProjectChangePrompt) error {
	return confirmProjectAction(
		ctx,
		prompt,
		func(yes, interactive bool) bool {
			return g.advance(clientprojectchange.Prompt{Yes: yes, Interactive: interactive})
		},
		func(confirmed, notCancelled bool) bool {
			return g.advance(clientprojectchange.Confirm{Confirmed: confirmed, NotCancelled: notCancelled})
		},
	)
}

func (g *ProjectChangeGuard) BeginServerWrite(ctx context.Context, identityMatches, baselineMatches bool) error {
	if g.advance(clientprojectchange.BeginServerWrite{
		IdentityMatches: identityMatches,
		BaselineMatches: baselineMatches,
		NotCancelled:    !cancelled(ctx),
	}) {
		return nil
	}
	if cancelled(ctx) {
		return ctx.Err()
	}
	if g.state.Phase == clientprojectchange.PhaseConfirmed && g.state.Mode == clientprojectchange.ModeServerThenLocal && (!identityMatches || !baselineMatches) {
		return command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("project.guard_server_write_drifted")))
	}
	return command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_server_write_refused")))
}

func (g *ProjectChangeGuard) CommitServerWrite(accepted bool, err error) error {
	if g.advance(clientprojectchange.ServerCommit{Accepted: accepted && err == nil}) {
		return nil
	}
	if err != nil {
		return err
	}
	return command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_server_write_not_accepted")))
}

func (g *ProjectChangeGuard) BeginLocalWrite(ctx context.Context, identityMatches, baselineMatches bool) error {
	if g.advance(clientprojectchange.BeginLocalWrite{
		IdentityMatches: identityMatches,
		BaselineMatches: baselineMatches,
		NotCancelled:    !cancelled(ctx),
	}) {
		return nil
	}
	if cancelled(ctx) {
		return ctx.Err()
	}
	eligible := (g.state.Phase == clientprojectchange.PhaseConfirmed && g.state.Mode == clientprojectchange.ModeLocalSync) ||
		(g.state.Phase == clientprojectchange.PhaseServerCommitted && g.state.Mode == clientprojectchange.ModeServerThenLocal)
	if eligible && (!identityMatches || !baselineMatches) {
		return command.Coded(CodeProjectChangeDrifted, errors.New(config.Text("project.guard_local_write_drifted")))
	}
	return command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_local_write_refused")))
}

func (g *ProjectChangeGuard) FinishLocalWrite(writeErr error) error {
	if !g.advance(clientprojectchange.FinishLocalWrite{Succeeded: writeErr == nil}) {
		if writeErr != nil {
			return writeErr
		}
		return command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_local_finish_refused")))
	}
	if writeErr != nil {
		var coded *command.Failure
		if errors.As(writeErr, &coded) {
			return writeErr
		}
		return command.Coded(CodeProjectLocalSyncFailed, writeErr)
	}
	return nil
}

func (g *ProjectChangeGuard) ResetAfterFailure(freshSnapshot bool) error {
	if g.advance(clientprojectchange.ResetAfterFailure{FreshSnapshot: freshSnapshot}) {
		return nil
	}
	return command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_reset_requires_fresh_snapshot")))
}

func (g *ProjectChangeGuard) ExecuteLocalWrites(
	ctx context.Context,
	recheck func(ctx context.Context) (identityMatches, baselineMatches bool, err error),
	targets []LocalSyncTarget,
) (LocalSyncOutcome, error) {
	if recheck == nil {
		return LocalSyncOutcome{}, command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_recheck_required")))
	}
	identityMatches, baselineMatches, checkErr := recheck(ctx)
	if checkErr != nil {
		_ = g.BeginLocalWrite(ctx, false, false)
		return LocalSyncOutcome{}, checkErr
	}
	if err := g.BeginLocalWrite(ctx, identityMatches, baselineMatches); err != nil {
		return LocalSyncOutcome{}, err
	}
	if !g.CanWriteLocal() {
		return LocalSyncOutcome{}, command.Coded(CodeProjectChangeRefused, errors.New(config.Text("project.guard_local_write_inactive")))
	}
	var outcome LocalSyncOutcome
	for _, target := range targets {
		if target.Write == nil {
			continue
		}
		if err := target.Write(); err != nil {
			outcome.Failed = append(outcome.Failed, LocalSyncFailure{Label: target.Label, Err: err})
		} else {
			outcome.Succeeded = append(outcome.Succeeded, target.Label)
		}
	}
	if len(outcome.Failed) > 0 {
		partialErr := &PartialLocalSyncError{Outcome: outcome}
		return outcome, g.FinishLocalWrite(command.Coded(CodeProjectLocalSyncFailed, partialErr))
	}
	return outcome, g.FinishLocalWrite(nil)
}
