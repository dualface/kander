package board

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/reviewdisposition"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
)

type ReviewBatchResolutionRequest struct {
	BatchID         string                  `json:"batch_id"`
	CoveringBatchID string                  `json:"covering_batch_id"`
	Findings        []ReviewResolvedFinding `json:"findings"`
}

type ReviewResolvedFinding struct {
	RunID        string `json:"run_id"`
	FindingID    string `json:"finding_id"`
	Status       string `json:"status"`
	Basis        string `json:"basis"`
	FixCommit    string `json:"fix_commit,omitempty"`
	Verification string `json:"verification,omitempty"`
	Decision     string `json:"decision,omitempty"`
}

type ReviewResolvedRun struct {
	RunID      string `json:"run_id"`
	ReportHash string `json:"report_hash"`
}

type ReviewResolutionGit struct {
	CWD        string          `json:"cwd"`
	VerifiedAt string          `json:"verified_at"`
	Edges      []ReviewGitEdge `json:"edges"`
}

type ReviewBatchResolution struct {
	Request       ReviewBatchResolutionRequest `json:"request"`
	Author        string                       `json:"author"`
	Basis         string                       `json:"basis"`
	BatchRevision uint64                       `json:"batch_revision"`
	Runs          []ReviewResolvedRun          `json:"runs"`
	Git           ReviewResolutionGit          `json:"git"`
	RecordedAt    string                       `json:"recorded_at"`
}

type batchResolutionFacts struct {
	batch ReviewBatch
	runs  []ReviewRun
	bound []ReviewResolvedRun
	edges []ReviewGitEdge
}

func validateResolutionProvenance(x ReviewPlanExtension) error {
	if x.ResolveBatch == nil || !ValidReviewID(x.PlanID) || x.ExpectedRevision == 0 || strings.TrimSpace(x.Author) == "" || strings.TrimSpace(x.Basis) == "" {
		return reviewError("plan extension provenance")
	}
	if x.Batch != nil || x.Seal || len(x.RebindCycles) > 0 || len(x.SyncTargets) > 0 || len(x.RetargetBatches) > 0 || x.AddMembers != nil || len(x.DropBatches) > 0 || x.ReleaseObligation != nil || strings.TrimSpace(x.Decision) != "" {
		return reviewError(t("board.review_resolve_exclusive"))
	}
	if !ValidReviewID(x.ResolveBatch.BatchID) || !ValidReviewID(x.ResolveBatch.CoveringBatchID) {
		return reviewError("resolve_batch batch IDs")
	}
	return nil
}

func resolutionScope(root string, x ReviewPlanExtension) ([]string, error) {
	return resolutionScopeWithRunner(fileTxRunner(root), x)
}

func resolutionScopeWithRunner(runFn txRunner, x ReviewPlanExtension) ([]string, error) {
	if err := validateResolutionProvenance(x); err != nil {
		return nil, err
	}
	var ids []string
	err := runFn(nil, reviewScope(nil, true), func(tx *Transaction) error {
		var p ReviewPlan
		ok, e := readReviewJSON(tx, planName(x.PlanID), &p)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing plan")
		}
		var b ReviewBatch
		ok, e = readReviewJSON(tx, reviewBatchName(x.ResolveBatch.BatchID), &b)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError(t("board.review_resolve_missing", x.ResolveBatch.BatchID))
		}
		ids = slices.Compact(slices.Sorted(slices.Values(slices.Concat(p.TaskIDs, b.TaskIDs))))
		return nil
	})
	return ids, err
}

func resolutionEntry(tx *Transaction, x ReviewPlanExtension, git func(ReviewPlan, batchResolutionFacts) error) (ReviewPlan, batchResolutionFacts, error) {
	var p ReviewPlan
	var facts batchResolutionFacts
	ok, err := readReviewJSON(tx, planName(x.PlanID), &p)
	if err != nil {
		return p, facts, err
	}
	if !ok {
		return p, facts, reviewError("missing plan: " + x.PlanID)
	}
	f := reviewplan.Resolve{Cas: p.Revision == x.ExpectedRevision}
	var refusal error
	if !f.Cas {
		refusal = planRevisionRefusal("plan extension CAS/sealed conflict", p, x.ExpectedRevision)
	}
	if refusal == nil {

		if err = verifyPlanCopiesFor(tx, p, false); err != nil {
			return p, facts, err
		}
		if f.Fresh = resolvedBatch(p, x.ResolveBatch.BatchID) == nil; !f.Fresh {
			refusal = reviewError(t("board.review_resolve_repeat", x.ResolveBatch.BatchID, p.PlanID))
		}
	}
	if refusal == nil {
		facts, refusal = batchResolutionCheck(tx, p, *x.ResolveBatch)
		f.Covered = refusal == nil
	}
	if refusal == nil {
		f.Published = true
		for _, run := range facts.runs {
			if refusal = verifyPublishedReview(tx, run); refusal != nil {
				f.Published = false
				break
			}
		}
	}
	if refusal == nil {
		refusal = git(p, facts)
		f.Git = refusal == nil
	}
	pk, err := projectPlan(tx, p, kernelBound(p))
	if err != nil {
		return p, facts, err
	}
	if !pk.step(f) {
		return p, facts, firstError(refusal, reviewError("resolve_batch refused"))
	}
	return p, facts, nil
}

