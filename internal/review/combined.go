package review

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientreviewpair"
)

// combinedRoles are the roles of a combined review in report order.
var combinedRoles = [2]string{"PMQA", "Security"}

// combinedRunID is the run ID a combined review derives for role from the base ID the caller
// gives with --run-id or --previous-run-id.
func combinedRunID(base, role string) string { return base + "-" + strings.ToLower(role) }

// combinedMarkersInvalid is the failure reason both runs record for a report whose role markers
// are invalid.
const combinedMarkersInvalid = "combined report role markers invalid"

// combinedRoleMarker is the line that opens the part of role in a combined report.
func combinedRoleMarker(role string) string { return "<!-- kander-role: " + role + " -->" }

// runCombinedReview runs one reviewer for PMQA and Security. Bound to cards it records the
// execution as one run of each role, with IDs derived from the base run ID; unbound it prints the
// whole report. Any condition it cannot meet refuses the review before the reviewer starts.
//
// A combined review is a first round only. The board prepares an incremental run only while every
// other run of its batch is published and assigned, which the two runs of one execution can never
// be for each other, so each role re-reviews on its own.
func runCombinedReview(options archiveOptions, cliAgent string, positional []string) (exitCode int) {
	jsonRun.combined = true
	if options.previousID != "" || len(positional) == 7 && positional[6] != "" {
		userError(config.Text("review.combined_incremental_refused"))
		return 2
	}
	rest := append([]string(nil), positional...)
	if len(options.tasks) == 0 {
		return runUnboundCombinedReview(cliAgent, rest)
	}
	runIDs, ok := combinedRunIDs(options.runID)
	if !ok {
		userError(config.Text("review.combined_run_id_too_long", "--run-id", options.runID))
		return 2
	}
	cfg, err := config.Effective(nil)
	if err != nil {
		userError(err.Error())
		return 2
	}
	store, err := openReviewStore(cfg, rest[0], rest[1], rest[2])
	if err != nil {
		userError(err.Error())
		return 2
	}
	root := store.Root()
	// The two runs are locked in report order, so two combined reviews never wait on each other
	// crosswise.
	var existing [2]board.ReviewRun
	var exists [2]bool
	for i, id := range runIDs {
		unlock, run, found, err := lockReviewRun(store, id, options)
		if err != nil {
			userError(err.Error())
			return 2
		}
		defer func() {
			if e := unlock(); e != nil {
				exitCode = 2
				userError(e.Error())
			}
		}()
		existing[i], exists[i] = run, found
	}
	var pair combinedRuntime
	if err := pair.inspect(exists); err != nil {
		return setupFailure(err)
	}
	replay := pair.state.Phase != clientreviewpair.PhaseAbsent
	orphan := pair.state.Phase == clientreviewpair.PhaseFirstOnly || pair.state.Phase == clientreviewpair.PhaseSecondOnly
	if err := requireCombinedRequirements(store, options); err != nil {
		return setupFailure(err)
	}
	var pinnings [2]reviewPinning
	var agents, sources [2]string
	for i, role := range combinedRoles {
		if pinnings[i], err = boundReviewPinning(root, options.tasks, role, store); err != nil {
			return setupFailure(err)
		}
		if agents[i], sources[i], err = pinnedReviewer(pinnings[i], role, cliAgent); err != nil {
			return setupFailure(err)
		}
	}
	scale := pinnings[0].scale
	if scale == "" {
		scale = reviewScaleFromTask(rest[4])
	}
	// Explicit combined settings use the bound cards' size. Keep the legacy
	// spec-based selection for unpinned batches without combined settings.
	settingsRole := combinedRoles[0]
	cfg, err = config.Load(false)
	if err != nil {
		return setupFailure(err)
	}
	if cfg.CombinedReview[pinnings[0].cardScale]["agent"] != "" {
		scale = pinnings[0].cardScale
		settingsRole = combinedReviewRole
	}
	lone := 0
	if orphan {
		if pair.state.Phase == clientreviewpair.PhaseSecondOnly {
			lone = 1
		}
		if err := pair.recoverOne(existing[lone], combinedRoles[lone], runIDs[lone], settingsRole == combinedReviewRole); err != nil {
			userError(config.Text("review.combined_orphan_run", runIDs[lone], runIDs[1-lone]))
			return 2
		}
	}
	if err := completeCombinedReviewers(cfg, &agents, settingsRole, scale); err != nil {
		return setupFailure(err)
	}
	rest[3] = settingsRole
	ctx, err := validateContextMode(agents[0], rest, replay, scale)
	var pmqa, security board.Resolution
	if err == nil {
		pmqa, err = resolveReviewPin(&ctx, pinnings[0], combinedRoles[0], sources[0], scale)
	}
	if err == nil {
		err = requireSecurityPinAgreement(ctx, pinnings[1].pin)
	}
	if err == nil {
		// The Security run records its own agent and pins. A model or effort it does not pin is
		// the value PMQA runs with, recorded with the source PMQA has for it.
		securityCtx := ctx
		security, err = resolveReviewPin(&securityCtx, pinnings[1], combinedRoles[1], sources[1], scale)
		if pinnings[1].pin.Model == "" {
			security.Model = pmqa.Model
		}
		if pinnings[1].pin.Effort == "" {
			security.Effort = pmqa.Effort
		}
	}
	if err != nil {
		return setupFailure(err)
	}
	var resolved [2]string
	if pinnings[0].any {
		resolved[0] = pmqa.Render()
	}
	if pinnings[1].any {
		resolved[1] = security.Render()
	}
	ctx.resolved = resolved[0]
	if options.advanceFile != "" {
		advanced, err := advanceCombinedBatch(ctx, store, options, replay, existing[0])
		if err != nil {
			userError(err.Error())
			return 2
		}
		if advanced {
			options.advanceFile = ""
		}
	}
	if orphan {
		// Recovery must reconstruct the same combined settings. A single-role
		// invocation would instead read that role's independent settings.
		index := lone
		if index == 1 {
			options.advanceFile = ""
		}
		options.runID = runIDs[index]
		ctx.role, ctx.resolved = combinedRoles[index], resolved[index]
		fresh, err := archiveInvocation(&ctx, options, rest, root, existing[index].FindingsSchema, store)
		if err != nil {
			return setupFailure(err)
		}
		if err := pair.step(clientreviewpair.Retire{Fresh: fresh, Matching: ctx.archive.run.RunID == runIDs[index] && ctx.archive.run.Role == combinedRoles[index]}); err != nil {
			return setupFailure(err)
		}
		userError(config.Text("review.combined_partial_recovery", runIDs[index], runIDs[1-index]))
		// A single archived result never constitutes a successful combined review.
		ctx.archive.recover()
		return 2
	}
	executions, err := prepareCombinedRuns(ctx, options, rest, root, store, runIDs, existing, replay, resolved, &pair)
	if err != nil {
		userError(err.Error())
		return 2
	}
	ctx.reportLanguage = executions[0].run.ReportLanguage
	if pair.state.Phase == clientreviewpair.PhaseSettled {
		return firstFailure(executions[0].recover(), executions[1].recover())
	}
	if err := pair.step(clientreviewpair.Launch{BothReady: executions[0] != nil && executions[1] != nil}); err != nil {
		return setupFailure(err)
	}
	ctx.archive = executions[0]
	ctx.archive.partner = executions[1]
	ctx.role = combinedReviewRole
	return executeInterruptible(ctx)
}

