package remote

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientevidence"
)

// EvidenceCleanupTimeout bounds the whole completion cleanup: the scope read,
// listing the refs and deleting them. A command that was cancelled after its
// move still cleans up, so the cleanup takes its own deadline. Tests replace
// it; nothing else writes it.
var EvidenceCleanupTimeout = 60 * time.Second

// evidenceRefBatch bounds the refs one ls-remote or push names.
const evidenceRefBatch = 64

// EvidenceCleanupReport is the outcome of one completion cleanup. A cleanup
// never fails its command: the caller prints Warning and keeps its result.
type EvidenceCleanupReport struct {
	// Local selects local repository wording and physical ref names for Warning.
	Local bool
	// Deleted are the refs the common remote no longer lists.
	Deleted []string
	// Kept are the refs the remote still lists after the deletion.
	Kept []KeptEvidenceRef
	// Err ends the cleanup before any deletion: the scope or the remote could
	// not be read, or no checkout of the project is available.
	Err error
	// Scope names what the service owned when Err came before the remote was
	// listed: the task evidence prefixes and the exact source refs. Whether the
	// remote still holds them is unknown.
	Scope []string
}

// KeptEvidenceRef is an evidence ref that could not be deleted, and why.
// Unconfirmed marks a ref whose deletion could not be checked because the
// remote could not be listed again; it may or may not still exist.
type KeptEvidenceRef struct {
	Ref         string
	Reason      string
	Unconfirmed bool
}

// Warning is the localized text for standard error, empty when the cleanup
// deleted every listed ref or had nothing to do.
func (r EvidenceCleanupReport) Warning() string {
	text := func(id string, args ...any) string {
		if r.Local {
			id = strings.Replace(id, "remote.", "remote.local_", 1)
		}
		return config.Text(id, args...)
	}
	displayRef := func(ref string) string {
		if r.Local {
			return localPhysicalRef(ref)
		}
		return ref
	}

	if r.Err != nil {
		lines := []string{text("remote.evidence_cleanup_failed", r.Err.Error())}
		if len(r.Scope) > 0 {
			lines = append(lines, text("remote.evidence_cleanup_scope_unknown"))
			for _, ref := range r.Scope {
				lines = append(lines, "  "+displayRef(ref))
			}
		}
		return strings.Join(lines, "\n")
	}
	if len(r.Kept) == 0 {
		return ""
	}
	summary := "remote.evidence_cleanup_kept"
	if slices.ContainsFunc(r.Kept, func(kept KeptEvidenceRef) bool { return kept.Unconfirmed }) {
		// Some deletions may have happened: the summary claims no outcome.
		summary = "remote.evidence_cleanup_unsettled"
	}
	lines := []string{text(summary, len(r.Kept))}
	for _, kept := range r.Kept {
		id := "remote.evidence_cleanup_kept_ref"
		if kept.Unconfirmed {
			id = "remote.evidence_cleanup_unconfirmed_ref"
		}
		lines = append(lines, "  "+text(id, displayRef(kept.Ref), kept.Reason))
	}
	return strings.Join(lines, "\n")
}

// MoveTaskCleaningEvidence is MoveTask followed, when the card is done, by the
// completion cleanup of its Git evidence. A replayed move cleans up as well:
// the deletion is idempotent and finishes a cleanup an earlier run could not
// complete. The cleanup never changes the result of the move.
func (s *Session) MoveTaskCleaningEvidence(ctx context.Context, id string, request api.Move) (api.Task, EvidenceCleanupReport, error) {
	var recorded string
	if request.State == "done" {
		// The move may release the credential that names the worktree.
		recorded = s.recordedWorktree(id)
	}
	task, err := s.MoveTask(ctx, id, request)
	if err != nil || task.State != "done" {
		return task, EvidenceCleanupReport{}, err
	}
	return task, s.CleanTaskEvidence(ctx, task.TaskID, recorded), nil
}

// recordedWorktree is the worktree the execution credential of task names, or
// empty.
func (s *Session) recordedWorktree(task string) string {
	id, err := board.NormalizeTaskID(task)
	if err != nil {
		return ""
	}
	value, found, err := s.Credential(id)
	if err != nil || !found {
		return ""
	}
	return value.Worktree
}

// CleanTaskEvidence deletes the Git evidence of a card once it no longer has a
// reader: a standalone card once it is done, or the done members and sources
// of a settled task group. Terminated cards' task evidence is left for gc. recorded is the worktree of the execution credential;
// the current directory is the fallback checkout.
func (s *Session) CleanTaskEvidence(ctx context.Context, task, recorded string) EvidenceCleanupReport {
	return s.cleanTaskEvidenceFor(ctx, task, recorded, evidenceCleanupOptions{})
}

