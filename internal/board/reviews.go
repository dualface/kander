package board

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
)

const reviewControlGroup = "00000000-review-archive-group"

var reviewIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

type ReviewInput struct {
	FindingsSchema int               `json:"findings_schema,omitempty"`
	TaskGroup      string            `json:"task_group"`
	Advance        *ReviewAdvance    `json:"advance,omitempty"`
	RunID          string            `json:"run_id"`
	BatchID        string            `json:"batch_id"`
	PreviousRunID  string            `json:"previous_run_id,omitempty"`
	TaskIDs        []string          `json:"task_ids"`
	Role           string            `json:"role"`
	Reviewer       string            `json:"reviewer"`
	Model          string            `json:"model"`
	Effort         string            `json:"effort"`
	CWD            string            `json:"cwd"`
	Base           string            `json:"base"`
	Commit         string            `json:"commit"`
	ReviewedCommit string            `json:"reviewed_commit,omitempty"`
	ReportLanguage string            `json:"report_language"`
	InputHashes    map[string]string `json:"input_hashes"`

	Resolved string `json:"resolved,omitempty"`
}

type ReviewAdvance struct {
	PreviousTarget string            `json:"previous_target"`
	Target         string            `json:"target"`
	Reason         string            `json:"reason"`
	Deliveries     map[string]string `json:"deliveries"`
	ForeignCommits map[string]string `json:"foreign_commits,omitempty"`
}

type ReviewBatch struct {
	PlanID          string            `json:"plan_id,omitempty"`
	PreviousBatchID string            `json:"previous_batch_id,omitempty"`
	TaskContextHash string            `json:"task_context_hash"`
	Schema          int               `json:"schema"`
	BatchID         string            `json:"batch_id"`
	TaskIDs         []string          `json:"task_ids"`
	Base            string            `json:"base"`
	TargetCommit    string            `json:"target_commit"`
	ReportLanguage  string            `json:"report_language"`
	Requirements    map[string]string `json:"requirements"`
	Advances        []ReviewAdvance   `json:"advances"`
	Revision        uint64            `json:"revision"`

	PolicyRevision       uint64            `json:"policy_revision,omitzero"`
	RequirementDecisions map[string]string `json:"requirement_decisions,omitempty"`

	DeliveryStats *ReviewDeliveryStats `json:"delivery_stats,omitempty"`
}

type BatchAttestation struct {
	PolicyRevision       uint64
	RequirementDecisions map[string]string
}

type BatchAttestations map[string]BatchAttestation

func (a BatchAttestations) attest(b *ReviewBatch) {
	if value, ok := a[b.BatchID]; ok {
		b.PolicyRevision = value.PolicyRevision
		if len(value.RequirementDecisions) > 0 {
			b.RequirementDecisions = maps.Clone(value.RequirementDecisions)
		}
	}
}

func (b ReviewBatch) withoutAttestation() ReviewBatch {
	b.PolicyRevision, b.RequirementDecisions, b.DeliveryStats = 0, nil, nil
	return b
}

type ReviewIndex struct {
	RunID           string `json:"run_id"`
	BatchID         string `json:"batch_id"`
	Role            string `json:"role"`
	ExecutionStatus string `json:"execution_status"`
	Base            string `json:"base"`
	Commit          string `json:"commit"`
	PreviousRunID   string `json:"previous_run_id,omitempty"`
	Report          string `json:"report"`
}

const ReviewProcessEvidence = "process-evidence.json"

type ReviewManifest struct {
	Schema      int               `json:"schema"`
	Input       ReviewInput       `json:"input"`
	SidecarHash string            `json:"sidecar_hash"`
	Hashes      map[string]string `json:"hashes"`
}