func previewGit(ReviewPlan, batchResolutionFacts) error { return nil }

func ReviewBatchResolutionEdges(root string, x ReviewPlanExtension) (edges []ReviewGitEdge, err error) {
	ids, err := resolutionScope(root, x)
	if err != nil {
		return nil, err
	}
	err = WithTransaction(root, reviewScope(ids, true), func(tx *Transaction) error {
		_, facts, e := resolutionEntry(tx, x, previewGit)
		edges = facts.edges
		return e
	})
	return edges, err
}

func ResolveReviewBatch(root string, x ReviewPlanExtension, git ReviewResolutionGit) error {
	return ResolveReviewBatchWithTransaction(root, x, git)
}

func ResolveReviewBatchWithTransaction(root string, x ReviewPlanExtension, git ReviewResolutionGit, extensions ...TransactionExtension) error {
	return resolveReviewBatchWithRunner(fileTxRunner(root), x, git, extensions...)
}

func resolveReviewBatchWithRunner(runFn txRunner, x ReviewPlanExtension, git ReviewResolutionGit, extensions ...TransactionExtension) error {
	ids, err := resolutionScopeWithRunner(runFn, x)
	if err != nil {
		return err
	}
	return runFn(nil, reviewScope(ids, false), func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(map[string]string{"plan_id": x.PlanID}) }()
		p, facts, err := resolutionEntry(tx, x, func(p ReviewPlan, facts batchResolutionFacts) error {
			if !SameReviewCWD(git.CWD, p.CWD) || !reflect.DeepEqual(facts.edges, git.Edges) {
				return reviewError("Git evidence binding")
			}
			if _, err := time.Parse(time.RFC3339Nano, git.VerifiedAt); err != nil {
				return reviewError("Git verification timestamp")
			}
			return nil
		})
		if err != nil {
			return err
		}
		previous := p
		now := time.Now().UTC().Format(time.RFC3339Nano)
		record := ReviewBatchResolution{Request: *x.ResolveBatch, Author: x.Author, Basis: x.Basis, BatchRevision: facts.batch.Revision, Runs: facts.bound, Git: git, RecordedAt: now}
		p.ResolvedBatches = append(slices.Clone(p.ResolvedBatches), record)
		if err := advanceReviewRevision(&p.Revision); err != nil {
			return err
		}
		if err = putPlanCopies(tx, p); err != nil {
			return err
		}
		if err = tx.PutGroup(reviewControlGroup, fmt.Sprintf("plan-history/%s/%d.json", p.PlanID, p.Revision), reviewJSON(struct {
			Previous   ReviewPlan            `json:"previous"`
			Request    ReviewPlanExtension   `json:"request"`
			Resolution ReviewBatchResolution `json:"resolution"`
			RecordedAt string                `json:"recorded_at"`
		}{previous, x, record, now})); err != nil {
			return err
		}
		return tx.PutGroup(reviewControlGroup, planName(p.PlanID), reviewJSON(p))
	}, extensions...)
}

func resolvedBatch(p ReviewPlan, id string) *ReviewBatchResolution {
	at := slices.IndexFunc(p.ResolvedBatches, func(r ReviewBatchResolution) bool { return r.Request.BatchID == id })
	if at < 0 {
		return nil
	}
	return &p.ResolvedBatches[at]
}

