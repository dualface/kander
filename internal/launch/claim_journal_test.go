package launch

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

type claimJournalProbe struct {
	remote.ProjectService
	claimKeys   []string
	claimReqs   []api.ClaimRequest
	policyCalls int
	policyErr   error
	onClaim     func(call int, key string, req api.ClaimRequest)
}

func (p *claimJournalProbe) Claim(ctx context.Context, key, taskID string, req api.ClaimRequest) (api.ClaimGrant, error) {
	p.claimKeys = append(p.claimKeys, key)
	p.claimReqs = append(p.claimReqs, req)
	if p.onClaim != nil {
		p.onClaim(len(p.claimKeys), key, req)
	}
	return p.ProjectService.Claim(ctx, key, taskID, req)
}

func (p *claimJournalProbe) Policy(ctx context.Context) (api.ProjectPolicy, error) {
	p.policyCalls++
	if p.policyErr != nil {
		return api.ProjectPolicy{}, p.policyErr
	}
	return p.ProjectService.Policy(ctx)
}

func newStaleClaimJournalFixture(t *testing.T, slug string, prereq *api.PrerequisiteAttestation) (*remote.Session, *claimJournalProbe, api.Task, *remote.ActionJournal, uint64) {
	t.Helper()
	url := snapshotServer(t)
	session, _ := snapshotHost(t, url, "host-"+slug)
	policyMode(t, session, config.GitBranchModeMainDevelop)
	testassert.NoErr(t, session.RefreshPolicy(t.Context()))
	frozen := session.PolicyRevision()
	task := readyCard(t, session, slug, "")
	policyMode(t, session, config.GitBranchModeMainOnly)
	request := api.ClaimRequest{
		ClientID:          session.Client.ClientID(),
		ExecutionID:       "exec-" + slug,
		Owner:             "codex",
		PolicyRevision:    frozen,
		BranchMode:        config.GitBranchModeMainDevelop,
		PrerequisiteCheck: prereq,
	}
	journal, _, err := session.BeginAction("claim-journal-test", task.TaskID)
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = journal.Close() })
	testassert.NoErr(t, freezeRemoteLaunch(journal, task.TaskID, request, nil, false, ""))
	probe := &claimJournalProbe{ProjectService: session.Project}
	session.Project = probe
	return session, probe, task, journal, frozen
}

func runPlainExit(run func() int) (int, string, string) {
	c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error { return command.Exit(run()) }}
	return commandtest.Capture(func() int { return commandtest.Run(c) })
}