func reviewError(detail string) error { return kanbanError("board.review_evidence_invalid", detail) }
func ReviewDigest(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func NewReviewID() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}
func ValidReviewID(id string) bool { return reviewIDPattern.MatchString(id) }
func reviewJSON(value any) string {
	b, _ := json.MarshalIndent(value, "", "  ")
	return string(b) + "\n"
}
func reviewRunName(id string) string   { return "runs/" + id + "/run.json" }
func reviewBatchName(id string) string { return "batches/" + id + ".json" }
func reviewScope(ids []string, readOnly bool) LockScope {
	return LockScope{Groups: []string{reviewControlGroup}, Tasks: ids, ReadOnly: readOnly}
}
func readReviewJSON(tx *Transaction, name string, value any) (bool, error) {
	_, exists, err := readReviewJSONBytes(tx, name, value, false)
	return exists, err
}

func LockReviewRun(root, runID string) (func() error, error) {
	if !ValidReviewID(runID) {
		return nil, reviewError("run_id")
	}
	if err := ensureLayout(root); err != nil {
		return nil, err
	}
	if err := ensureControl(root); err != nil {
		return nil, err
	}
	f, err := fs.OpenLockFile(root, control(root, "locks", "review-run-"+runID+".lock"))
	if err != nil {
		return nil, err
	}
	lock, err := fs.LockExclusive(f)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return func() error { return errors.Join(lock.Unlock(), f.Close()) }, nil
}

func normalizedReviewTasks(ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		n, err := NormalizeTaskID(id)
		if err != nil {
			return nil, err
		}
		if !containsID(out, n) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, reviewError("task_ids")
	}
	return out, nil
}
func reviewCards(tx *Transaction, ids []string, fallback, frozen string) (string, error) {
	language := frozen
	group := ""
	for i, id := range ids {
		s, err := tx.Snapshot(id)
		if err != nil {
			return "", err
		}
		if !s.Entry.IsDirectory() {
			return "", kanbanError("board.migration_required", id)
		}
		if s.Entry.State != "working" && s.Entry.State != "review" {
			return "", memberStateRefusal(id, s.Entry.State, TaskGroupFrom(s.Text))
		}
		g := TaskGroupFrom(s.Text)
		if i == 0 {
			group = g
		} else if g != group || group == "" {
			return "", reviewError("task group membership")
		}
		l := MetadataFrom(s.Text, FieldLanguage)
		if l == "" {
			if frozen != "" {
				l = frozen
			} else {
				l = fallback
			}
		}
		if _, err := config.ValidateAgentLanguage(l); err != nil {
			return "", err
		}
		if language == "" {
			language = l
		} else if language != l {
			return "", reviewError(id + ": report_language")
		}
	}
	return language, nil
}

func PrepareReviewRunWithTransaction(root string, input ReviewInput, requirements map[string]string, attest BatchAttestations, advance *ReviewAdvance, originals map[string][]byte, version string, extensions ...TransactionExtension) (run ReviewRun, fresh bool, err error) {
	return prepareReviewRun(root, input, requirements, attest, advance, originals, version, false, extensions...)
}

func RetryPreparedReviewRun(root string, input ReviewInput, requirements map[string]string, advance *ReviewAdvance, originals map[string][]byte) (ReviewRun, error) {
	run, _, err := prepareReviewRun(root, input, requirements, nil, advance, originals, "", true)
	return run, err
}

func prepareReviewRun(root string, input ReviewInput, requirements map[string]string, attest BatchAttestations, advance *ReviewAdvance, originals map[string][]byte, version string, retryOnly bool, extensions ...TransactionExtension) (run ReviewRun, fresh bool, err error) {
	return prepareReviewRunWithRunner(fileTxRunner(root), input, requirements, attest, advance, originals, version, retryOnly, extensions...)
}