func (s *Session) cleanTaskEvidenceFor(ctx context.Context, task, recorded string, opts evidenceCleanupOptions) EvidenceCleanupReport {
	if s.Info.Remote == "" {
		return EvidenceCleanupReport{}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), EvidenceCleanupTimeout)
	defer cancel()
	scope, err := s.Project.TaskEvidenceCleanup(ctx, task)
	if err != nil {
		return EvidenceCleanupReport{Local: api.IsLocalRemote(s.Info.Remote), Err: err}
	}
	return s.cleanEvidence(ctx, scope, recorded, opts)
}

// CleanGroupEvidence deletes done members' task evidence and integration
// sources of a settled task group, in checkout dir. Terminated task refs stay.
func (s *Session) CleanGroupEvidence(ctx context.Context, group, dir string) EvidenceCleanupReport {
	return s.cleanGroupEvidenceFor(ctx, group, dir, evidenceCleanupOptions{})
}

func (s *Session) cleanGroupEvidenceFor(ctx context.Context, group, dir string, opts evidenceCleanupOptions) EvidenceCleanupReport {
	if s.Info.Remote == "" {
		return EvidenceCleanupReport{}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), EvidenceCleanupTimeout)
	defer cancel()
	scope, err := s.Project.GroupEvidenceCleanup(ctx, group)
	if err != nil {
		return EvidenceCleanupReport{Local: api.IsLocalRemote(s.Info.Remote), Err: err}
	}
	return s.cleanEvidence(ctx, scope, dir, opts)
}

// evidenceCleanupOptions widens completion cleanup only for kander gc.
type evidenceCleanupOptions struct {
	terminated bool
	// confirmed reports that this pass found no retained worktree of the card.
	confirmed func(task string) bool
}

// evidenceOwnership says which refs of the common remote a cleanup scope owns:
// every generation below the task prefix of an eligible terminal card, and
// exactly the source ref of each recorded integration execution. Nothing is
// owned by prefix below integrations/.
type evidenceOwnership struct {
	project  string
	tasks    map[string]clientevidence.State
	sources  map[string]bool
	patterns []string
}

func newEvidenceOwnership(project string, scope api.EvidenceCleanup, opts evidenceCleanupOptions) (evidenceOwnership, error) {
	invalid := errors.New(config.Text("remote.evidence_cleanup_scope_invalid"))
	o := evidenceOwnership{project: project, tasks: map[string]clientevidence.State{}, sources: map[string]bool{}}
	if !api.ValidIdentity(project) || strings.ContainsAny(project, "*?[\\") {
		return o, invalid
	}
	params := clientevidence.Params{}
	empty := clientevidence.Initial(params)
	for _, task := range scope.Tasks {
		id, err := board.NormalizeTaskID(task)
		if err != nil || id != task || strings.ContainsAny(task, "*?[\\") {
			return o, invalid
		}
		state, ok := clientevidence.Step(empty, clientevidence.Task{Done: true}, params)
		if !ok {
			return o, invalid
		}
		o.tasks[id] = state
		o.patterns = append(o.patterns, taskEvidencePrefix(project, id)+"*")
	}
	for _, task := range scope.Terminated {
		id, err := board.NormalizeTaskID(task)
		if err != nil || id != task || strings.ContainsAny(task, "*?[\\") || slices.Contains(scope.Tasks, task) {
			return o, invalid
		}
		state, eligible := clientevidence.Step(empty, clientevidence.Task{
			Gc: opts.terminated, Confirmed: opts.terminated && opts.confirmed != nil && opts.confirmed(id),
		}, params)
		if _, exists := o.tasks[id]; eligible && !exists {
			o.tasks[id] = state
			o.patterns = append(o.patterns, taskEvidencePrefix(project, id)+"*")
		}
	}
	for _, source := range scope.Sources {
		if !api.ValidIdentity(source.ExecutionID) || strings.ContainsAny(source.ExecutionID, "*?[\\") || !api.CommitSHA(source.Commit) {
			return o, invalid
		}
		ref := api.IntegrationSourceRef(project, source.ExecutionID, source.Commit)
		if !o.sources[ref] {
			o.sources[ref] = true
			o.patterns = append(o.patterns, ref)
		}
	}
	return o, nil
}

func taskEvidencePrefix(project, task string) string {
	return "refs/heads/kander/" + project + "/" + task + "/"
}

// owns accepts a listed ref only in its exact form: a task evidence ref must
// be what DeliveryRef builds for one of the owned cards.
func (o evidenceOwnership) owns(ref string) bool {
	_, ok := o.owned(ref)
	return ok
}