func TestClaimJournalPolicyRefreshFailurePersistence(t *testing.T) {
	errPersist := errors.New("claim journal write failed")
	errSync := errors.New("claim journal sync failed")
	errRefresh := &api.Error{Code: api.CodeNotReady, Message: "policy store unavailable"}
	errCallback := &api.Error{Code: api.CodeRevisionConflict, Message: "start base moved"}

	type branchCase struct {
		name              string
		withPrereq        bool
		policyErr         error
		callbackErr       error
		wantCode          string
		wantCause         error
		wantPolicyCalls   int
		wantCallbackCalls int
	}
	type persistenceMode struct {
		name        string
		inject      func(t *testing.T)
		wantSaveErr error
		wantMemory  string
		wantDisk    string
		wantWrapped bool
	}

	branches := []branchCase{
		{
			name:              "missing-callback-with-prerequisite",
			withPrereq:        true,
			wantCode:          api.CodePolicyRevisionStale,
			wantPolicyCalls:   0,
			wantCallbackCalls: 0,
		},
		{
			name:              "refresh-policy-error",
			policyErr:         errRefresh,
			callbackErr:       errCallback,
			wantCode:          api.CodeNotReady,
			wantCause:         errRefresh,
			wantPolicyCalls:   1,
			wantCallbackCalls: 0,
		},
		{
			name:              "refresh-callback-error",
			callbackErr:       errCallback,
			wantCode:          api.CodeRevisionConflict,
			wantCause:         errCallback,
			wantPolicyCalls:   1,
			wantCallbackCalls: 1,
		},
	}

	modes := []persistenceMode{
		{
			name:        "save-ok",
			wantMemory:  "failed",
			wantDisk:    "failed",
			wantWrapped: false,
		},
		{
			name: "save-write-error",
			inject: func(t *testing.T) {
				orig := saveClaimJournal
				t.Cleanup(func() { saveClaimJournal = orig })
				saveClaimJournal = func(*remote.ActionJournal) error { return errPersist }
			},
			wantSaveErr: errPersist,
			wantMemory:  "claim-pending",
			wantDisk:    "claim-pending",
			wantWrapped: true,
		},
		{
			name: "save-sync-error",
			inject: func(t *testing.T) {
				t.Cleanup(remote.UseActionSyncForTest(func(root, path string) error { return errSync }))
			},
			wantSaveErr: errSync,
			wantMemory:  "claim-pending",
			wantDisk:    "failed",
			wantWrapped: true,
		},
	}

	for _, branch := range branches {
		for _, mode := range modes {
			t.Run(branch.name+"/"+mode.name, func(t *testing.T) {
				var prereq *api.PrerequisiteAttestation
				if branch.withPrereq {
					prereq = &api.PrerequisiteAttestation{
						TaskRevision: 1,
						TargetBranch: "v2",
						BaseCommit:   "0123456789abcdef0123456789abcdef01234567",
						VerifiedIDs:  []string{"20261219-prereq-task"},
					}
				}
				slug := branch.name + "-" + mode.name
				session, probe, task, journal, _ := newStaleClaimJournalFixture(t, slug, prereq)
				probe.policyErr = branch.policyErr
				if mode.inject != nil {
					mode.inject(t)
				}

				callbackCalls := 0
				var refreshed func() error
				if !branch.withPrereq {
					refreshed = func() error {
						callbackCalls++
						return branch.callbackErr
					}
				}

				claimKey := journal.Value.ClaimKey
				execID := journal.Value.ExecutionID
				grant, err := claimJournaled(t.Context(), session, journal, refreshed)
				testassert.Err(t, err)
				testassert.Eq(t, grant.Token, "")
				testassert.True(t, api.IsCode(err, branch.wantCode), "want code %s, got %v", branch.wantCode, err)
				var apiErr *api.Error
				testassert.True(t, errors.As(err, &apiErr), "missing api.Error in %v", err)
				testassert.True(t, apiErr.Message != "", "empty api.Error message")
				if branch.wantCause != nil {
					testassert.True(t, errors.Is(err, branch.wantCause), "missing cause %v in %v", branch.wantCause, err)
				}
				var failure *command.Failure
				testassert.Eq(t, errors.As(err, &failure), mode.wantWrapped)
				if mode.wantSaveErr != nil {
					testassert.True(t, errors.Is(err, mode.wantSaveErr), "missing save error %v in %v", mode.wantSaveErr, err)
				} else {
					testassert.False(t, errors.Is(err, errPersist) || errors.Is(err, errSync), "unexpected save error in %v", err)
				}
				testassert.False(t, strings.Contains(err.Error(), claimKey) || strings.Contains(err.Error(), execID), "error leaked claim payload: %v", err)

				plainStatus, plainOut, plainErr := runPlainExit(func() int { return exitLaunch(err) })
				testassert.Eq(t, plainStatus, 1)
				testassert.Eq(t, plainOut, "")
				testassert.True(t, strings.Contains(plainErr, apiErr.Message), "plain stderr missing cause %q: %q", apiErr.Message, plainErr)
				testassert.False(t, strings.Contains(plainErr, claimKey) || strings.Contains(plainErr, execID), "plain stderr leaked claim payload: %q", plainErr)

				jsonStatus, jsonOut, jsonErr := runJSON(func() int { return exitLaunch(err) })
				testassert.Eq(t, jsonStatus, 1)
				testassert.Eq(t, jsonOut, "")
				var payload struct {
					Error command.Notice `json:"error"`
				}
				testassert.NoErr(t, json.Unmarshal([]byte(jsonErr), &payload))
				testassert.Eq(t, payload.Error.Code, branch.wantCode)
				testassert.True(t, strings.Contains(payload.Error.Message, apiErr.Message), "json error missing cause %q: %q", apiErr.Message, payload.Error.Message)
				testassert.False(t, strings.Contains(payload.Error.Message, claimKey) || strings.Contains(payload.Error.Message, execID), "json error leaked claim payload: %q", payload.Error.Message)

				if mode.wantSaveErr != nil {
					saveText := mode.wantSaveErr.Error()
					testassert.True(t, strings.Contains(plainErr, saveText), "plain stderr missing save error %q: %q", saveText, plainErr)
					testassert.True(t, strings.Contains(payload.Error.Message, saveText), "json error missing save error %q: %q", saveText, payload.Error.Message)
				} else {
					testassert.False(t, strings.Contains(plainErr, errPersist.Error()) || strings.Contains(plainErr, errSync.Error()), "plain stderr reported unexpected save error: %q", plainErr)
					testassert.False(t, strings.Contains(payload.Error.Message, errPersist.Error()) || strings.Contains(payload.Error.Message, errSync.Error()), "json error reported unexpected save error: %q", payload.Error.Message)
				}

				testassert.Eq(t, len(probe.claimKeys), 1)
				testassert.Eq(t, probe.policyCalls, branch.wantPolicyCalls)
				testassert.Eq(t, callbackCalls, branch.wantCallbackCalls)
				testassert.Eq(t, journal.Value.Phase, mode.wantMemory)
				testassert.NoErr(t, journal.Close())

				saved, found, err := session.PeekAction("claim-journal-test", task.TaskID)
				testassert.NoErr(t, err)
				testassert.True(t, found)
				testassert.Eq(t, saved.Phase, mode.wantDisk)

				shown, err := session.Project.Show(t.Context(), task.TaskID)
				testassert.NoErr(t, err)
				testassert.Eq(t, shown.State, "todo")
				testassert.True(t, shown.Claim == nil)
			})
		}
	}
}

