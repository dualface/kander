package review

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

var remoteDispositionCommands = map[string]bool{"plan": true, "aggregate": true, "close": true, "progress": true, "extend-plan": true, "advance": true, "assign": true, "disposition": true, "interpret": true, "map-legacy": true, "abandon": true, "confirm": true, "publication": true}

func runRemoteDisposition(cfg *config.Config, args []string) int {
	if err := remote.RequireBinding(cfg); err != nil {
		return dispositionFailure(err)
	}
	action, cwd, input := args[0], args[1], args[2]
	if !remoteDispositionCommands[action] {
		return dispositionFailure(archiveError("review " + action + " is not available in server mode yet"))
	}
	if !filepath.IsAbs(cwd) {
		return dispositionFailure(archiveError("absolute CWD required"))
	}
	cwd = canonicalEvidenceCWD(cwd)
	if schemaCommand(action) && command.IsStdinPath(input) {
		if _, err := command.ReadInput(input, command.MaxJSONInputBytes); err != nil {
			return dispositionFailure(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if action == "publication" {
		session, err := remote.OpenReadOnly(ctx, cfg, cwd)
		if err != nil {
			return dispositionFailure(err)
		}
		view, err := readPublicationView(ctx, session, input)
		if err != nil {
			return dispositionFailure(err)
		}
		return printMaterial(view)
	}
	session, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return dispositionFailure(err)
	}
	operationCtx, finishOperation := session.OperationContext(ctx)
	defer finishOperation()
	ctx = operationCtx

	var out json.RawMessage
	var typed any
	var changed []string
	switch action {
	case "confirm":
		confirmed, confirmErr := confirmPublication(ctx, session, input, args[3])
		if confirmErr != nil {
			return dispositionFailure(confirmErr)
		}
		return printMaterial(confirmed)
	case "plan":
		var p board.ReviewPlan
		if err = readPlanArchiveJSON(input, &p); err == nil {
			if !filepath.IsAbs(p.CWD) || !board.SameReviewCWD(canonicalEvidenceCWD(p.CWD), cwd) {
				err = archiveError("plan CWD mismatch")
			} else {
				p.CWD = cwd
				err = validatePlanGit(p)
			}
		}
		if err == nil {
			attachPlanDeliveryStats(ctx, cwd, &p, session.Client.Protocol() >= deliveryStatsProtocol)
			out, err = sendReviewPlan(ctx, session, p)
			changed = p.TaskIDs
		}
		typed = &map[string]any{}
	case "aggregate":
		out, err = session.AggregateReview(ctx, input)
		typed = &board.ReviewBatchView{}
	case "progress":
		out, err = session.Project.ReviewProgress(ctx, input)
		typed = &board.ReviewProgress{}
	case "extend-plan", "advance", "assign", "disposition", "interpret", "map-legacy", "abandon":
		out, changed, err = remoteEvidenceAction(ctx, session, cwd, action, input, args)
		if action == "map-legacy" {
			changed = nil
		}
		typed = &map[string]any{}
	case "close":
		var r board.ReviewCloseRequest
		if err = readArchiveJSON(input, &r); err == nil {
			var v board.ReviewBatchView
			if v, err = remoteBatchView(ctx, session, r.BatchID); err == nil {
				var evidence board.ReviewGitEvidence
				if evidence, err = closureEvidence(cwd, v, r); err == nil {
					payload := map[string]any{"request": r, "evidence": evidence}
					proof, authorityErr := session.ReviewAuthority(ctx, "review-close:"+r.BatchID, payload, v.Batch.TaskIDs)
					err = authorityErr
					changed = v.Batch.TaskIDs
					if err == nil {
						out, err = session.Project.ReviewClose(ctx, client.NewKey(), map[string]any{"request": r, "evidence": evidence}, proof)
					}
				}
			}
		}
		typed = &board.ReviewClosure{}
	}
	if err != nil {
		return dispositionFailure(err)
	}
	if err := json.Unmarshal(out, typed); err != nil {
		return dispositionFailure(err)
	}
	if view, ok := typed.(*board.ReviewBatchView); ok && command.JSON() {
		return printDisposition(aggregateResult(view))
	}
	if revision := cardRevision(ctx, session, changed); revision > 0 {
		switch value := typed.(type) {
		case *map[string]any:
			(*value)["card_revision"] = revision
		case *board.ReviewClosure:
			return printDisposition(closureResult{ReviewClosure: *value, CardRevision: revision})
		}
	}
	return printDisposition(typed)
}

func printDisposition(result any) int { return printObject(result, true) }

func printMaterial(result any) int { return printObject(result, false) }

func printObject(result any, escapeHTML bool) int {
	if command.JSON() {
		return command.Result(result)
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(escapeHTML)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		return dispositionFailure(err)
	}
	fmt.Fprint(os.Stdout, out.String())
	return 0
}

func remoteBatchView(ctx context.Context, session *remote.Session, batch string) (board.ReviewBatchView, error) {
	raw, err := session.Project.ReviewBatchView(ctx, batch)
	return unmarshalJSON[board.ReviewBatchView](raw, err)
}

func closureEvidence(cwd string, v board.ReviewBatchView, r board.ReviewCloseRequest) (board.ReviewGitEvidence, error) {
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	if !board.ReviewNeedsGit(board.ReviewPlanBatch{Base: v.Batch.Base, TargetCommit: v.Batch.TargetCommit, Requirements: v.Batch.Requirements}) {
		edges, _, err := board.ReviewClosureEdges(v, r)
		if err != nil {
			return board.ReviewGitEvidence{}, err
		}
		return board.ReviewGitEvidence{CWD: cwd, Head: "N/A", NotApplicable: "review-plan: all roles explicitly N/A; no Git target", VerifiedAt: now(), Edges: edges}, nil
	}
	if _, err := verifyBatchHead(cwd, v.Batch); err != nil {
		return board.ReviewGitEvidence{}, err
	}
	if err := verifyFixCommitClaims(cwd, v, r); err != nil {
		return board.ReviewGitEvidence{}, err
	}
	edges, _, err := board.ReviewClosureEdges(v, r)
	if err != nil {
		return board.ReviewGitEvidence{}, err
	}
	for _, edge := range edges {
		if err := verifyGitEdge(cwd, edge); err != nil {
			return board.ReviewGitEvidence{}, err
		}
	}
	mechanical, err := verifyMechanicalGit(cwd, v, r)
	if err != nil {
		return board.ReviewGitEvidence{}, err
	}
	observed, err := verifyBatchHead(cwd, v.Batch)
	if err != nil {
		return board.ReviewGitEvidence{}, err
	}
	return closureGitEvidence(cwd, v.Batch, mechanical, edges, observed), nil
}

func readRemoteResource(ctx context.Context, session *remote.Session, kind, id string, value any) error {
	raw, err := session.Project.ReviewResource(ctx, kind, id)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, value)
}

func readRunBoundAction[T any](input string, runID func(T) string, runMembers func(string) error) (any, error) {
	var request T
	if err := readArchiveJSON(input, &request); err != nil {
		return nil, err
	}
	if err := runMembers(runID(request)); err != nil {
		return nil, err
	}
	return request, nil
}

func remoteEvidenceAction(ctx context.Context, session *remote.Session, cwd, action, input string, args []string) (json.RawMessage, []string, error) {
	var payload any
	var tasks []string
	var err error
	runMembers := func(id string) error {
		var run board.ReviewRun
		if err := readRemoteResource(ctx, session, "runs", id, &run); err != nil {
			return err
		}
		tasks = run.TaskIDs
		return nil
	}
	switch action {
	case "extend-plan":
		var request board.ReviewPlanExtension
		if err := readExtensionArchiveJSON(input, &request); err != nil {
			return nil, nil, err
		}
		var plan board.ReviewPlan
		if err := readRemoteResource(ctx, session, "plans", request.PlanID, &plan); err != nil {
			return nil, nil, err
		}
		tasks = plan.TaskIDs
		if len(tasks) != 1 {
			return nil, nil, newGate(2, "review.single_task_required")
		}
		if request.Batch != nil && request.Batch.TaskIDs[0] != tasks[0] || request.ReleaseObligation != nil && request.ReleaseObligation.TaskIDs[0] != tasks[0] {
			return nil, nil, newGate(2, "review.batch_task_mismatch")
		}
		if request.ResolveBatch != nil {
			out, err := remoteResolveBatch(ctx, session, cwd, request)
			return out, tasks, err
		}
		if request.Batch != nil && board.ReviewNeedsGit(*request.Batch) {
			if err := verifyPlannedBatchGit(cwd, *request.Batch); err != nil {
				return nil, nil, err
			}
		}
		if len(request.RetargetBatches) > 0 {
			if err := verifyRetargetGit(cwd, plan, request); err != nil {
				return nil, nil, err
			}
		}
		attachExtensionDeliveryStats(ctx, cwd, plan, &request, session.Client.Protocol() >= deliveryStatsProtocol)
		request.PolicyRevision = 0
		payload = request
	case "advance":
		var request board.ReviewBatchAdvance
		if err := readArchiveJSON(input, &request); err != nil {
			return nil, nil, err
		}
		var batch board.ReviewBatch
		if err := readRemoteResource(ctx, session, "batches", request.BatchID, &batch); err != nil {
			return nil, nil, err
		}
		if batch.PlanID == "" {
			return nil, nil, archiveError("batch has no review plan")
		}
		if err := verifyClosureHead(cwd, request.Advance.Target); err != nil {
			return nil, nil, err
		}
		if err := validateReviewAdvance(reviewContext{root: cwd, commit: request.Advance.Target}, request.Advance, batch.TaskIDs); err != nil {
			return nil, nil, err
		}
		var plan board.ReviewPlan
		if err := readRemoteResource(ctx, session, "plans", batch.PlanID, &plan); err != nil {
			return nil, nil, err
		}
		tasks, payload = plan.TaskIDs, request
	case "assign":
		payload, err = readRunBoundAction(input, func(r board.ReviewAssignment) string { return r.RunID }, runMembers)
	case "disposition":
		var request board.ReviewDisposition
		if err := readArchiveJSON(input, &request); err != nil {
			return nil, nil, err
		}
		if err := request.RejectRetiredFields(); err != nil {
			return nil, nil, err
		}
		revision, err := strconv.ParseUint(args[3], 10, 64)
		if err != nil {
			return nil, nil, err
		}
		tasks = []string{request.TaskID}
		payload = map[string]any{"disposition": request, "expected_revision": revision}
	case "interpret":
		payload, err = readRunBoundAction(input, func(r board.ReviewInterpretation) string { return r.RunID }, runMembers)
	case "map-legacy":
		payload, err = readRunBoundAction(input, func(r board.LegacyFindingMap) string { return r.RunID }, runMembers)
	case "abandon":
		payload, err = readRunBoundAction(input, func(r board.ReviewAbandonRequest) string { return r.RunID }, runMembers)
	}
	if err != nil {
		return nil, nil, err
	}
	out, err := sendEvidenceAction(ctx, session, action, payload, tasks)
	return out, tasks, err
}

func sendEvidenceAction(ctx context.Context, session *remote.Session, action string, payload any, tasks []string) (json.RawMessage, error) {
	proof, err := session.ReviewAuthority(ctx, "review-"+action, payload, tasks)
	if err != nil {
		return nil, err
	}
	if extension, ok := payload.(board.ReviewPlanExtension); ok {
		return sendWithPolicy(ctx, session, func(revision uint64, key string) (json.RawMessage, error) {
			extension.PolicyRevision = revision
			sent, err := proof.WithPolicyRevision(revision)
			if err != nil {
				return nil, err
			}
			return session.Project.ReviewAction(ctx, key, action, extension, sent)
		})
	}
	return session.Project.ReviewAction(ctx, client.NewKey(), action, payload, proof)
}

func remoteResolveBatch(ctx context.Context, session *remote.Session, cwd string, extension board.ReviewPlanExtension) (json.RawMessage, error) {
	raw, err := session.Project.ReviewAction(ctx, client.NewKey(), "resolution-facts", extension, nil)
	facts, err := unmarshalJSON[board.ReviewResolutionFacts](raw, err)
	if err != nil {
		return nil, err
	}
	for _, edge := range facts.Edges {
		if session.Info.Remote != "" {
			for _, commit := range []string{edge.Ancestor, edge.Descendant} {
				if err := session.FetchCommit(ctx, cwd, commit); err != nil {
					return nil, err
				}
			}
		}
		if err := verifyGitEdge(cwd, edge); err != nil {
			return nil, err
		}
	}
	payload := api.ReviewResolution{Extension: extension, Facts: facts, Git: board.ReviewResolutionGit{CWD: facts.CWD, Edges: facts.Edges, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano)}}
	proof, err := session.ReviewAuthority(ctx, "review-resolve-batch", payload, facts.TaskIDs)
	if err != nil {
		return nil, err
	}
	return session.Project.ReviewAction(ctx, client.NewKey(), "resolve-batch", payload, proof)
}

