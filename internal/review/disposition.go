package review

import (
	"context"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

var runDisposition = runRemoteDisposition

func runDispositionMode(action string, args []string) int {
	cfg, loadErr := config.Load(true)
	if loadErr != nil {
		return dispositionFailure(loadErr)
	}
	return runDisposition(cfg, append([]string{action}, args...))
}

func dispositionFailure(err error) int {
	if command.JSON() {
		return command.FailStatus(2, err)
	}
	userError(err.Error())
	return 2
}

func validatePlanGit(p board.ReviewPlan) error {
	for _, b := range p.Batches {
		if !board.ReviewNeedsGit(b) {
			continue
		}
		if err := verifyPlannedBatchGit(p.CWD, b); err != nil {
			return err
		}
	}
	return nil
}

func verifyPlannedBatchGit(cwd string, b board.ReviewPlanBatch) error {
	if err := verifyGitEdge(cwd, board.ReviewGitEdge{Ancestor: b.Base, Descendant: b.TargetCommit}); err != nil {
		return err
	}
	if board.ReviewNoDelivery(b) {
		_, err := verifyNoDeliveryHead(cwd, b.TargetCommit)
		return err
	}
	return nil
}

func verifyRetargetGit(cwd string, p board.ReviewPlan, x board.ReviewPlanExtension) error {
	for _, id := range slices.Sorted(maps.Keys(x.RetargetBatches)) {
		r := x.RetargetBatches[id]
		at := slices.IndexFunc(p.Batches, func(b board.ReviewPlanBatch) bool { return b.BatchID == id })
		if at < 0 {
			continue
		}
		next := board.ReviewPlanBatch{BatchID: id, Base: r.Base, TargetCommit: r.Target, Requirements: p.Batches[at].Requirements}
		if err := verifyPlannedBatchGit(cwd, next); err != nil {
			return err
		}
	}
	return nil
}

func verifyGitEdge(cwd string, e board.ReviewGitEdge) error {
	return verifyGitEdgeContext(context.Background(), cwd, e)
}

func verifyGitEdgeContext(ctx context.Context, cwd string, e board.ReviewGitEdge) error {
	for _, sha := range []string{e.Ancestor, e.Descendant} {
		if len(sha) != 40 && len(sha) != 64 || strings.Trim(sha, "0123456789abcdef") != "" {
			return archiveError("full commit SHA required")
		}
		out, _, code, err := gitCommandContext(ctx, []string{"cat-file", "-t", sha}, cwd, "")
		if err != nil {
			return err
		}
		if code != 0 || strings.TrimSpace(out) != "commit" {
			return archiveError("Git commit required: " + sha)
		}
	}
	_, _, code, err := gitCommandContext(ctx, []string{"merge-base", "--is-ancestor", e.Ancestor, e.Descendant}, cwd, "")
	if err != nil {
		return err
	}
	if code != 0 {
		return archiveError("Git ancestry: " + e.Ancestor + " / " + e.Descendant)
	}
	return nil
}

func verifyClosureHead(cwd, target string) error {
	head, _, code, err := gitCommand([]string{"rev-parse", "HEAD"}, cwd, "")
	if err != nil {
		return err
	}
	ok, status := gitStatus(cwd)
	if code != 0 || strings.TrimSpace(head) != target || !ok || status != "" {
		return archiveError("closure requires clean worktree at final target HEAD")
	}
	return nil
}

func verifyNoDeliveryHead(cwd, target string) (string, error) {
	out, _, code, err := gitCommand([]string{"rev-parse", "HEAD"}, cwd, "")
	if err != nil {
		return "", err
	}
	head := strings.TrimSpace(out)
	if code != 0 || head == "" {
		return "", archiveError("Git HEAD required")
	}
	_, _, code, err = gitCommand([]string{"merge-base", "--is-ancestor", target, head}, cwd, "")
	if err != nil {
		return "", err
	}
	switch code {
	case 0:
		return head, nil
	case 1:
		return "", newGate(2, "review.no_delivery_target_not_in_head", target, head)
	default:
		return "", archiveError("Git commit required: " + target)
	}
}

func verifyBatchHead(cwd string, b board.ReviewBatch) (observed string, err error) {
	if board.ReviewNoDelivery(board.ReviewPlanBatch{Base: b.Base, TargetCommit: b.TargetCommit, Requirements: b.Requirements}) {
		return verifyNoDeliveryHead(cwd, b.TargetCommit)
	}
	return "", verifyClosureHead(cwd, b.TargetCommit)
}

func closureGitEvidence(cwd string, b board.ReviewBatch, mechanical []board.ReviewMechanicalGit, edges []board.ReviewGitEdge, observed string) board.ReviewGitEvidence {
	evidence := board.ReviewGitEvidence{CWD: cwd, Head: b.TargetCommit, Mechanical: mechanical, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	if board.ReviewNoDelivery(board.ReviewPlanBatch{Base: b.Base, TargetCommit: b.TargetCommit, Requirements: b.Requirements}) {
		evidence.NoDelivery, evidence.ObservedHead = true, observed
	}
	return evidence
}

func VerifyClosedReviewGit(ctx context.Context, cwd string, c board.ReviewClosure) error {
	edges, statuses, err := board.ReviewClosureEdges(c.View, c.Request)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(edges, c.Git.Edges) || !reflect.DeepEqual(statuses, c.RoleStatuses) {
		return archiveError("closed review binding")
	}
	if c.Git.NotApplicable != "" {
		if board.ReviewNeedsGit(board.ReviewPlanBatch{Base: c.View.Batch.Base, TargetCommit: c.TargetCommit, Requirements: c.View.Batch.Requirements}) {
			return archiveError("invalid Git N/A")
		}
		return ctx.Err()
	}
	for _, edge := range edges {
		if err = verifyGitEdgeContext(ctx, cwd, edge); err != nil {
			return err
		}
	}
	mechanical, err := verifyMechanicalGitContext(ctx, cwd, c.View, c.Request)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(mechanical, c.Git.Mechanical) {
		return archiveError("closed mechanical evidence changed")
	}
	return ctx.Err()
}

func verifyFixCommitClaims(cwd string, v board.ReviewBatchView, r board.ReviewCloseRequest) error {
	claims, err := board.ReviewFixCommitClaims(v, r)
	if err != nil {
		return err
	}
	var lines []string
	for _, claim := range claims {
		problems, err := fixCommitProblems(cwd, claim)
		if err != nil {
			return err
		}
		if len(problems) > 0 {
			lines = append(lines, "task_id="+claim.TaskID+" run_id="+claim.RunID+" finding_id="+claim.FindingID+" record_id="+claim.RecordID+" fix_commit="+claim.FixCommit+": "+strings.Join(problems, "; "))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return archiveError("Git ancestry: " + config.Text("review.fix_commit_history", len(lines)) + "\n  " + strings.Join(lines, "\n  ") + "\n" + config.Text("review.fix_commit_next"))
}

func fixCommitProblems(cwd string, claim board.ReviewFixCommitClaim) ([]string, error) {
	out, _, code, err := gitCommand([]string{"cat-file", "-t", claim.FixCommit}, cwd, "")
	if err != nil {
		return nil, err
	}
	if code != 0 || strings.TrimSpace(out) != "commit" {
		return []string{config.Text("review.fix_commit_not_found")}, nil
	}
	var problems []string
	if claim.FixCommit == claim.Reviewed {
		problems = append(problems, config.Text("review.fix_commit_not_later", claim.Reviewed))
	}
	for _, edge := range claim.Edges {
		_, _, code, err = gitCommand([]string{"merge-base", "--is-ancestor", edge.Ancestor, edge.Descendant}, cwd, "")
		if err != nil {
			return nil, err
		}
		if code == 1 {
			problems = append(problems, config.Text("review.fix_commit_not_ancestor", edge.Ancestor, edge.Descendant))
		}
	}
	return problems, nil
}

func hydrateIncremental(root string, options archiveOptions, arguments []string, replay bool, stores ...reviewStore) ([]string, board.ResolvedItem, error) {
	store := selectedReviewStore(root, stores)
	previous, err := store.Run(options.previousID)
	if err != nil {
		return nil, board.ResolvedItem{}, err
	}
	remaining, err := store.Remaining(previous.TaskIDs)
	if err != nil {
		return nil, board.ResolvedItem{}, err
	}
	if previous.BatchID != options.batchID || !replay && !slices.Equal(remaining, options.tasks) {
		return nil, board.ResolvedItem{}, archiveError("incremental batch/members mismatch")
	}
	if len(arguments) == 7 && arguments[6] != "" && arguments[6] != previous.Commit {
		return nil, board.ResolvedItem{}, archiveError("incremental commit mismatch")
	}
	supplement := ""
	if len(arguments) >= 6 {
		supplement = arguments[5]
	}
	var context []byte
	if replay {
		context, err = store.Input(options.runID, "review-context.md")
	} else {
		context, err = store.Incremental(options.previousID)
	}
	if err != nil {
		return nil, board.ResolvedItem{}, err
	}
	if replay {
		_, frozen, e := board.SplitReviewContext(context)
		if e != nil {
			return nil, board.ResolvedItem{}, e
		}
		if frozen != supplement {
			return nil, board.ResolvedItem{}, archiveError("incremental supplemental context replay mismatch")
		}
	} else {
		context = board.MergeReviewContext(context, supplement)
	}
	result := append([]string{}, arguments[:5]...)
	reviewer := board.ResolvedItem{Value: previous.Reviewer}
	if strings.HasPrefix(previous.Resolved, "agent="+previous.Reviewer+"("+board.PinSourceCLI+") ") {
		reviewer.Source = board.PinSourceCLI
	}
	return append(result, string(context), previous.Commit), reviewer, nil
}

func canonicalEvidenceCWD(cwd string) string {
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		if abs, err := filepath.Abs(resolved); err == nil {
			return filepath.Clean(abs)
		}
	}
	return filepath.Clean(cwd)
}
