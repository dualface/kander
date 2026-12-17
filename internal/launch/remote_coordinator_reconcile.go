package launch

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

var (
	coordinatorTimeout      = 30 * time.Second
	reconcileVerifyTimeout  = 5 * time.Minute
	reconcileRequestTimeout = 60 * time.Second
)

const (
	codeReconcileVerifyInterrupted = "reconcile_verify_interrupted"
	codeReconcileNotSent           = "reconcile_not_sent"
	codeReconcileResultUnknown     = "reconcile_result_unknown"
)

func reconcilePathHint(path string) string {
	if command.IsStdinPath(path) {
		return "<observations.json>"
	}
	return path
}

func remoteReconcile(parent, requestCtx context.Context, session *remote.Session, cwd, path string, request board.CoordinatorReconcile) (board.CoordinatorCheckpoint, error) {
	localCWD := request.CWD
	if localCWD == "" {
		localCWD = cwd
	}
	request.CWD = "project:" + session.Info.ID
	facts, err := session.Project.CoordinatorFacts(requestCtx, request.GroupID, request)
	if err != nil {
		return board.CoordinatorCheckpoint{}, err
	}
	checks, err := reconcileGitChecks(parent, session, localCWD, path, facts)
	if err != nil {
		return board.CoordinatorCheckpoint{}, err
	}
	proof, err := session.CoordinatorAuthority(request.GroupID, nil)
	if err != nil {
		return board.CoordinatorCheckpoint{}, err
	}
	checkpoint, err := postReconcile(parent, session, path, api.GroupReconcile{Request: request, Checks: checks}, proof)
	if err != nil {
		return checkpoint, err
	}
	blocked := checkpoint.BlockedMembers()
	if len(blocked) > 0 && len(blocked) == len(checkpoint.Members) {
		err = &board.CoordinatorBlockedError{Group: request.GroupID, Reason: checkpoint.Members[blocked[0]].Blocked.Reason}
	}
	if len(blocked) == 0 {
		if warning := cleanGroupEvidence(parent, session, request.GroupID, localCWD).Warning(); warning != "" {
			command.Notify("evidence_cleanup", warning)
		}
	}
	return checkpoint, err
}

var cleanGroupEvidence = func(ctx context.Context, session *remote.Session, group, dir string) remote.EvidenceCleanupReport {
	return session.CleanGroupEvidence(ctx, group, dir)
}

func reconcileGitChecks(parent context.Context, session *remote.Session, cwd, path string, facts []board.CoordinatorGitFacts) ([]api.CoordinatorGitCheck, error) {
	ctx, cancel := context.WithTimeout(remote.WithFetchOnce(parent), reconcileVerifyTimeout)
	defer cancel()
	checks := make([]api.CoordinatorGitCheck, 0, len(facts))
	for _, fact := range facts {
		if check, found := verifiedFact(checks, fact); found {
			checks = append(checks, check)
			continue
		}
		err := verifyRemoteCoordinatorGitFacts(ctx, session, cwd, fact)
		if err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil) {
			return nil, &command.Failure{Code: codeReconcileVerifyInterrupted, Message: reconcileInterruptedMessage(session, describeCoordinatorFact(fact), err.Error(), reconcileVerifyTimeout, reconcilePathHint(path)), Err: err}
		}
		checks = append(checks, coordinatorGitCheck(fact, err))
	}
	return checks, nil
}

func verifiedFact(checks []api.CoordinatorGitCheck, fact board.CoordinatorGitFacts) (api.CoordinatorGitCheck, bool) {
	for _, check := range checks {
		if reflect.DeepEqual(check.Facts, fact) {
			return check, true
		}
	}
	return api.CoordinatorGitCheck{}, false
}

func describeCoordinatorFact(fact board.CoordinatorGitFacts) string {
	if d := fact.Delivery; d != nil {
		return config.Text("remote.reconcile_fact_delivery", d.TaskID, d.Commit)
	}
	g := fact.Integration
	return config.Text("remote.reconcile_fact_wrap_up", g.TaskID, g.DispatchID, g.IntegrationID)
}

func postReconcile(parent context.Context, session *remote.Session, path string, input api.GroupReconcile, proof client.Claim) (board.CoordinatorCheckpoint, error) {
	group := input.Request.GroupID
	hint := reconcilePathHint(path)
	if err := parent.Err(); err != nil {
		return board.CoordinatorCheckpoint{}, &command.Failure{Code: codeReconcileNotSent, Message: config.Text("remote.reconcile_not_sent", group, err.Error(), hint), Err: err}
	}
	ctx, cancel := context.WithTimeout(parent, reconcileRequestTimeout)
	defer cancel()
	checkpoint, err := session.Project.CoordinatorAction(ctx, client.NewKey(), group, "reconcile", input, proof)
	if err != nil && client.IsUnreachable(err) && ctx.Err() != nil {
		return checkpoint, &command.Failure{Code: codeReconcileResultUnknown, Message: config.Text("remote.reconcile_result_unknown", group, reconcileRequestTimeout, hint), Err: err}
	}
	return checkpoint, err
}

func reconcileInterruptedMessage(session *remote.Session, args ...any) string {
	id := "remote.reconcile_verify_interrupted"
	if api.IsLocalRemote(session.Info.Remote) {
		id = "remote.local_reconcile_verify_interrupted"
	}
	return config.Text(id, args...)
}