func verifyBatchResolution(tx *Transaction, p ReviewPlan, r ReviewBatchResolution) error {
	batch := r.Request.BatchID
	stale := func(detail string) error { return reviewError(t("board.review_resolve_stale", batch, detail)) }
	facts, err := batchResolutionCheck(tx, p, r.Request)
	if err != nil {
		return stale(err.Error())
	}
	if facts.batch.Revision != r.BatchRevision {
		return stale(fmt.Sprintf("revision %d, resolved at %d", facts.batch.Revision, r.BatchRevision))
	}
	if !slices.Equal(facts.bound, r.Runs) {
		return stale("runs or report hashes")
	}
	if !reflect.DeepEqual(facts.edges, r.Git.Edges) || !SameReviewCWD(r.Git.CWD, p.CWD) {
		return stale("Git evidence")
	}
	if strings.TrimSpace(r.Author) == "" || strings.TrimSpace(r.Basis) == "" {
		return stale("author and basis")
	}
	if _, err = time.Parse(time.RFC3339Nano, r.Git.VerifiedAt); err != nil {
		return stale("Git timestamp")
	}
	if _, err = time.Parse(time.RFC3339Nano, r.RecordedAt); err != nil {
		return stale("recorded timestamp")
	}
	return nil
}

func batchResolutionCheck(tx *Transaction, p ReviewPlan, r ReviewBatchResolutionRequest) (facts batchResolutionFacts, err error) {
	if slices.ContainsFunc(p.Batches, func(pb ReviewPlanBatch) bool { return pb.BatchID == r.BatchID }) {
		return facts, reviewError(t("board.review_resolve_planned", r.BatchID, p.PlanID))
	}
	b := &facts.batch
	ok, err := readReviewJSON(tx, reviewBatchName(r.BatchID), b)
	if err != nil {
		return facts, err
	}
	if !ok {
		return facts, reviewError(t("board.review_resolve_missing", r.BatchID))
	}
	if err = validateRequirements(b.Requirements); err != nil {
		return facts, err
	}
	if facts.runs, err = batchRuns(tx, *b); err != nil {
		return facts, err
	}
	facts.runs = withoutAbandonedRuns(facts.runs)
	if len(facts.runs) == 0 {
		return facts, reviewError(t("board.review_resolve_no_run", r.BatchID))
	}
	closure, err := coveringClosure(tx, p, r.CoveringBatchID)
	if err != nil {
		return facts, err
	}
	cover := closure.View.Batch
	if err = requireCoveredMembers(tx, p, *b, cover); err != nil {
		return facts, err
	}
	for _, role := range reviewRequirementRoles(b.Requirements) {
		if b.Requirements[role] == "required" && cover.Requirements[role] != "required" {
			return facts, reviewError(t("board.review_resolve_role", role, r.BatchID, cover.BatchID))
		}
	}
	items, err := resolutionItems(tx, &facts)
	if err != nil {
		return facts, err
	}
	facts.edges = []ReviewGitEdge{{Ancestor: cover.Base, Descendant: b.Base}, {Ancestor: b.TargetCommit, Descendant: cover.TargetCommit}}
	seen := map[FindingRef]bool{}
	for _, f := range r.Findings {
		ref := FindingRef{RunID: f.RunID, FindingID: f.FindingID}
		item, ok := items[ref]
		if !resolutionAllows(reviewdisposition.ResolveReference{Known: ok, Seen: seen[ref]}) {
			if !ok {
				return facts, reviewError(t("board.review_resolve_finding_unknown", ref.key(), r.BatchID))
			}
			return facts, reviewError(t("board.review_resolve_finding_duplicate", ref.key()))
		}
		seen[ref] = true
		if err = validateResolvedFinding(f, ref, item.finding); err != nil {
			return facts, err
		}
		if !resolutionAllows(reviewdisposition.ResolveOrder{Status: kernelDispositionStatus(f.Status), SameCommit: f.FixCommit == item.run.Commit}) {
			return facts, reviewError(t("board.review_resolve_fix_order", ref.key(), item.run.Commit))
		}
		if f.Status != "fixed" {
			continue
		}
		conclusion, err := conclusionCommit(closure, item.run)
		if err != nil {
			return facts, err
		}
		facts.edges = append(facts.edges, ReviewGitEdge{Ancestor: item.run.Commit, Descendant: f.FixCommit}, ReviewGitEdge{Ancestor: f.FixCommit, Descendant: conclusion})
	}
	for ref := range items {
		if !resolutionAllows(reviewdisposition.ResolveCovered{Seen: seen[ref]}) {
			return facts, reviewError(t("board.review_resolve_finding_missing", ref.key()))
		}
	}
	slices.SortFunc(facts.edges, func(a, b ReviewGitEdge) int {
		return strings.Compare(a.Ancestor+"/"+a.Descendant, b.Ancestor+"/"+b.Descendant)
	})
	facts.edges = slices.Compact(facts.edges)
	for _, edge := range facts.edges {
		if !validCommit(edge.Ancestor) || !validCommit(edge.Descendant) {
			return facts, reviewError("full commit required")
		}
	}
	return facts, nil
}