func TestClaimJournalPolicyRefreshSuccessRetriesOnceWithSameKey(t *testing.T) {
	t.Run("retries-after-save", func(t *testing.T) {
		session, probe, task, journal, frozen := newStaleClaimJournalFixture(t, "refresh-ok", nil)
		originalKey := journal.Value.ClaimKey
		diskSavedBeforeRetry := false
		probe.onClaim = func(call int, key string, req api.ClaimRequest) {
			if call != 2 {
				return
			}
			saved, found, err := session.PeekAction("claim-journal-test", task.TaskID)
			testassert.NoErr(t, err)
			testassert.True(t, found)
			testassert.Eq(t, saved.ClaimKey, originalKey)
			testassert.True(t, saved.ClaimInput != nil)
			testassert.Eq(t, saved.ClaimInput.PolicyRevision, frozen+1)
			testassert.Eq(t, saved.ClaimInput.BranchMode, config.GitBranchModeMainOnly)
			diskSavedBeforeRetry = true
		}

		callbackCalls := 0
		grant, err := claimJournaled(t.Context(), session, journal, func() error {
			callbackCalls++
			testassert.Eq(t, session.PolicyRevision(), frozen+1)
			testassert.Eq(t, session.BranchMode(), config.GitBranchModeMainOnly)
			return nil
		})
		testassert.NoErr(t, err)
		testassert.True(t, diskSavedBeforeRetry)
		testassert.Eq(t, len(probe.claimKeys), 2)
		testassert.Eq(t, probe.claimKeys[0], originalKey)
		testassert.Eq(t, probe.claimKeys[1], originalKey)
		testassert.Eq(t, probe.claimReqs[0].PolicyRevision, frozen)
		testassert.Eq(t, probe.claimReqs[1].PolicyRevision, frozen+1)
		testassert.Eq(t, probe.claimReqs[0].BranchMode, config.GitBranchModeMainDevelop)
		testassert.Eq(t, probe.claimReqs[1].BranchMode, config.GitBranchModeMainOnly)
		testassert.Eq(t, probe.policyCalls, 1)
		testassert.Eq(t, callbackCalls, 1)
		testassert.True(t, grant.Claim.BranchSnapshot != nil)
		testassert.Eq(t, grant.Claim.BranchSnapshot.BranchMode, config.GitBranchModeMainOnly)
		testassert.NoErr(t, journal.Close())

		saved, found, err := session.PeekAction("claim-journal-test", task.TaskID)
		testassert.NoErr(t, err)
		testassert.True(t, found)
		testassert.Eq(t, saved.ClaimKey, originalKey)
		testassert.True(t, saved.ClaimInput != nil)
		testassert.Eq(t, saved.ClaimInput.PolicyRevision, frozen+1)
		testassert.Eq(t, saved.ClaimInput.BranchMode, config.GitBranchModeMainOnly)
	})

	t.Run("still-stale-only-retries-once", func(t *testing.T) {
		session, probe, task, journal, frozen := newStaleClaimJournalFixture(t, "refresh-still-stale", nil)
		originalKey := journal.Value.ClaimKey
		probe.onClaim = func(call int, _ string, _ api.ClaimRequest) {
			if call == 2 {
				policyMode(t, session, config.GitBranchModeMainDevelop)
			}
		}

		_, err := claimJournaled(t.Context(), session, journal, nil)
		testassert.True(t, api.IsCode(err, api.CodePolicyRevisionStale), "want policy_revision_stale, got %v", err)
		testassert.Eq(t, len(probe.claimKeys), 2)
		testassert.Eq(t, probe.claimKeys[0], originalKey)
		testassert.Eq(t, probe.claimKeys[1], originalKey)
		testassert.Eq(t, probe.claimReqs[0].PolicyRevision, frozen)
		testassert.Eq(t, probe.claimReqs[1].PolicyRevision, frozen+1)
		testassert.NoErr(t, journal.Close())

		shown, err := session.Project.Show(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, shown.State, "todo")
		testassert.True(t, shown.Claim == nil)
	})
}
