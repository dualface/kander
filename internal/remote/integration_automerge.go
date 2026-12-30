package remote

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

var errSimulatedAutoMergeRefCrash = errors.New("simulated crash after auto-merge ref creation")

const autoMergeRefPrefix = "refs/kander/auto-merge/"

const mergeConflictListed = 10

const mergeTreeMaxOutput = 4 << 20

const minimalGit = "2.38"

func autoMergeRef(executionID string) string { return autoMergeRefPrefix + executionID }

func gitStatus(ctx context.Context, dir string, args ...string) (probe.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	env := process.NonInteractiveGitEnv(process.Environ())
	result, err := probe.CaptureWithEnvDirLimit(ctx, "git", args, env, dir, mergeTreeMaxOutput)
	if err != nil {
		return result, newGitTransportError(err)
	}
	return result, nil
}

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
	if err := writePrivateJSON(s.Home, path, ids); err != nil {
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

func dropAutoMerge(ctx context.Context, dir string, request api.IntegrationRequest) error {
	if !request.ViaAutoMerge {
		return nil
	}
	return dropAutoMergeRef(ctx, dir, request.ExecutionID)
}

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

			_ = s.writePendingAutoMerges(journal, ids[i:])
			return err
		}
	}
	return s.writePendingAutoMerges(journal, nil)
}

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