func sendReviewPlan(ctx context.Context, session *remote.Session, p board.ReviewPlan) (json.RawMessage, error) {
	p.PolicyRevision = 0
	proof, err := session.ReviewAuthority(ctx, "review-plan", p, p.TaskIDs)
	if err != nil {
		return nil, err
	}
	return sendWithPolicy(ctx, session, func(revision uint64, key string) (json.RawMessage, error) {
		p.PolicyRevision = revision
		sent, err := proof.WithPolicyRevision(revision)
		if err != nil {
			return nil, err
		}
		return session.Project.ReviewPlan(ctx, key, p, sent)
	})
}

func sendWithPolicy(ctx context.Context, session *remote.Session, send func(revision uint64, key string) (json.RawMessage, error)) (json.RawMessage, error) {
	key := client.NewKey()
	var out json.RawMessage
	err := session.WithCurrentPolicy(ctx, func(revision uint64, _ string) error {
		var sendErr error
		out, sendErr = send(revision, key)
		return sendErr
	}, nil)
	return out, err
}

func aggregateResult(view *board.ReviewBatchView) any {
	data, err := json.Marshal(view)
	if err != nil {
		return view
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &fields); err != nil {
		return view
	}
	hash, _ := json.Marshal(board.ReviewViewDigest(*view))
	fields["view_hash"] = hash
	return fields
}
