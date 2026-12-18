package review

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

func newFinishCommand() *cobra.Command {
	var basisFlags []string
	var bases map[string]string
	c := command.RequireProject(&cobra.Command{
		Use:  "finish <absolute-CWD> <batch-id>",
		Args: command.Args(2, 2),
		PreRunE: func(_ *cobra.Command, _ []string) error {
			var err error
			bases, err = parseBasisFlags(basisFlags)
			return err
		},
		RunE: func(_ *cobra.Command, args []string) error {
			return runFinishCommand(args[0], args[1], bases)
		},
	})
	c.Flags().StringArrayVar(&basisFlags, "basis", nil, "")
	return c
}

func parseBasisFlags(values []string) (map[string]string, error) {
	bases := map[string]string{}
	for _, value := range values {
		role, text, ok := strings.Cut(value, "=")
		trimmed := strings.TrimSpace(text)
		switch {
		case !ok || trimmed == "":
			return nil, command.Usage("review.finish_basis_format", command.Escape(value))
		case role != "PMQA" && role != "Security":
			return nil, command.Usage("review.finish_basis_role", command.Escape(role))
		case bases[role] != "":
			return nil, command.Usage("review.finish_basis_repeated", role)
		}
		bases[role] = trimmed
	}
	return bases, nil
}

func runFinishCommand(cwd, batchID string, bases map[string]string) error {
	cfg, err := config.Load(true)
	if err != nil {
		return command.Exit(dispositionFailure(err))
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return command.Exit(dispositionFailure(err))
	}
	if !filepath.IsAbs(cwd) {
		return command.Exit(dispositionFailure(archiveError("absolute CWD required")))
	}
	cwd = canonicalEvidenceCWD(cwd)
	if !board.ValidReviewID(batchID) {
		return command.Exit(dispositionFailure(archiveError("batch_id")))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	session, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return command.Exit(dispositionFailure(err))
	}
	operationCtx, finishOperation := session.OperationContext(ctx)
	defer finishOperation()
	ctx = operationCtx

	closure, err := executeReviewFinish(ctx, session, cwd, batchID, bases)
	if err != nil {
		var usage *command.UsageError
		if errors.As(err, &usage) {
			return err
		}
		return command.Exit(dispositionFailure(err))
	}
	return command.Exit(printDisposition(closure))
}

func executeReviewFinish(ctx context.Context, session *remote.Session, cwd, batchID string, bases map[string]string) (board.ReviewClosure, error) {
	view, err := remoteBatchView(ctx, session, batchID)
	if err != nil {
		return board.ReviewClosure{}, err
	}
	if len(view.Batch.TaskIDs) != 1 {
		return board.ReviewClosure{}, newGate(2, "review.finish_multi_card_batch", batchID, len(view.Batch.TaskIDs))
	}
	task, err := session.Project.Show(ctx, view.Batch.TaskIDs[0])
	if err != nil {
		return board.ReviewClosure{}, err
	}
	if group := board.TaskGroupFrom(task.Text); group != "" {
		return board.ReviewClosure{}, newGate(2, "review.finish_task_group_batch", batchID, task.TaskID, group)
	}
	author := ""
	if task.Claim != nil {
		author = strings.TrimSpace(task.Claim.Owner)
	}
	if author == "" {
		return board.ReviewClosure{}, newGate(2, "review.finish_missing_owner", view.Batch.TaskIDs[0])
	}
	req, err := buildFinishCloseRequest(view, author, bases)
	if err != nil {
		return board.ReviewClosure{}, err
	}
	evidence, err := closureEvidence(cwd, view, req)
	if err != nil {
		return board.ReviewClosure{}, err
	}

	rawAgg, err := session.AggregateReview(ctx, batchID)
	if err != nil {
		return board.ReviewClosure{}, err
	}
	aggView, err := unmarshalJSON[board.ReviewBatchView](rawAgg, nil)
	if err != nil {
		return board.ReviewClosure{}, err
	}
	if aggView.Batch.Revision != view.Batch.Revision || board.ReviewViewDigest(aggView) != req.ViewHash {
		nextReq, nextErr := buildFinishCloseRequest(aggView, author, bases)
		if nextErr != nil {
			return board.ReviewClosure{}, finishBatchChangedError(batchID, nextErr)
		}
		nextEvidence, nextErr := closureEvidence(cwd, aggView, nextReq)
		if nextErr != nil {
			return board.ReviewClosure{}, finishBatchChangedError(batchID, nextErr)
		}
		view, req, evidence = aggView, nextReq, nextEvidence
	}

	payload := map[string]any{"request": req, "evidence": evidence}
	proof, err := session.ReviewAuthority(ctx, "review-close:"+batchID, payload, view.Batch.TaskIDs)
	if err != nil {
		return board.ReviewClosure{}, err
	}
	rawClose, err := session.Project.ReviewClose(ctx, client.NewKey(), payload, proof)
	if err != nil {
		return board.ReviewClosure{}, wrapFinishCloseError(ctx, session, batchID, req.ExpectedRevision, req.ViewHash, err)
	}
	return unmarshalJSON[board.ReviewClosure](rawClose, nil)
}