func prepareReviewRunWithRunner(runFn txRunner, input ReviewInput, requirements map[string]string, attest BatchAttestations, advance *ReviewAdvance, originals map[string][]byte, version string, retryOnly bool, extensions ...TransactionExtension) (run ReviewRun, fresh bool, err error) {
	if input.FindingsSchema < 0 || input.FindingsSchema > FindingsSchemaReceiver || input.RunID == "batches" || !ValidReviewID(input.RunID) || !ValidReviewID(input.BatchID) || input.PreviousRunID != "" && !ValidReviewID(input.PreviousRunID) {
		return run, false, reviewError("run/batch/previous ID")
	}
	input.TaskIDs, err = normalizedReviewTasks(input.TaskIDs)
	if err != nil {
		return run, false, err
	}
	if advance != nil && len(advance.ForeignCommits) == 0 {
		normalized := *advance
		normalized.ForeignCommits = nil
		advance = &normalized
	}
	input.Advance = advance
	input.InputHashes = map[string]string{}
	for name, data := range originals {
		if name != "task-context.md" && name != "review-context.md" {
			return run, false, reviewError("input name")
		}
		input.InputHashes[name] = ReviewDigest(data)
	}
	if len(originals) != 2 {
		return run, false, reviewError("missing inputs")
	}
	scopeIDs := input.TaskIDs
	err = runFn(nil, reviewScope(nil, true), func(tx *Transaction) error {
		var batch ReviewBatch
		ok, e := readReviewJSON(tx, reviewBatchName(input.BatchID), &batch)
		if e != nil {
			return e
		}
		if ok && batch.PlanID != "" {
			var p ReviewPlan
			found, e := readReviewJSON(tx, planName(batch.PlanID), &p)
			if e != nil {
				return e
			}
			if !found || p.PlanID != batch.PlanID {
				return reviewError("batch review plan required")
			}
			scopeIDs = p.TaskIDs
		}
		return nil
	})
	if err != nil {
		return run, false, err
	}
	err = runFn(nil, reviewScope(scopeIDs, retryOnly), func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(ReviewPreparation{Run: run, Fresh: fresh}) }()
		exists, e := readReviewJSON(tx, reviewRunName(input.RunID), &run)
		if e != nil {
			return e
		}
		if retryOnly && !exists {
			return reviewError("missing review run")
		}
		if exists {
			if e = RequireReviewRunNotAbandoned(run); e != nil {
				return e
			}
			if e = tx.requireNotCompactedTx(run); e != nil {
				return e
			}
		}
		fallback := input.ReportLanguage
		input.ReportLanguage = ""
		if exists {
			input.ReportLanguage = run.ReportLanguage
		} else {
			var existingBatch ReviewBatch
			known, e := readReviewJSON(tx, reviewBatchName(input.BatchID), &existingBatch)
			if e != nil {
				return e
			}
			if known {
				input.ReportLanguage = existingBatch.ReportLanguage
			}
		}

		cards, e := input.TaskIDs, error(nil)
		if exists {
			cards, e = ReviewRemainingMembersInTransaction(tx, cards)
		}
		if e != nil {
			return e
		}
		language, e := reviewCards(tx, cards, fallback, input.ReportLanguage)
		if e != nil {
			return e
		}
		input.ReportLanguage = language
		first, e := tx.Snapshot(input.TaskIDs[0])
		if e != nil {
			return e
		}
		input.TaskGroup = TaskGroupFrom(first.Text)
		if exists {
			return retryReviewRun(tx, run, input, requirements)
		}
		var batch ReviewBatch
		var runAdvance *reviewplan.Advance
		exists, e = readReviewJSON(tx, reviewBatchName(input.BatchID), &batch)
		if e != nil {
			return e
		}
		if !exists {
			if advance != nil || len(requirements) == 0 {
				return reviewError("new batch requires requirements; no advance")
			}
			if e = requireNoStrayBatch(tx, input.TaskIDs, input.BatchID); e != nil {
				return e
			}
			if err := validateRequirements(requirements); err != nil {
				return err
			}
			if err := validateNewRequirements(requirements); err != nil {
				return err
			}
			batch = ReviewBatch{TaskContextHash: input.InputHashes["task-context.md"], Schema: 1, BatchID: input.BatchID, TaskIDs: input.TaskIDs, Base: input.Base, TargetCommit: input.Commit, ReportLanguage: language, Requirements: requirements, Revision: 1}
			attest.attest(&batch)
		} else {
			if batch.TaskContextHash == "" {
				batch.TaskContextHash = input.InputHashes["task-context.md"]
			}
			if batch.Schema != 1 || batch.Base != input.Base || batch.ReportLanguage != language || len(requirements) > 0 && !reflect.DeepEqual(requirements, batch.Requirements) {
				return reviewError("batch binding conflict")
			}
			if e = requireRunMembers(tx, batch, input.TaskIDs); e != nil {
				return e
			}
			if batch.PlanID == "" {
				if e = requireNoStrayBatch(tx, input.TaskIDs, input.BatchID); e != nil {
					return e
				}
			}
			if batch.TaskContextHash != input.InputHashes["task-context.md"] {
				return frozenTaskContextError(tx, batch, input.PreviousRunID)
			}
			if batch.PlanID != "" {
				p, e := batchPlan(tx, batch)
				if e != nil {
					return e
				} else if !SameReviewCWD(p.CWD, input.CWD) {
					return reviewError("run/plan worktree mismatch: " + t("board.review_plan_worktree_mismatch", input.CWD, p.CWD, p.PlanID))
				}
				if e := validatePreviousClosure(tx, p, batch); e != nil {
					return e
				}
			}
			if batch.TargetCommit != input.Commit {
				if advance == nil || !advance.targetAccepted(batch.TargetCommit, advance.Target == input.Commit) {
					return runAdvanceRefusal(batch, input.Commit, advance)
				}

				runAdvance = &reviewplan.Advance{Revision: true, Target: true}
				if e = collectAdvanceFacts(tx, batch, *advance, runAdvance); e != nil {
					return e
				}
				if e = batch.recordAdvance(*advance); e != nil {
					return e
				}
				if e = syncPlannedBatchTarget(tx, batch, reviewPlanTargetSyncRequest{
					Kind:           "advance-file",
					PreviousTarget: advance.PreviousTarget,
				}); e != nil {
					return e
				}
			} else if advance != nil {
				return reviewError("redundant batch advance")
			}
		}
		var closed ReviewClosure
		if ok, e := readReviewJSON(tx, closureName(batch.BatchID), &closed); e != nil {
			return e
		} else if ok {
			return reviewError("batch already closed")
		}

		if runAdvance != nil && !batchViewKernel().step(*runAdvance) {
			return reviewError("batch advance refused")
		}
		if batch.Requirements[input.Role] != "required" {
			return reviewError("role is not required")
		}
		if !allowsPlanEvidence(planevidence.PreviousPair{Previous: input.PreviousRunID != "", Reviewed: input.ReviewedCommit != ""}) {
			return reviewError("previous_run_id/reviewed_commit")
		}
		if input.PreviousRunID != "" {
			var previous ReviewRun
			ok, e := readReviewJSON(tx, reviewRunName(input.PreviousRunID), &previous)
			if e != nil {
				return e
			}
			if !allowsPlanEvidence(planevidence.PreviousRun{
				Found: ok, Batch: previous.BatchID == input.BatchID, Role: previous.Role == input.Role,
				Reviewer: previous.Reviewer == input.Reviewer, Base: previous.Base == input.Base, Commit: previous.Commit == input.ReviewedCommit,
			}) || !reviewRunComplete(previous) {
				return reviewError("previous run mismatch or incomplete publication")
			}
			if e = verifyPublishedReview(tx, previous); e != nil {
				return e
			}
			if input.FindingsSchema > 0 {
				context, e := incrementalReviewContext(tx, previous)
				if e != nil {
					return e
				}
				source, _, e := SplitReviewContext(originals["review-context.md"])
				if e != nil {
					return e
				}
				if ReviewDigest(context) != ReviewDigest(source) {
					return reviewError("incremental source changed before intent publication")
				}
			}
		}
		cycles, e := memberCycles(tx, input.TaskIDs)
		if e != nil {
			return e
		}
		if run, e = createReviewRun(input, version, time.Now().UTC().Format(time.RFC3339Nano), cycles); e != nil {
			return e
		}
		if e = tx.PutGroup(reviewControlGroup, reviewBatchName(input.BatchID), reviewJSON(batch)); e != nil {
			return e
		}
		for name, data := range originals {
			if e = tx.putGroupBytes(reviewControlGroup, "runs/"+input.RunID+"/inputs/"+name, data); e != nil {
				return e
			}
		}
		for _, name := range []string{"output.raw", "stdout.log", "error.log"} {
			if e = tx.PutGroup(reviewControlGroup, "runs/"+input.RunID+"/staging/"+name, ""); e != nil {
				return e
			}
		}
		fresh = true
		return tx.PutGroup(reviewControlGroup, reviewRunName(input.RunID), reviewJSON(run))
	}, extensions...)
	return
}
func reviewRole(role string) bool {
	return role == "PM" || role == "QA" || role == "CSA" || role == "Hacker" || role == "PMQA" || role == "Security"
}

