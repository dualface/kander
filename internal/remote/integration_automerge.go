package remote

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

// errSimulatedAutoMergeRefCrash is returned only by the test-only
// afterAutoMergeRefHook to simulate SIGKILL between git update-ref and
// state.Attempts persistence (skipping defer dropAutoMerge).
var errSimulatedAutoMergeRefCrash = errors.New("simulated crash after auto-merge ref creation")

// autoMergeRefPrefix holds the private ref that keeps a generated merge alive
// until the target branch carries it. It is outside refs/heads and never pushed.
const autoMergeRefPrefix = "refs/kander/auto-merge/"

// mergeConflictListed bounds how many conflicting paths an error names.
const mergeConflictListed = 10

// mergeTreeMaxOutput bounds the merge-tree listing of conflicting paths.
const mergeTreeMaxOutput = 4 << 20

// minimalGit is the first Git version with `merge-tree --write-tree`.
const minimalGit = "2.38"

func autoMergeRef(executionID string) string { return autoMergeRefPrefix + executionID }

// gitStatus runs Git and reports its exit code instead of mapping a non-zero
// exit to an error. The process is bounded like every other Git call.
func gitStatus(ctx context.Context, dir string, args ...string) (probe.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	result, err := probe.CaptureWithEnvDirLimit(ctx, "git", args, env, dir, mergeTreeMaxOutput)
	if err != nil {
		return result, newGitTransportError(err)
	}
	return result, nil
}

// autoMerge merges the observed target with source into one new commit, the
// target as first parent, and records it as the via commit of the request. The
// merge is built from objects only: it never touches the work tree, the index,
// HEAD or a local branch. A conflict, a Git older than 2.38 and a missing Git
// identity refuse the integration before the service is asked for anything.
func (s *Session) autoMerge(ctx context.Context, dir string, journal *ActionJournal, options IntegrationOptions, request *api.IntegrationRequest, source string, carried *api.IntegrationRequest) (bool, error) {
	target := request.ExpectedTarget
	if adopted, err := s.adoptAutoMerge(ctx, dir, journal, carried, request, source); adopted || err != nil {
		return adopted, err
	}
	if err := s.gitIdentity(ctx, dir); err != nil {
		return false, err
	}
	tree, conflicts, err := s.mergeTree(ctx, dir, target, source)
	if err != nil {
		return false, err
	}
	if len(conflicts) > 0 {
		listed := conflicts[:min(len(conflicts), mergeConflictListed)]
		return false, s.transportFailure("integration_auto_merge_conflict", strconv.Itoa(len(conflicts)), strings.Join(listed, ", "))
	}
	message := autoMergeMessage(options, request, source)
	commit, err := gitCommand(ctx, dir, "-c", "user.useConfigOnly=true", "commit-tree", tree, "-p", target, "-p", source, "-m", message)
	if err != nil {
		return false, err
	}
	if !api.CommitSHA(commit) {
		return false, integrationFailure("remote.git_unverified")
	}
	return false, s.recordAutoMerge(ctx, dir, journal, request, commit, source)
}

// pendingAutoMergesPath returns the per-operation sidecar ownership file
// stored under the exclusive ActionJournal lock outside the Schema 1 operation
// journal JSON. Its non-.json suffix keeps it invisible to launch-action scans
// and preserved if an older binary rewrites the Schema 1 journal.
func pendingAutoMergesPath(journal *ActionJournal) string {
	if journal == nil || journal.Path == "" {
		return ""
	}
	return journal.Path + ".pending-auto-merges"
}