func buildFinishCloseRequest(view board.ReviewBatchView, author string, bases map[string]string) (board.ReviewCloseRequest, error) {
	batchID := view.Batch.BatchID
	if len(view.Batch.TaskIDs) != 1 {
		return board.ReviewCloseRequest{}, newGate(2, "review.finish_multi_card_batch", batchID, len(view.Batch.TaskIDs))
	}
	author = strings.TrimSpace(author)
	if author == "" {
		return board.ReviewCloseRequest{}, newGate(2, "review.finish_missing_owner", view.Batch.TaskIDs[0])
	}
	var requiredRoles []string
	for _, role := range slices.Sorted(maps.Keys(view.Batch.Requirements)) {
		if view.Batch.Requirements[role] == "required" {
			requiredRoles = append(requiredRoles, role)
		}
	}
	for _, role := range requiredRoles {
		if role != "PMQA" && role != "Security" {
			return board.ReviewCloseRequest{}, newGate(2, "review.finish_unsupported_required_role", batchID, role)
		}
		if bases[role] == "" {
			return board.ReviewCloseRequest{}, command.Usage("review.finish_missing_basis", role)
		}
	}
	for _, role := range slices.Sorted(maps.Keys(bases)) {
		if view.Batch.Requirements[role] != "required" {
			return board.ReviewCloseRequest{}, command.Usage("review.finish_unexpected_basis", role)
		}
	}
	for _, rv := range view.Runs {
		if rv.FindingsStatus == "pending" {
			return board.ReviewCloseRequest{}, newGate(2, "review.finish_pending_interpret", batchID, rv.Run.RunID)
		}
	}

	runsByID := make(map[string]board.ReviewRunView, len(view.Runs))
	referenced := make(map[string]bool, len(view.Runs))
	var failedRuns []string
	for _, rv := range view.Runs {
		runsByID[rv.Run.RunID] = rv
		if rv.Run.PreviousRunID != "" {
			referenced[rv.Run.PreviousRunID] = true
		}
		if rv.Run.ExecutionStatus != "ok" {
			failedRuns = append(failedRuns, rv.Run.RunID)
		}
	}
	slices.Sort(failedRuns)

	for _, role := range requiredRoles {
		hasOK := false
		for _, rv := range view.Runs {
			if rv.Run.Role == role && rv.Run.ExecutionStatus == "ok" {
				hasOK = true
				break
			}
		}
		if !hasOK {
			return board.ReviewCloseRequest{}, newGate(2, "review.finish_no_successful_run", batchID, role)
		}
	}
	if len(failedRuns) > 0 {
		return board.ReviewCloseRequest{}, newGate(2, "review.finish_failed_runs", batchID, strings.Join(failedRuns, ", "))
	}

	roles := make(map[string]board.ReviewRoleConclusion, len(requiredRoles))
	for _, role := range requiredRoles {
		var okRuns []board.ReviewRunView
		var heads []board.ReviewRunView
		for _, rv := range view.Runs {
			if rv.Run.Role != role || rv.Run.ExecutionStatus != "ok" {
				continue
			}
			okRuns = append(okRuns, rv)
			if !referenced[rv.Run.RunID] {
				heads = append(heads, rv)
			}
		}
		if len(heads) == 0 {
			return board.ReviewCloseRequest{}, newGate(2, "review.finish_role_cycle", batchID, role)
		}
		if len(heads) > 1 {
			headIDs := make([]string, len(heads))
			for i, h := range heads {
				headIDs[i] = h.Run.RunID
			}
			slices.Sort(headIDs)
			return board.ReviewCloseRequest{}, newGate(2, "review.finish_multiple_heads", batchID, role, strings.Join(headIDs, ", "))
		}
		head := heads[0]
		chain := map[string]bool{}
		current := head.Run
		for {
			if chain[current.RunID] {
				return board.ReviewCloseRequest{}, newGate(2, "review.finish_role_cycle", batchID, role)
			}
			chain[current.RunID] = true
			if current.PreviousRunID == "" {
				break
			}
			prev, ok := runsByID[current.PreviousRunID]
			if !ok {
				return board.ReviewCloseRequest{}, newGate(2, "review.finish_missing_predecessor", batchID, role, current.RunID, current.PreviousRunID)
			}
			current = prev.Run
		}
		var offChain []string
		for _, rv := range okRuns {
			if !chain[rv.Run.RunID] {
				offChain = append(offChain, rv.Run.RunID)
			}
		}
		if len(offChain) > 0 {
			slices.Sort(offChain)
			return board.ReviewCloseRequest{}, newGate(2, "review.finish_superseded_runs", batchID, role, strings.Join(offChain, ", "))
		}
		roles[role] = board.ReviewRoleConclusion{
			RunID:    head.Run.RunID,
			PassedAt: head.Run.Commit,
			Basis:    bases[role],
		}
	}

	req := board.ReviewCloseRequest{
		BatchID:          batchID,
		ExpectedRevision: view.Batch.Revision,
		ViewHash:         board.ReviewViewDigest(view),
		Author:           author,
		Roles:            roles,
		ResolvedFailures: map[string]string{},
		Opinions:         []board.ReviewOpinion{},
	}
	if _, _, err := board.ReviewClosureEdges(view, req); err != nil {
		return board.ReviewCloseRequest{}, classifyFinishClosureError(batchID, err)
	}
	return req, nil
}