func allPublished(run ReviewRun) bool {
	for _, id := range run.TaskIDs {
		if !run.Published[id] {
			return false
		}
	}
	return len(run.TaskIDs) > 0
}

func ReviewStaging(root, runID string) (string, error) {
	if !ValidReviewID(runID) {
		return "", reviewError("run_id")
	}
	path := control(root, "groups", reviewControlGroup, "runs", runID, "staging")
	_, err := fs.DirectoryIdentity(root, path)
	return path, err
}

func UpdateReviewRunWithTransaction(root string, run ReviewRun, extensions ...TransactionExtension) error {
	_, err := updateReviewRunWithRunner(fileTxRunner(root), run, extensions...)
	return err
}

func updateReviewRunWithRunner(runFn txRunner, run ReviewRun, extensions ...TransactionExtension) (ReviewRun, error) {
	var updated ReviewRun
	err := runFn(nil, reviewScope(nil, false), func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(updated) }()
		var old ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(run.RunID), &old)
		if err != nil {
			return err
		}
		if !updateReviewRunAllowed(old, ok, run) {
			return reviewError("run update conflict")
		}
		if !reviewRunUpdateFieldsPreserved(old, run) {
			return reviewError("run update protected fields conflict")
		}
		updated = old
		updated.Phase = run.Phase
		updated.LaunchStatus = run.LaunchStatus
		updated.ExecutionStatus = run.ExecutionStatus
		updated.ExitCode = run.ExitCode
		updated.FailureReason = run.FailureReason
		return tx.PutGroup(reviewControlGroup, reviewRunName(updated.RunID), reviewJSON(updated))
	}, extensions...)
	return updated, err
}