// completeCombinedReviewers fills each unpinned slot with the combined Agent
// when configured, otherwise with that slot's legacy role selection.
func completeCombinedReviewers(cfg *config.Config, agents *[2]string, settingsRole, scale string) error {
	for i, role := range combinedRoles {
		if agents[i] != "" {
			continue
		}
		if settingsRole == combinedReviewRole {
			role = settingsRole
		}
		agent, err := configuredReviewer(cfg, role, scale)
		if err != nil {
			return err
		}
		agents[i] = agent
	}
	if agents[0] != agents[1] {
		return newGate(2, "review.combined_reviewer_mismatch", agents[0], agents[1])
	}
	return nil
}

// runUnboundCombinedReview runs one reviewer for both roles and prints its whole report.
func runUnboundCombinedReview(cliAgent string, rest []string) int {
	cfg, err := config.Load(false)
	if err != nil {
		return setupFailure(err)
	}
	scale := reviewScaleFromTask(rest[4])
	settingsRole := combinedRoles[0]
	if cfg.CombinedReview[scale]["agent"] != "" {
		settingsRole = combinedReviewRole
	}
	agents := [2]string{cliAgent, cliAgent}
	if err := completeCombinedReviewers(cfg, &agents, settingsRole, scale); err != nil {
		return setupFailure(err)
	}
	rest[3] = settingsRole
	ctx, err := validateContextMode(agents[0], rest, false, scale)
	if err != nil {
		return setupFailure(err)
	}
	ctx.role = combinedReviewRole
	return executeInterruptible(ctx)
}

