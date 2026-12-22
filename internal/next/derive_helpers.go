package next

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

type roleRereview struct {
	role           string
	runID          string
	reviewedCommit string
}

type batchFindingsSummary struct {
	needsAssign      bool
	needsDisposition bool
	needsRereview    bool
	hasMechanicalFix bool
	reasons          []string
	rereviews        []roleRereview
	disposals        []runDisposal
}

type runDisposal struct {
	runID    string
	findings []string
}

func (s *batchFindingsSummary) dispose(runID string, findings ...string) {
	at := slices.IndexFunc(s.disposals, func(d runDisposal) bool { return d.runID == runID })
	if at < 0 {
		s.disposals = append(s.disposals, runDisposal{runID: runID})
		at = len(s.disposals) - 1
	}
	s.disposals[at].findings = append(s.disposals[at].findings, findings...)
}

func inspectBatchFindings(view board.ReviewBatchView, requiredRoles []string) batchFindingsSummary {
	var out batchFindingsSummary
	headsByRole := roleChainHeads(view)

	for _, rv := range view.Runs {
		if rv.Run.ExecutionStatus != "ok" || rv.Findings == nil {
			continue
		}
		allFindings := append(slices.Clone(rv.Findings.Findings), rv.Findings.NonBlocking...)
		if len(allFindings) == 0 {
			if rv.Assignment == nil {
				out.needsAssign = true
				out.reasons = append(out.reasons, rv.Run.RunID+" has no findings and is unassigned")
				out.dispose(rv.Run.RunID)
			}
			continue
		}
		assigned := map[string]bool{}
		if rv.Assignment != nil {
			for findingID, tasks := range rv.Assignment.Items {
				if len(tasks) > 0 {
					assigned[findingID] = true
				}
			}
		}
		latest := latestDispositionsByFinding(rv.Records)
		isHead := slices.Contains(headsByRole[rv.Run.Role], rv.Run.RunID)
		roleNeededRereview := false

		for _, f := range allFindings {
			if !assigned[f.ID] {
				out.needsAssign = true
				out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" unassigned")
				out.dispose(rv.Run.RunID, f.ID)
				continue
			}
			d, hasDisp := latest[f.ID]
			if !hasDisp {
				out.needsDisposition = true
				out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" undisposed")
				out.dispose(rv.Run.RunID, f.ID)
				continue
			}
			if !isMustFixTier(f.Tier) {
				continue
			}
			switch d.Status {
			case "confirmed", "unverifiable":
				out.needsDisposition = true
				out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" unresolved ("+d.Status+")")
				out.dispose(rv.Run.RunID, f.ID)
			case "fixed":
				if d.FixCommit == rv.Run.Commit {
					out.needsDisposition = true
					out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" fix_commit equals reviewed commit")
					out.dispose(rv.Run.RunID, f.ID)
				} else if isHead && d.Mechanical == "" && slices.Contains(requiredRoles, rv.Run.Role) {
					out.needsRereview = true
					roleNeededRereview = true
					out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" fixed on conclusion run needs re-review")
				} else if isHead && d.Mechanical != "" {
					out.hasMechanicalFix = true
				}
			}
		}
		if roleNeededRereview {
			out.rereviews = append(out.rereviews, roleRereview{
				role:           rv.Run.Role,
				runID:          rv.Run.RunID,
				reviewedCommit: rv.Run.Commit,
			})
		}
	}
	if len(out.reasons) > 4 {
		rest := len(out.reasons) - 4
		out.reasons = append(out.reasons[:4], fmt.Sprintf("+%d more", rest))
	}
	return out
}

func canReviewFinish(view board.ReviewBatchView, requiredRoles []string) bool {
	if len(view.Batch.TaskIDs) != 1 {
		return false
	}
	runsByID := make(map[string]board.ReviewRunView, len(view.Runs))
	referenced := make(map[string]bool, len(view.Runs))
	for _, rv := range view.Runs {
		if rv.Run.ExecutionStatus != "ok" || rv.FindingsStatus == "pending" {
			return false
		}
		runsByID[rv.Run.RunID] = rv
		if rv.Run.PreviousRunID != "" {
			referenced[rv.Run.PreviousRunID] = true
		}
	}
	roles := make(map[string]board.ReviewRoleConclusion, len(requiredRoles))
	for _, role := range requiredRoles {
		if role != "PMQA" && role != "Security" {
			return false
		}
		var okRuns []board.ReviewRunView
		var heads []board.ReviewRunView
		for _, rv := range view.Runs {
			if rv.Run.Role != role {
				continue
			}
			okRuns = append(okRuns, rv)
			if !referenced[rv.Run.RunID] {
				heads = append(heads, rv)
			}
		}
		if len(heads) != 1 {
			return false
		}
		head := heads[0]
		chain := map[string]bool{}
		cur := head.Run
		for {
			if chain[cur.RunID] {
				return false
			}
			chain[cur.RunID] = true
			if cur.PreviousRunID == "" {
				break
			}
			prev, ok := runsByID[cur.PreviousRunID]
			if !ok {
				return false
			}
			cur = prev.Run
		}
		for _, rv := range okRuns {
			if !chain[rv.Run.RunID] {
				return false
			}
		}
		roles[role] = board.ReviewRoleConclusion{
			RunID:    head.Run.RunID,
			PassedAt: head.Run.Commit,
			Basis:    "verified",
		}
	}
	req := board.ReviewCloseRequest{
		BatchID:          view.Batch.BatchID,
		ExpectedRevision: view.Batch.Revision,
		ViewHash:         board.ReviewViewDigest(view),
		Author:           "executor",
		Roles:            roles,
		ResolvedFailures: map[string]string{},
		Opinions:         []board.ReviewOpinion{},
	}
	_, _, err := board.ReviewClosureEdges(view, req)
	return err == nil
}