func StoreReviewArtifactWithTransaction(root, runID, name string, data []byte, extensions ...TransactionExtension) error {
	return storeReviewArtifactWithRunner(fileTxRunner(root), runID, name, data, extensions...)
}

func storeReviewArtifactWithRunner(runFn txRunner, runID, name string, data []byte, extensions ...TransactionExtension) error {
	if !ValidReviewID(runID) || (name != "prompt.txt" && name != "review-contract.md" && name != "evidence.txt") {
		return reviewError("artifact")
	}
	return runFn(nil, reviewScope(nil, false), func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(map[string]string{"run_id": runID}) }()
		var run ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(runID), &run)
		if err != nil {
			return err
		}
		st := projectReviewRun(run, ok, "")

		if _, accepted := stepReviewRun(st, storeReviewArtifactEvent(name, true)); !accepted {
			return reviewError("artifact phase")
		}
		path := "runs/" + runID + "/inputs/" + name
		old, exists, err := tx.ReadGroup(reviewControlGroup, path)
		if err != nil {
			return err
		}
		if st, err = projectReviewArtifacts(tx, runID, st); err != nil {
			return err
		}
		if _, accepted := stepReviewRun(st, storeReviewArtifactEvent(name, exists && string(old) == string(data))); !accepted {
			return reviewError("artifact conflict")
		}
		if exists {
			return nil
		}
		return tx.putGroupBytes(reviewControlGroup, path, data)
	}, extensions...)
}