// combinedRunIDs derives the run IDs of both roles from base; it fails when a derived ID is not a
// valid review ID.
func combinedRunIDs(base string) ([2]string, bool) {
	var ids [2]string
	for i, role := range combinedRoles {
		ids[i] = combinedRunID(base, role)
		if !board.ValidReviewID(ids[i]) {
			return ids, false
		}
	}
	return ids, true
}

// requireCombinedRequirements requires the batch to mark both roles required: the requirements
// of a new batch from --requirements-file, otherwise those the batch froze.
func requireCombinedRequirements(store reviewStore, options archiveOptions) error {
	requirements := map[string]string{}
	if options.requirementsFile != "" {
		if err := readArchiveJSON(options.requirementsFile, &requirements); err != nil {
			return err
		}
	} else {
		batch, err := store.Batch(options.batchID)
		if err != nil {
			return err
		}
		requirements = batch.Requirements
	}
	for _, role := range combinedRoles {
		if requirements[role] != "required" {
			return newGate(2, "review.combined_role_not_required", role, options.batchID)
		}
	}
	return nil
}

// requireSecurityPinAgreement refuses a Security model or effort pin that differs from the values
// the reviewer runs with after applying PMQA pins.
func requireSecurityPinAgreement(ctx reviewContext, pin board.StagePin) error {
	for _, item := range []struct{ field, pinned, used string }{
		{"MODEL", pin.Model, ctx.settings.model},
		{"EFFORT", pin.Effort, ctx.settings.effort},
	} {
		if item.pinned != "" && item.pinned != item.used {
			return newGate(2, "review.combined_pin_conflict", board.ReviewPinField(combinedRoles[1], item.field), item.pinned, item.used)
		}
	}
	return nil
}

