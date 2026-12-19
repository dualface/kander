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

var combinedRoles = [2]string{"PMQA", "Security"}

func combinedRunID(base, role string) string { return base + "-" + strings.ToLower(role) }

const combinedMarkersInvalid = "combined report role markers invalid"

func combinedRoleMarker(role string) string { return "<!-- kander-role: " + role + " -->" }

func resolveCombinedSettings(cfg *config.Config, defaultScale, combinedScale string) (settingsRole, scale string) {
	if cfg.CombinedReview[combinedScale]["agent"] != "" {
		return combinedReviewRole, combinedScale
	}
	return combinedRoles[0], defaultScale
}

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
	store, err := openBoundReviewStore(rest)
	if err != nil {
		userError(err.Error())
		return 2
	}
	root := store.Root()
	var existing [2]board.ReviewRun
	var exists [2]bool
	for i, id := range runIDs {
		unlock, run, found, err := lockReviewRun(store, id, options)
		if err != nil {
			userError(err.Error())
			return 2
		}
		defer releaseReviewLock(unlock, &exitCode)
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
	if len(options.tasks) == 1 {
		rest, err = options.handoffArguments(store, rest, &pinnings[0])
		if err != nil {
			return setupFailure(err)
		}
	}
	defaultScale := pinnings[0].scale
	if defaultScale == "" {
		defaultScale = reviewScaleFromTask(rest[4])
	}
	cfg, err := config.Load(false)
	if err != nil {
		return setupFailure(err)
	}
	settingsRole, scale := resolveCombinedSettings(cfg, defaultScale, pinnings[0].cardScale)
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
	if options.cumulative {
		ctx.taskSpec = "handoff"
	}
	var pmqa, security board.Resolution
	if err == nil {
		pmqa, err = resolveReviewPin(&ctx, pinnings[0], combinedRoles[0], sources[0], scale)
	}
	if err == nil {
		err = requireSecurityPinAgreement(ctx, pinnings[1].pin)
	}
	if err == nil {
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

func runUnboundCombinedReview(cliAgent string, rest []string) int {
	cfg, err := config.Load(false)
	if err != nil {
		return setupFailure(err)
	}
	taskScale := reviewScaleFromTask(rest[4])
	settingsRole, scale := resolveCombinedSettings(cfg, taskScale, taskScale)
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

func (a *archiveExecution) finishCombined(code int) int {
	partner := a.partner
	if code == 0 {
		parts, ok := splitCombinedReport(a.report)
		if ok {
			a.report, partner.report = parts[0], parts[1]
		} else {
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

func firstFailure(codes ...int) int {
	for _, code := range codes {
		if code != 0 {
			return code
		}
	}
	return 0
}

func prepareCombinedRuns(ctx reviewContext, options archiveOptions, rest []string, root string, store reviewStore, runIDs [2]string, existing [2]board.ReviewRun, replay bool, resolved [2]string, pair *combinedRuntime) ([2]*archiveExecution, error) {
	var executions [2]*archiveExecution
	var created [2]bool
	for _, authorizeOnly := range []bool{true, false} {
		for i, role := range combinedRoles {
			runOptions := options
			runOptions.runID = runIDs[i]
			runOptions.authorizeOnly = authorizeOnly
			if i > 0 {
				runOptions.advanceFile = ""
			}
			findingsSchema := board.FindingsSchemaReceiver
			if replay {
				findingsSchema = existing[i].FindingsSchema
			}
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

type reviewBatchAdvancer interface {
	AdvanceBatch(request board.ReviewBatchAdvance) error
}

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

func sameAdvance(a, b board.ReviewAdvance) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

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