func roleChainHeads(view board.ReviewBatchView) map[string][]string {
	referenced := map[string]bool{}
	for _, rv := range view.Runs {
		if rv.Run.ExecutionStatus == "ok" && rv.Run.PreviousRunID != "" {
			referenced[rv.Run.PreviousRunID] = true
		}
	}
	heads := map[string][]string{}
	for _, rv := range view.Runs {
		if rv.Run.ExecutionStatus == "ok" && !referenced[rv.Run.RunID] {
			heads[rv.Run.Role] = append(heads[rv.Run.Role], rv.Run.RunID)
		}
	}
	return heads
}

func latestDispositionsByFinding(records []board.ReviewDisposition) map[string]board.ReviewDisposition {
	superseded := map[string]bool{}
	for _, r := range records {
		if r.PreviousRecordID != "" {
			superseded[r.PreviousRecordID] = true
		}
	}
	out := map[string]board.ReviewDisposition{}
	for _, r := range records {
		if !superseded[r.RecordID] {
			out[r.FindingID] = r
		}
	}
	return out
}

func isMustFixTier(tier string) bool {
	return tier == "blocking" || tier == "high" || tier == "medium"
}

func requiredBatchRoles(reqs map[string]string) []string {
	var roles []string
	for _, role := range slices.Sorted(maps.Keys(reqs)) {
		if reqs[role] == "required" {
			roles = append(roles, role)
		}
	}
	return roles
}

func batchRange(plan *board.ReviewPlan, batchID string) (string, string) {
	if plan != nil {
		for _, b := range plan.Batches {
			if b.BatchID == batchID {
				return b.Base, b.TargetCommit
			}
		}
	}
	return "<base-commit>", "<commit>"
}

func completionDocName(cardText string) string {
	size, err := board.CardTextSize(cardText)
	if err != nil {
		size = "large"
	}
	if board.UsesReport(size, cardText) {
		return "report.md"
	}
	return "SUMMARY"
}

func completionDocReady(s Snapshot) bool {
	size, err := board.CardTextSize(s.Task.Text)
	if err != nil {
		size = "large"
	}
	if board.UsesReport(size, s.Task.Text) {
		return s.ReportExists && strings.TrimSpace(s.ReportText) != "" && !board.ContainsPlaceholder(s.ReportText)
	}
	summary, ok := board.SectionBody(s.Task.Text, board.SectionSummary)
	return ok && strings.TrimSpace(summary) != "" && !board.ContainsPlaceholder(summary)
}

func completionCommands(task api.Task, includeResidual, includeMoveDone bool) []string {
	size, err := board.CardTextSize(task.Text)
	if err != nil {
		size = "large"
	}
	cmds := []string{
		fmt.Sprintf("kander update %s --document spec.md --file <UTF8-input> --expect-revision %d", task.TaskID, task.Revision),
	}
	if board.UsesReport(size, task.Text) {
		cmds = append(cmds, fmt.Sprintf("kander update %s --document report.md --file <UTF8-input> --expect-revision <next-revision>", task.TaskID))
	}
	if includeResidual {
		cmds = append(cmds, "kander residual record "+task.TaskID+" --none")
	}
	if includeMoveDone {
		cmds = append(cmds,
			"kander move "+task.TaskID+" done --result completed",
			"kander check "+task.TaskID,
		)
	}
	return cmds
}

func cardPrerequisites(text string) []string {
	if parsed, err := board.PrerequisiteIDsFrom(text, ""); err == nil {
		return parsed
	}
	discussion, ok := board.SectionBody(text, board.SectionDiscussion)
	if !ok {
		return nil
	}
	lines := strings.Split(discussion, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !board.HasMarkerPrefix(trimmed, board.MarkerPrerequisites) {
			continue
		}
		_, rest, found := strings.Cut(trimmed, ":")
		if !found {
			continue
		}
		val := strings.TrimSpace(rest)
		if val == "" || strings.EqualFold(val, "N/A") {
			return nil
		}
		var out []string
		for part := range strings.SplitSeq(val, ",") {
			if item := strings.TrimSpace(part); item != "" {
				out = append(out, item)
			}
		}
		return out
	}
	return nil
}

func shellArg(value string) string {
	if value == "" {
		return "<absolute-CWD>"
	}
	if strings.ContainsAny(value, " \t\n\r\"'") {
		return strconv.Quote(value)
	}
	return value
}

func compactReason(reason string) string {
	reason = strings.Join(strings.Fields(strings.TrimSpace(reason)), " ")
	if len(reason) > 240 {
		return reason[:237] + "..."
	}
	return reason
}

func boundStep(step string) string {
	if len(step) <= MaxStepBytes {
		return step
	}
	cut := MaxStepBytes - 3
	for cut > 0 && (step[cut]&0xC0) == 0x80 {
		cut--
	}
	return step[:cut] + "..."
}

func deliverCleanupReminder(s Snapshot) string {
	if s.Remote == "" || api.IsLocalRemote(s.Remote) {
		return ""
	}
	return fmt.Sprintf(
		" Before move done, confirm your last kander deliver reported local_sync.status synced or already-synced and steps.cleanup_remote performed or already-done (not not-synced or skipped); if unconfirmed, rerun kander deliver %s --decision <reference> first because deliver exits 0 without cleanup after done/.",
		s.Task.TaskID,
	)
}