// finishCombined records the end of a combined review on both runs. A successful report is split
// at the role markers, each run keeping its own part; a report whose markers are missing,
// repeated or out of order fails both runs, because either part could hold the other role's
// findings. Both runs keep the complete process records of the one execution.
func (a *archiveExecution) finishCombined(code int) int {
	partner := a.partner
	if code == 0 {
		parts, ok := splitCombinedReport(a.report)
		if ok {
			a.report, partner.report = parts[0], parts[1]
		} else {
			// The recorded reason is fixed text, whatever the language of the client and whether
			// process evidence was kept; the evidence note only goes to stderr.
			a.reason = combinedMarkersInvalid
			userError(config.Text("review.combined_report_markers_invalid"))
			if a.processEvidence {
				userError(processEvidenceNote(a.run.RunID))
				a.processEvidence = false
			}
			a.report = nil
			code = 1
		}
	}
	// Both runs record the same failure reason. The process evidence note names the PMQA run,
	// whose copy is the original; the Security run holds the same file.
	if code != 0 {
		if a.reason == "" {
			a.reason = config.Text("review.archive_execution_failed", code)
		}
		if a.processEvidence {
			note := processEvidenceNote(a.run.RunID)
			a.reason += "; " + note
			userError(note)
			a.processEvidence = false
		}
	}
	partner.run.LaunchStatus = a.run.LaunchStatus
	partner.reason = a.reason
	partnerCode := code
	if err := copyStaging(a.staging, partner.staging); err != nil {
		partner.reason = err.Error()
		partner.report = nil
		partnerCode = 2
	}
	return firstFailure(a.finishRun(code), partner.finishRun(partnerCode))
}

// splitCombinedReport splits report at the role marker lines. Each marker must stand on its own
// line exactly once, PMQA before Security; the part of a role runs from its marker to the next
// marker or the end, and text before the first marker belongs to neither.
func splitCombinedReport(report []byte) ([2][]byte, bool) {
	starts := [2]int{-1, -1}
	offset := 0
	for _, line := range strings.SplitAfter(string(report), "\n") {
		for i, role := range combinedRoles {
			if strings.TrimSpace(line) != combinedRoleMarker(role) {
				continue
			}
			if starts[i] >= 0 {
				return [2][]byte{}, false
			}
			starts[i] = offset
		}
		offset += len(line)
	}
	if starts[0] < 0 || starts[1] < starts[0] {
		return [2][]byte{}, false
	}
	return [2][]byte{report[starts[0]:starts[1]], report[starts[1]:]}, true
}

// copyStaging copies the process records of the reviewer execution into the staging directory of
// the partner run.
func copyStaging(from, to string) error {
	for _, name := range []string{"output.raw", "stdout.log", "error.log", board.ReviewProcessEvidence} {
		data, found, err := fs.ReadRegularFileIfExists(from, filepath.Join(from, name))
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		if err := fs.WriteTextAtomic(to, filepath.Join(to, name), string(data), true); err != nil {
			return err
		}
	}
	return nil
}

// firstFailure returns the first nonzero exit status, or 0.
func firstFailure(codes ...int) int {
	for _, code := range codes {
		if code != 0 {
			return code
		}
	}
	return 0
}

// prepareCombinedRuns prepares both runs before the reviewer starts, so an interrupted execution
// leaves both for the same recovery. Before either is written, the authority of both prepares is
// obtained: when holders must confirm, a wait for either confirmation leaves no run behind, and the
// same run ID goes on once both are given.
func prepareCombinedRuns(ctx reviewContext, options archiveOptions, rest []string, root string, store reviewStore, runIDs [2]string, existing [2]board.ReviewRun, replay bool, resolved [2]string, pair *combinedRuntime) ([2]*archiveExecution, error) {
	var executions [2]*archiveExecution
	var created [2]bool
	for _, authorizeOnly := range []bool{true, false} {
		for i, role := range combinedRoles {
			runOptions := options
			runOptions.runID = runIDs[i]
			runOptions.authorizeOnly = authorizeOnly
			if i > 0 {
				// The batch target advances once, with the PMQA run; a replay maps it the same way.
				runOptions.advanceFile = ""
			}
			findingsSchema := board.FindingsSchemaReceiver
			if replay {
				findingsSchema = existing[i].FindingsSchema
			}
			// Both requests carry the same report language in both passes, so the material the
			// holders confirm is the material sent; the board resolves the language of each run.
			runCtx := ctx
			runCtx.role = role
			runCtx.resolved = resolved[i]
			fresh, err := archiveInvocation(&runCtx, runOptions, rest, root, findingsSchema, store)
			if err == nil && !replay {
				switch {
				case authorizeOnly && i == 0:
					err = pair.step(clientreviewpair.AuthorizeFirst{Authorized: true})
				case authorizeOnly:
					err = pair.step(clientreviewpair.AuthorizeSecond{Authorized: true})
				default:
					err = pair.prepared(i, fresh, runCtx.archive.run, runIDs[i])
				}
			}
			if err != nil {
				return executions, err
			}
			if !authorizeOnly {
				executions[i] = runCtx.archive
				created[i] = fresh
			}
		}
	}
	if replay {
		if err := pair.step(clientreviewpair.Replay{FreshFirst: created[0], FreshSecond: created[1]}); err != nil {
			return executions, err
		}
	}
	return executions, nil
}