func (s *Session) readPendingAutoMerges(journal *ActionJournal) ([]string, error) {
	path := pendingAutoMergesPath(journal)
	if s == nil || s.Home == "" || path == "" {
		return nil, nil
	}
	data, found, err := fs.ReadRegularFileIfExists(s.Home, path)
	if err != nil || !found || len(strings.TrimSpace(string(data))) == 0 {
		return nil, err
	}
	var ids []string
	if err := json.Unmarshal(data, &ids); err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *Session) writePendingAutoMerges(journal *ActionJournal, ids []string) error {
	path := pendingAutoMergesPath(journal)
	if s == nil || s.Home == "" || path == "" {
		return nil
	}
	if len(ids) == 0 {
		_, err := fs.RemoveRegularFileIfExists(s.Home, path)
		return err
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	if err := fs.WriteTextAtomicPrivate(s.Home, path, string(data), true); err != nil {
		return err
	}
	return syncActionFile(s.Home, path)
}

func (s *Session) registerPendingAutoMerge(journal *ActionJournal, executionID string) error {
	if executionID == "" || pendingAutoMergesPath(journal) == "" {
		return nil
	}
	ids, err := s.readPendingAutoMerges(journal)
	if err != nil {
		return err
	}
	if slices.Contains(ids, executionID) {
		return nil
	}
	return s.writePendingAutoMerges(journal, append(ids, executionID))
}

func (s *Session) unregisterPendingAutoMerge(journal *ActionJournal, executionID string) error {
	if executionID == "" || pendingAutoMergesPath(journal) == "" {
		return nil
	}
	ids, err := s.readPendingAutoMerges(journal)
	if err != nil || len(ids) == 0 {
		return err
	}
	next := slices.DeleteFunc(ids, func(id string) bool { return id == executionID })
	return s.writePendingAutoMerges(journal, next)
}

func (s *Session) hasPendingAutoMerge(journal *ActionJournal, executionID string) (bool, error) {
	if executionID == "" || pendingAutoMergesPath(journal) == "" {
		return false, nil
	}
	ids, err := s.readPendingAutoMerges(journal)
	if err != nil {
		return false, err
	}
	return slices.Contains(ids, executionID), nil
}

// recordAutoMerge durably records pending ref ownership in the per-operation
// sidecar BEFORE pinning the merge under the private ref of this attempt, so a
// hard kill or mid-call cancellation before state.Attempts is persisted leaves
// an owned ref that defer cleanup or restart removes deterministically without
// altering the Schema 1 operation journal.
func (s *Session) recordAutoMerge(ctx context.Context, dir string, journal *ActionJournal, request *api.IntegrationRequest, commit, source string) error {
	if err := s.registerPendingAutoMerge(journal, request.ExecutionID); err != nil {
		return err
	}
	if _, err := gitCommand(ctx, dir, "update-ref", autoMergeRef(request.ExecutionID), commit); err != nil {
		return err
	}
	request.Containment, request.ViaCommit, request.ViaAutoMerge, request.AlreadyContained = api.IntegrationVia, commit, true, false
	if source != request.Commit {
		request.ViaSource = source
	}
	if s != nil && s.afterAutoMergeRefHook != nil {
		if err := s.afterAutoMergeRefHook(request.ExecutionID); err != nil {
			return errors.Join(errSimulatedAutoMergeRefCrash, err)
		}
	}
	return nil
}

// carriedAutoMerge is the request of the last attempt of the operation when
// that attempt ended for a reason that keeps its merge usable: it was retired
// for a carry-eligible reason, or the service refused its claim.
func carriedAutoMerge(state *integrationOperation) *api.IntegrationRequest {
	if state == nil || len(state.Attempts) == 0 {
		evalCarryAutoMerge(false, false, false, integrationclientguards.RetireReasonNone, false)
		return nil
	}
	last := state.Attempts[len(state.Attempts)-1]
	if !evalCarryAutoMerge(true, last.Retired, last.Failed, retireReasonFromString(last.RetiredFor), last.Request.ViaAutoMerge) {
		return nil
	}
	return &last.Request
}

// adoptAutoMerge reuses the merge of a retired attempt when the new attempt
// observes the same target and merges the same commit, so a command that was
// restarted after an interruption pushes the commit it first made.
func (s *Session) adoptAutoMerge(ctx context.Context, dir string, journal *ActionJournal, carried *api.IntegrationRequest, request *api.IntegrationRequest, source string) (bool, error) {
	viaSource := ""
	if source != request.Commit {
		viaSource = source
	}
	sameTarget := carried != nil && carried.ExpectedTarget == request.ExpectedTarget
	sameCommit := carried != nil && carried.Commit == request.Commit
	sameViaSource := carried != nil && carried.ViaSource == viaSource
	if _, ok := s.evalGuard(integrationclientguards.AdoptInputs{
		HasCarried:    carried != nil,
		SameTarget:    sameTarget,
		SameCommit:    sameCommit,
		SameViaSource: sameViaSource,
	}); !ok {
		return false, nil
	}
	named, err := gitStatus(ctx, dir, "rev-parse", "--verify", "--quiet", autoMergeRef(carried.ExecutionID)+"^{commit}")
	if err != nil {
		return false, err
	}
	if _, ok := s.evalGuard(integrationclientguards.AdoptRefMatch{
		CodeZero:   named.Code == 0,
		ShaMatches: strings.TrimSpace(named.Stdout) == carried.ViaCommit,
	}); !ok {
		return false, nil
	}
	return true, s.recordAutoMerge(ctx, dir, journal, request, carried.ViaCommit, source)
}

// autoMergeMessage is a fixed English commit message that names the target
// branch, the reviewed commit and the operation, plus the caller's via commit.
func autoMergeMessage(options IntegrationOptions, request *api.IntegrationRequest, source string) string {
	branch := strings.TrimPrefix(options.TargetRef, "refs/heads/")
	lines := []string{
		"Merge " + branch + " into reviewed commit",
		"",
		"Generated by kander during integration into " + branch + ".",
		"Reviewed commit: " + request.Commit,
	}
	if source != request.Commit {
		lines = append(lines, "Via commit: "+source)
	}
	return strings.Join(append(lines, "Operation: "+options.OperationID), "\n") + "\n"
}

// gitIdentity requires the repository to configure the author and committer
// itself. Git never guesses one from the host name for a kander-made commit.
func (s *Session) gitIdentity(ctx context.Context, dir string) error {
	for _, name := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		result, err := gitStatus(ctx, dir, "-c", "user.useConfigOnly=true", "var", name)
		if err != nil {
			return err
		}
		if result.Code != 0 {
			return s.transportFailure("integration_auto_merge_identity")
		}
	}
	return nil
}

