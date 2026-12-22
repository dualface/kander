package next

import (
	"fmt"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func shortForms(task api.Task, batch board.ReviewBatch) bool {
	return task.HandoffBase == "" && len(batch.TaskIDs) == 1
}

func reviewArguments(task api.Task, short, goal string, positional ...string) string {
	if task.HandoffBase == "" {
		return short + " " + strings.Join(positional, " ")
	}
	return strings.Join(positional, " ") + " " + goal
}

func openCommand(cwdArg string, s Snapshot) string {
	cmd := "kander review open " + cwdArg + " " + s.Task.TaskID + " --role PMQA=<PMQA-requirement> --role Security=<Security-requirement>"
	switch {
	case s.HasRecordedBaseline:
	case api.CommitSHA(s.GitMergeBase):
		cmd += " --base " + s.GitMergeBase
	case s.IsGitWorktree:
		cmd += " --base <full-base-SHA>"
	}
	return cmd
}

func deriveShortFixRound(base Result, s Snapshot, batch board.ReviewBatch, findings batchFindingsSummary) Result {
	cwdArg := shellArg(s.CWD)
	base.Phase = "fix-round"
	base.Read = readPtr(readFixRound)
	if len(findings.disposals) > 0 {
		withFindings := false
		for _, disposal := range findings.disposals {
			cmd := "kander review dispose " + cwdArg + " " + disposal.runID
			if len(disposal.findings) > 0 {
				cmd += " --file <absolute-dispositions.json>"
				withFindings = true
			}
			base.Commands = append(base.Commands, cmd)
		}
		how := "The run has no findings; the command only records that."
		if withFindings {
			base.Commands = append(base.Commands, "kander review dispose --schema")
			how = "Verify each finding and fix and commit must-fix items first. Then write one JSON array per run with finding_id, status, basis, and the fields the status needs (fix_commit and verification for fixed; ground for rejected), and replace <absolute-dispositions.json>."
		}
		base.Step = fmt.Sprintf("Batch %s has findings requiring action (%s). %s Then rerun kander next %s.", batch.BatchID, strings.Join(findings.reasons, "; "), how, s.Task.TaskID)
		return base
	}
	commit := "<full-HEAD-SHA>"
	if api.CommitSHA(s.GitHead) {
		commit = s.GitHead
	}
	advanced := true
	for _, rr := range findings.rereviews {
		advance := ""
		if s.GitHead != batch.TargetCommit || batch.TargetCommit == rr.reviewedCommit {
			advance = " --advance-reason <reason>"
			advanced = false
		}
		base.Commands = append(base.Commands, fmt.Sprintf(
			"kander review --task %s --batch-id %s --previous-run-id %s%s --card-context %s %s %s %s",
			s.Task.TaskID, batch.BatchID, rr.runID, advance, cwdArg, batch.Base, commit, rr.role,
		))
	}
	note := ""
	if !advanced {
		note = fmt.Sprintf(" Replace <reason> with why the target moves from %s; when Kander refuses because the range holds commits of other authors, pass --advance-file instead (snippets/review-run.md).", batch.TargetCommit)
	}
	if commit == "<full-HEAD-SHA>" {
		note += " Resolve <full-HEAD-SHA> with git rev-parse HEAD."
	}
	base.Step = fmt.Sprintf(
		"Batch %s needs an incremental re-review (%s). Commit all fixes, then run each command; Kander supplies the task context, the disposition history, and the reviewed commit.%s Then rerun kander next %s.",
		batch.BatchID, strings.Join(findings.reasons, "; "), note, s.Task.TaskID,
	)
	return base
}