// reviewBatchAdvancer is a store that advances a planned batch on its own, with the authority of
// every plan member, as `kander review advance` does.
type reviewBatchAdvancer interface {
	AdvanceBatch(request board.ReviewBatchAdvance) error
}

// advanceCombinedBatch moves the target of a planned batch before either combined run is written.
// The advance rewrites the plan copy of every member card, which changes the card revisions that
// holder confirmations bind; done with the PMQA prepare, it would leave the Security prepare
// waiting for a confirmation of the new revisions behind a lone PMQA run. advanced reports that
// the prepares go without the advance.
//
// A replay sends what the PMQA run recorded: the advance when its input holds one, which the
// identity check then compares; otherwise none, and the file must be the advance of the batch
// history that moved the target to the recorded commit. Before the runs exist, a batch that
// already ends with this very advance (compared in its wire form) is not advanced again. The
// advance goes with the PMQA prepare, which checks it with the members in one transaction, for an
// unplanned batch, for a store without the operation, for a batch on another target, and for a
// member set the board would refuse, so a refused invocation never moves the target.
func advanceCombinedBatch(ctx reviewContext, store reviewStore, options archiveOptions, replay bool, recorded board.ReviewRun) (advanced bool, err error) {
	var advance board.ReviewAdvance
	if err := readArchiveJSON(options.advanceFile, &advance); err != nil {
		return false, err
	}
	if replay {
		if recorded.Advance != nil {
			return false, nil
		}
		batch, err := store.Batch(options.batchID)
		if err != nil {
			return false, err
		}
		for _, item := range batch.Advances {
			if item.Target == recorded.Commit && sameAdvance(item, advance) {
				return true, nil
			}
		}
		return false, archiveError("combined advance file does not match the recorded runs")
	}
	advancer, ok := store.(reviewBatchAdvancer)
	if !ok {
		return false, nil
	}
	batch, err := store.Batch(options.batchID)
	if err != nil || batch.PlanID == "" {
		return false, nil
	}
	// The members that left with an audited exclusion are dropped, as the board does when it
	// checks the members a run names.
	remaining, err := store.Remaining(batch.TaskIDs)
	if err != nil {
		return false, err
	}
	if !sameMembers(remaining, options.tasks) {
		return false, nil
	}
	switch {
	case batch.TargetCommit == advance.Target && len(batch.Advances) > 0 && sameAdvance(batch.Advances[len(batch.Advances)-1], advance):
		return true, nil
	case batch.TargetCommit != advance.PreviousTarget:
		return false, nil
	}
	if err := validateReviewAdvance(ctx, advance, batch.TaskIDs); err != nil {
		return false, err
	}
	if err := advancer.AdvanceBatch(board.ReviewBatchAdvance{BatchID: batch.BatchID, ExpectedRevision: batch.Revision, Advance: advance}); err != nil {
		return false, err
	}
	return true, nil
}

// sameAdvance compares two advances in their wire form, where an empty foreign_commits is omitted.
func sameAdvance(a, b board.ReviewAdvance) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// sameMembers reports whether two task ID lists hold the same IDs.
func sameMembers(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, id := range b {
		if !slices.Contains(a, id) {
			return false
		}
	}
	return true
}