func coveringClosure(tx *Transaction, p ReviewPlan, id string) (c ReviewClosure, err error) {
	if !slices.ContainsFunc(p.Batches, func(pb ReviewPlanBatch) bool { return pb.BatchID == id }) {
		return c, reviewError(t("board.review_resolve_cover_unknown", id, p.PlanID))
	}
	ok, err := readReviewJSON(tx, closureName(id), &c)
	if err != nil {
		return c, err
	}
	if !ok {
		return c, reviewError(t("board.review_resolve_cover_open", id))
	}
	return c, verifyClosureIntegrity(tx, c)
}

func requireCoveredMembers(tx *Transaction, p ReviewPlan, b, cover ReviewBatch) error {
	shared := false
	for _, id := range b.TaskIDs {
		if !containsID(p.TaskIDs, id) {
			continue
		}
		shared = true
		excluded, err := memberExcluded(tx, id)
		if err != nil {
			return err
		}
		if !excluded && !containsID(cover.TaskIDs, id) {
			return reviewError(t("board.review_resolve_member", id, b.BatchID, cover.BatchID))
		}
	}
	if !shared {
		return reviewError(t("board.review_resolve_no_member", b.BatchID, p.PlanID))
	}
	return nil
}

type resolutionItem struct {
	run     ReviewRun
	finding ReviewFinding
}

func resolutionItems(tx *Transaction, facts *batchResolutionFacts) (map[FindingRef]resolutionItem, error) {
	items := map[FindingRef]resolutionItem{}
	for _, run := range facts.runs {
		if run.Phase != "finalized" || !allPublished(run) {
			return nil, reviewError(t("board.review_resolve_publication", run.RunID))
		}
		facts.bound = append(facts.bound, ReviewResolvedRun{RunID: run.RunID, ReportHash: run.Hashes["report.md"]})
		failed := run.ExecutionStatus != "ok"
		if failed && run.Hashes["report.md"] == "" {
			continue
		}
		findings, err := runFindings(tx, run)
		if failed && err != nil {
			return nil, reviewError(t("board.review_resolve_failed_report", run.RunID))
		}
		if errors.Is(err, errInterpretationPending) {
			return nil, reviewError(t("board.review_resolve_interpret", run.RunID))
		}
		if err != nil {
			return nil, err
		}
		for _, f := range findings.all() {
			items[FindingRef{RunID: run.RunID, FindingID: f.ID}] = resolutionItem{run: run, finding: f}
		}
	}
	return items, nil
}

func resolutionAllows(event reviewdisposition.Event) bool {
	_, ok := stepPair(reviewdisposition.Initial(dispositionParams), event)
	return ok
}

func validateResolvedFinding(f ReviewResolvedFinding, ref FindingRef, item ReviewFinding) error {
	id := ref.key()
	gate, status := mustFix(item.Tier), kernelDispositionStatus(f.Status)
	if !resolutionAllows(reviewdisposition.ResolveDecision{
		Status: status, Gate: gate, Decision: strings.TrimSpace(f.Decision) != "", HasFix: f.FixCommit != "",
	}) {
		return reviewError(t("board.review_resolve_must_fix", id))
	}
	if !resolutionAllows(reviewdisposition.ResolveStatus{Status: status, Gate: gate, Basis: strings.TrimSpace(f.Basis) != ""}) {
		return reviewError(t("board.review_resolve_status", id))
	}
	if !resolutionAllows(reviewdisposition.ResolveEvidence{
		Status: status, ValidFix: validCommit(f.FixCommit), Verified: strings.TrimSpace(f.Verification) != "",
		HasFix: f.FixCommit != "", HasVerification: f.Verification != "",
	}) {
		if status == reviewdisposition.StatusFixed {
			return reviewError(t("board.review_resolve_fixed", id))
		}
		return reviewError(t("board.review_resolve_fix_evidence", id))
	}
	return nil
}

func conclusionCommit(c ReviewClosure, run ReviewRun) (string, error) {
	conclusion, ok := c.Request.Roles[run.Role]
	if ok {
		for _, rv := range c.View.Runs {
			if rv.Run.RunID == conclusion.RunID {
				return rv.Run.Commit, nil
			}
		}
	}
	return "", reviewError(t("board.review_resolve_role", run.Role, run.BatchID, c.BatchID))
}