func FinalizeReviewRunWithTransaction(root string, run ReviewRun, report []byte, extensions ...TransactionExtension) (ReviewRun, error) {
	return finalizeReviewRunWithRunner(fileTxRunner(root), run, report, extensions...)
}

func finalizeReviewRunWithRunner(runFn txRunner, run ReviewRun, report []byte, extensions ...TransactionExtension) (ReviewRun, error) {
	var finalized ReviewRun
	err := runFn(nil, reviewScope(run.TaskIDs, false), func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(finalized) }()
		var old ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(run.RunID), &old)
		if err != nil {
			return err
		}
		if ok && reflect.DeepEqual(old.ReviewInput, run.ReviewInput) && !reviewRunFinalizeFieldsPreserved(old, run) {
			return reviewError("finalize protected fields conflict")
		}
		finalized = old
		finalized.ReviewInput = run.ReviewInput
		finalized.LaunchStatus = run.LaunchStatus
		finalized.ExecutionStatus = run.ExecutionStatus
		finalized.ExitCode = run.ExitCode
		finalized.FailureReason = run.FailureReason
		var files map[string][]byte
		next, err := finalizeReviewRun(old, ok, &finalized, report, func() bool {
			if finalized.ExecutionStatus != "ok" || finalized.FindingsSchema <= 0 {
				return false
			}
			findings, e := ParseReviewFindings(report)
			if e != nil && finalized.FindingsSchema == FindingsSchemaReceiver {

				e = nil
			} else if e == nil {
				e = validateFindingLineage(tx, finalized, findings)
			}
			if e == nil {
				return false
			}
			finalized.ExecutionStatus = "failed"
			finalized.ExitCode = 1
			finalized.FailureReason = "invalid structured review report: " + e.Error()
			return true
		}, func() (missing, err error) {
			if files, err = reviewOriginals(tx, finalized.RunID, false); err != nil {
				return nil, err
			}
			if report != nil {
				files["report.md"] = report
			}
			for _, name := range []string{"task-context.md", "review-context.md", "output.raw", "stdout.log", "error.log"} {
				if _, ok := files[name]; !ok {
					return reviewError("missing original: " + name), nil
				}
			}
			return nil, nil
		})
		if err != nil {
			return err
		}
		finalized.Hashes = map[string]string{}
		for name, data := range files {
			finalized.Hashes[name] = ReviewDigest(data)
			if err = tx.putGroupBytes(reviewControlGroup, "runs/"+finalized.RunID+"/originals/"+name, data); err != nil {
				return err
			}
		}
		finalized.Phase = reviewRunPhaseName(next.Phase)
		finalized.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		start, err := time.Parse(time.RFC3339Nano, finalized.CreatedAt)
		if err != nil {
			return err
		}
		finalized.DurationMS = time.Since(start).Milliseconds()
		sidecar := finalized
		sidecar.Published = nil
		if err = tx.PutGroup(reviewControlGroup, "runs/"+finalized.RunID+"/sidecar.json", reviewJSON(sidecar)); err != nil {
			return err
		}
		return tx.PutGroup(reviewControlGroup, reviewRunName(finalized.RunID), reviewJSON(finalized))
	}, extensions...)
	return finalized, err
}
func reviewOriginals(tx *Transaction, id string, final bool) (map[string][]byte, error) {
	result := map[string][]byte{}
	names := map[string]string{"task-context.md": "inputs", "review-context.md": "inputs", "prompt.txt": "inputs", "review-contract.md": "inputs", "evidence.txt": "inputs", "output.raw": "staging", "stdout.log": "staging", "error.log": "staging", ReviewProcessEvidence: "staging"}
	if final {
		names["report.md"] = "originals"
	}
	for name, dir := range names {
		if final {
			dir = "originals"
		}
		data, ok, err := tx.StagedGroup(reviewControlGroup, "runs/"+id+"/"+dir+"/"+name)
		if err != nil {
			return nil, err
		}
		if ok {
			result[name] = data
		}
	}
	return result, nil
}