func classifyFinishClosureError(batchID string, err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "mechanical exception requires"):
		return newGate(2, "review.finish_mechanical_required", batchID, msg)
	case strings.Contains(msg, "report needs review interpret"):
		return newGate(2, "review.finish_pending_interpret", batchID, msg)
	case strings.Contains(msg, "failed run requires"):
		return newGate(2, "review.finish_failed_runs", batchID, msg)
	case strings.Contains(msg, "unconnected successful role run"):
		return newGate(2, "review.finish_superseded_runs_detail", batchID, msg)
	default:
		return newGate(2, "review.finish_closure_rejected", batchID, msg)
	}
}

func finishBatchChangedError(batchID string, err error) error {
	code, reason := command.Describe(err)
	return &command.Failure{
		Code:    code,
		Status:  2,
		Message: config.Text("review.finish_batch_changed", batchID, reason),
		Err:     err,
	}
}

func wrapFinishCloseError(ctx context.Context, session *remote.Session, batchID string, expectedRevision uint64, expectedViewHash string, err error) error {
	if client.IsUnreachable(err) {
		return err
	}
	code, reason := command.Describe(err)
	if strings.Contains(err.Error(), "close target/revision/view CAS") {
		return &command.Failure{
			Code:    code,
			Status:  2,
			Message: config.Text("review.finish_batch_changed", batchID, reason),
			Err:     err,
		}
	}
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		if session != nil && finishBatchViewChanged(ctx, session, batchID, expectedRevision, expectedViewHash) {
			return &command.Failure{
				Code:    code,
				Status:  2,
				Message: config.Text("review.finish_batch_changed_handle", batchID, reason),
				Err:     err,
			}
		}
		return &command.Failure{
			Code:    code,
			Status:  2,
			Message: config.Text("review.finish_server_rejected", batchID, reason),
			Err:     err,
		}
	}
	return err
}

func finishBatchViewChanged(ctx context.Context, session *remote.Session, batchID string, expectedRevision uint64, expectedViewHash string) bool {
	currentView, err := remoteBatchView(ctx, session, batchID)
	if err != nil {
		return false
	}
	return currentView.Batch.Revision != expectedRevision || board.ReviewViewDigest(currentView) != expectedViewHash
}