func (o evidenceOwnership) owned(ref string) (clientevidence.State, bool) {
	params := clientevidence.Params{}
	empty := clientevidence.Initial(params)
	if state, ok := clientevidence.Step(empty, clientevidence.SourceRef{ExactSource: o.sources[ref]}, params); ok {
		return state, true
	}
	for task, eligible := range o.tasks {
		rest, found := strings.CutPrefix(ref, taskEvidencePrefix(o.project, task))
		if !found {
			continue
		}
		generation, commit, found := strings.Cut(rest, "/")
		value, err := strconv.ParseUint(strings.TrimPrefix(generation, "g"), 10, 64)
		canonical := found && strings.HasPrefix(generation, "g") && err == nil && api.CommitSHA(commit) && api.DeliveryRef(o.project, task, value, commit) == ref
		return clientevidence.Step(eligible, clientevidence.TaskRef{Canonical: canonical}, params)
	}
	return empty, false
}

func (s *Session) cleanEvidence(ctx context.Context, scope api.EvidenceCleanup, recorded string, opts evidenceCleanupOptions) EvidenceCleanupReport {
	if !scope.Ready {
		return EvidenceCleanupReport{}
	}
	ownership, err := newEvidenceOwnership(s.Info.ID, scope, opts)
	if err != nil {
		return EvidenceCleanupReport{Local: api.IsLocalRemote(s.Info.Remote), Err: err}
	}
	if len(ownership.patterns) == 0 {
		return EvidenceCleanupReport{}
	}
	unknown := func(err error) EvidenceCleanupReport {
		return EvidenceCleanupReport{Local: api.IsLocalRemote(s.Info.Remote), Err: err, Scope: ownership.patterns}
	}
	// Verify the checkout binding. Origin deletion also requires exactly one
	// push URL, since Git sends the deletion to every configured push URL.
	dir, err := s.completionCheckout(ctx, recorded)
	if err != nil {
		return unknown(err)
	}
	err = s.transport().VerifyDeletion(ctx, dir)
	verified := err == nil
	if !verified {
		return unknown(err)
	}
	listed, err := listTransportEvidenceRefs(ctx, s.transport(), dir, ownership)
	if err != nil {
		return unknown(err)
	}
	if len(listed) == 0 {
		return EvidenceCleanupReport{}
	}
	// Authorize every ref before submitting even the first batch.
	params := clientevidence.Params{}
	refs := slices.Sorted(maps.Keys(listed))
	for _, ref := range refs {
		owned, present := listed[ref]
		next, ok := clientevidence.Step(owned, clientevidence.Remove{Listed: present, BindingVerified: verified}, params)
		if !ok {
			return unknown(errors.New(config.Text("remote.evidence_cleanup_scope_invalid")))
		}
		listed[ref] = next
	}
	var pushErr error
	for batch := range slices.Chunk(refs, evidenceRefBatch) {
		if err := s.transport().DeleteRefs(ctx, dir, batch); err != nil {
			pushErr = errors.Join(pushErr, err)
		}
	}
	// A failed push may already have deleted some refs. Reconcile only the
	// original list, keeping an unknown result distinct from known presence.
	var remaining map[string]clientevidence.State
	if pushErr != nil {
		remaining, err = listTransportEvidenceRefs(ctx, s.transport(), dir, ownership)
	}
	report := EvidenceCleanupReport{Local: api.IsLocalRemote(s.Info.Remote)}
	for _, ref := range refs {
		_, present := remaining[ref]
		result, ok := clientevidence.Step(listed[ref], clientevidence.Reconcile{
			Success: pushErr == nil, Relisted: pushErr != nil && err == nil, Present: present,
		}, params)
		if ok && result.Phase == clientevidence.PhaseDeleted {
			report.Deleted = append(report.Deleted, ref)
			continue
		}
		reason := errors.Join(pushErr, err)
		if !ok {
			reason = errors.New(config.Text("remote.evidence_cleanup_scope_invalid"))
		}
		report.Kept = append(report.Kept, KeptEvidenceRef{Ref: ref, Reason: reason.Error(), Unconfirmed: !ok || result.Phase == clientevidence.PhaseUnknown})
	}
	return report
}

// listTransportEvidenceRefs lists only the logical refs the cleanup owns.
func listTransportEvidenceRefs(ctx context.Context, transport gitTransport, dir string, ownership evidenceOwnership) (map[string]clientevidence.State, error) {
	refs := make(map[string]clientevidence.State)
	for batch := range slices.Chunk(ownership.patterns, evidenceRefBatch) {
		text, err := transport.ListRefs(ctx, dir, batch...)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(text) {
			_, ref, found := strings.Cut(strings.TrimSpace(line), "\t")
			if !found {
				continue
			}
			if state, ok := ownership.owned(ref); ok {
				refs[ref] = state
			}
		}
	}
	return refs, nil
}