func verifyReviewHashes(files map[string][]byte, hashes map[string]string, compacted func(name string) bool) error {
	for name := range files {
		if _, ok := hashes[name]; !ok {
			return reviewError("original set mismatch")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(hashes)) {
		data, ok := files[name]
		if !ok && compacted(name) {
			continue
		}
		if !ok || ReviewDigest(data) != hashes[name] {
			return reviewError(name + ": hash mismatch")
		}
	}
	return nil
}
func putImmutableReview(tx *Transaction, id, name string, data []byte) error {
	old, err := tx.Read(id, name)
	if err == nil {
		if old == string(data) {
			return nil
		}
		return reviewError(name + ": immutable conflict")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return tx.PutBytes(id, name, data)
}
func reviewIndex(run ReviewRun) ReviewIndex {
	report := "reviews/" + run.RunID + "/output.raw"
	if _, ok := run.Hashes["report.md"]; ok {
		report = "reviews/" + run.RunID + "/report.md"
	}
	return ReviewIndex{run.RunID, run.BatchID, run.Role, run.ExecutionStatus, run.Base, run.Commit, run.PreviousRunID, report}
}

var reviewSectionRe = regexp.MustCompile(`(?m)^## REVIEWS[ \t\r]*$`)

func reviewSectionBounds(text string) (start, end int, found bool, err error) {
	matches := reviewSectionRe.FindAllStringIndex(text, -1)
	if len(matches) > 1 {
		return 0, 0, false, reviewError("duplicate REVIEWS section")
	}
	if len(matches) == 0 {
		return 0, 0, false, nil
	}
	start, end = matches[0][1], len(text)
	if next := headingRe.FindStringIndex(text[start:]); next != nil {
		end = start + next[0]
	}
	return start, end, true, nil
}

func appendReviewIndex(text, line string) (string, error) {
	start, end, found, err := reviewSectionBounds(text)
	if err != nil {
		return "", err
	}
	newline := "\n"
	if found && start > 0 && text[start-1] == '\r' || !found && strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	if !found {
		return strings.TrimRight(text, "\r\n") + newline + newline + "## REVIEWS" + newline + newline + "- " + line + newline, nil
	}
	result := strings.TrimRight(text[:end], "\r\n") + newline + "- " + line + newline
	if end < len(text) {
		result += newline + text[end:]
	}
	return result, nil
}

func ParseReviewIndexes(text string) ([]ReviewIndex, error) {
	start, end, found, err := reviewSectionBounds(text)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	body := strings.TrimSpace(text[start:end])
	var result []ReviewIndex
	seen := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var index ReviewIndex
		if !strings.HasPrefix(line, "- ") || json.Unmarshal([]byte(strings.TrimPrefix(line, "- ")), &index) != nil || !ValidReviewID(index.RunID) || !ValidReviewID(index.BatchID) || !reviewRole(index.Role) || seen[index.RunID] {
			return nil, reviewError("invalid/duplicate review index")
		}
		seen[index.RunID] = true
		result = append(result, index)
	}
	return result, nil
}
func verifyCardReview(tx *Transaction, id string, manifest ReviewManifest, sidecar []byte) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", manifest.Input.RunID, err)
		}
	}()

	prefix := "reviews/" + manifest.Input.RunID + "/"
	b, err := tx.Read(id, prefix+"manifest.json")
	if err != nil {
		return err
	}
	var actual ReviewManifest
	if json.Unmarshal([]byte(b), &actual) != nil || !reflect.DeepEqual(actual, manifest) {
		return reviewError("manifest conflict")
	}
	b, err = tx.Read(id, prefix+"sidecar.json")
	if err != nil {
		return err
	}
	if b != string(sidecar) || ReviewDigest([]byte(b)) != manifest.SidecarHash {
		return reviewError("sidecar hash mismatch")
	}
	compacted, err := tx.compactionLookupTx(ReviewRun{ReviewInput: manifest.Input})
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(manifest.Hashes)) {
		hash := manifest.Hashes[name]
		b, err = tx.Read(id, prefix+name)
		if errors.Is(err, os.ErrNotExist) && compacted(compactedCardPre+id, name) {
			continue
		}
		if err != nil {
			return err
		}
		if ReviewDigest([]byte(b)) != hash {
			return reviewError(name + ": hash mismatch")
		}
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return err
	}
	indexes, err := ParseReviewIndexes(s.Text)
	if err != nil {
		return err
	}
	var run ReviewRun
	if json.Unmarshal(sidecar, &run) != nil {
		return reviewError("sidecar schema")
	}
	language := MetadataFrom(s.Text, FieldLanguage)
	if language != "" && language != run.ReportLanguage || TaskGroupFrom(s.Text) != run.TaskGroup {
		return reviewError("card language/group binding")
	}
	matches := 0
	for _, index := range indexes {
		if index.RunID == run.RunID {
			matches++
			if index != reviewIndex(run) {
				return reviewError("index mismatch")
			}
		}
	}
	if matches != 1 {
		return reviewError("missing index")
	}
	return nil
}