// mergeTree merges two commits without a work tree. Exit status 1 with a tree
// object name on the first line is a conflict, and the listed paths follow;
// every other non-zero status is a Git error, and status 129 (an unknown
// option) means Git is older than 2.38.
func (s *Session) mergeTree(ctx context.Context, dir, target, source string) (string, []string, error) {
	result, err := gitStatus(ctx, dir, "merge-tree", "--write-tree", "-z", "--name-only", "--no-messages", target, source)
	if err != nil {
		return "", nil, err
	}
	fields := strings.Split(result.Stdout, "\x00")
	validTree := validObjectName(fields[0])
	var paths []string
	if result.Code == 1 && validTree {
		for _, path := range fields[1:] {
			if path == "" {
				break
			}
			paths = append(paths, path)
		}
	}
	classified, _ := s.evalGuard(integrationclientguards.MergeTreeClassify{
		Overflow:     result.Overflow,
		Exit:         exitKindFromCode(result.Code),
		ValidTree:    validTree,
		HasConflicts: len(paths) > 0,
	})
	switch classified.MergeResult {
	case integrationclientguards.MergeOutcomeClean:
		return fields[0], nil, nil
	case integrationclientguards.MergeOutcomeConflict:
		return "", paths, nil
	case integrationclientguards.MergeOutcomeGitTooOld:
		return "", nil, s.transportFailure("integration_auto_merge_git_version", minimalGit)
	default:
		return "", nil, integrationFailure("remote.git_unverified")
	}
}

// validObjectName accepts a full SHA-1 or SHA-256 object name.
func validObjectName(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// autoMergeKept reports whether the generated merge can still be pushed or is
// already in the target: the private ref still names it, or the observed
// target contains it.
func (s *Session) autoMergeKept(ctx context.Context, dir string, request api.IntegrationRequest, head string) (bool, error) {
	named, err := gitStatus(ctx, dir, "rev-parse", "--verify", "--quiet", autoMergeRef(request.ExecutionID)+"^{commit}")
	if err != nil {
		return false, err
	}
	if named.Code == 0 && strings.TrimSpace(named.Stdout) == request.ViaCommit {
		return true, nil
	}
	if head == "" {
		return false, nil
	}
	// A merge that was never pushed and has no ref is gone for good; fetching
	// the target brings it back only when the target holds it.
	if err := s.FetchCommit(ctx, dir, head); err != nil {
		return false, err
	}
	local, err := gitStatus(ctx, dir, "cat-file", "-e", request.ViaCommit+"^{commit}")
	if err != nil || local.Code != 0 {
		return false, err
	}
	return gitAncestor(ctx, dir, request.ViaCommit, head)
}

func dropAutoMergeRef(ctx context.Context, dir, executionID string) error {
	if executionID == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, err := gitCommand(ctx, dir, "update-ref", "-d", autoMergeRef(executionID))
	return err
}

// dropAutoMerge deletes the private ref of a generated merge, if any. A command
// that was cancelled still removes its ref, so cleanup gets its own deadline.
func dropAutoMerge(ctx context.Context, dir string, request api.IntegrationRequest) error {
	if !request.ViaAutoMerge {
		return nil
	}
	return dropAutoMergeRef(ctx, dir, request.ExecutionID)
}

// cleanupPendingAutoMerges deletes any pre-journal auto-merge refs recorded in
// the per-operation sidecar (left behind by a process crash or cancelled update
// between git update-ref and state.Attempts persistence). Ownership of an ID is
// removed from the sidecar only after its ref deletion succeeds.
func (s *Session) cleanupPendingAutoMerges(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation) error {
	ids, err := s.readPendingAutoMerges(journal)
	if err != nil || len(ids) == 0 {
		return err
	}
	owned := map[string]struct{}{}
	if state != nil {
		for _, attempt := range state.Attempts {
			owned[attempt.Request.ExecutionID] = struct{}{}
		}
	}
	for i, execID := range ids {
		if _, ok := owned[execID]; ok {
			continue
		}
		if err := dropAutoMergeRef(ctx, dir, execID); err != nil {
			// Retain this ID and every subsequent uncleaned ID in the sidecar.
			_ = s.writePendingAutoMerges(journal, ids[i:])
			return err
		}
	}
	return s.writePendingAutoMerges(journal, nil)
}

// dropAutoMerges deletes the private refs of every attempt and any pending
// pre-journal auto-merge ref recorded in the per-operation sidecar.
func (s *Session) dropAutoMerges(ctx context.Context, dir string, journal *ActionJournal, state *integrationOperation) error {
	if state != nil {
		for _, attempt := range state.Attempts {
			if err := dropAutoMerge(ctx, dir, attempt.Request); err != nil {
				return err
			}
		}
	}
	return s.cleanupPendingAutoMerges(ctx, dir, journal, nil)
}