func ReadReviewRun(root, id string) (run ReviewRun, err error) {
	return fileTxRunner(root).ReadReviewRun(id)
}

func (runFn txRunner) ReadReviewRun(id string) (run ReviewRun, err error) {
	if !ValidReviewID(id) {
		return run, reviewError("run_id")
	}
	err = runFn(nil, reviewScope(nil, true), func(tx *Transaction) error {
		ok, e := readReviewJSON(tx, reviewRunName(id), &run)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing run: " + id)
		}
		return nil
	})
	return
}
func ReviewPublicationComplete(root, id string) error {
	return reviewPublicationCompleteWithRunner(fileTxRunner(root), id)
}

func reviewPublicationCompleteWithRunner(runFn txRunner, id string) error {
	run, err := runFn.ReadReviewRun(id)
	if err != nil {
		return err
	}
	if !reviewRunComplete(run) {
		return reviewError(id + ": incomplete publication")
	}
	return runFn(nil, reviewScope(run.TaskIDs, true), func(tx *Transaction) error {
		return verifyPublishedReview(tx, run)
	})
}

func LookupReviewRun(root, id string) (run ReviewRun, exists bool, err error) {
	return lookupReviewRunWithRunner(fileTxRunner(root), id)
}

func lookupReviewRunWithRunner(runFn txRunner, id string) (run ReviewRun, exists bool, err error) {
	if !ValidReviewID(id) {
		return run, false, reviewError("run_id")
	}
	err = runFn(nil, reviewScope(nil, true), func(tx *Transaction) error {
		var e error
		exists, e = readReviewJSON(tx, reviewRunName(id), &run)
		return e
	})
	return
}

func ReadReviewOriginal(root, id, name string) (data []byte, err error) {
	return readReviewOriginalWithRunner(fileTxRunner(root), id, name)
}

func readReviewOriginalWithRunner(runFn txRunner, id, name string) (data []byte, err error) {
	if !ValidReviewID(id) {
		return nil, reviewError("run_id")
	}
	err = runFn(nil, reviewScope(nil, true), func(tx *Transaction) error {
		var run ReviewRun
		ok, e := readReviewJSON(tx, reviewRunName(id), &run)
		if e != nil {
			return e
		}
		if !reviewRunFinal(run, ok) {
			return reviewError("run not finalized")
		}
		hash, ok := run.Hashes[name]
		if !ok {
			return os.ErrNotExist
		}
		data, ok, e = tx.ReadGroup(reviewControlGroup, "runs/"+id+"/originals/"+name)
		if e != nil {
			return e
		}
		if !ok {
			compacted, e := tx.compactionLookupTx(run)
			if e != nil {
				return e
			}
			if compacted(compactedOriginals, name) {
				return compactedError(id, name)
			}
		}
		if !ok || ReviewDigest(data) != hash {
			return reviewError("original hash mismatch")
		}
		return nil
	})
	return
}
