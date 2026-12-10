package board

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/statemachine/reviewconclusion"
	"github.com/dualface/kander/v2/internal/statemachine/reviewobligation"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
)

type ReviewRunView struct {
	FindingsStatus string                `json:"findings_status,omitempty"`
	Interpretation *ReviewInterpretation `json:"interpretation,omitempty"`
	Run            ReviewRun             `json:"run"`
	Findings       *ReviewFindings       `json:"findings,omitempty"`
	Assignment     *ReviewAssignment     `json:"assignment,omitempty"`
	Records        []ReviewDisposition   `json:"records"`
	// Withdrawn repeats the records whose finding was withdrawn with its member.
	// omitempty keeps views written before the field byte-identical on re-encode.
	Withdrawn []ReviewDisposition `json:"withdrawn,omitempty"`
}

// ReviewBatchView is generated from originals; it never substitutes an orchestrator's
// wording for author records. Members without findings need no author submission.
type ReviewBatchView struct {
	Schema int             `json:"schema"`
	Batch  ReviewBatch     `json:"batch"`
	Runs   []ReviewRunView `json:"runs"`
	// AbandonedRuns lists the runs of the batch that were abandoned: they are no
	// longer runs of the batch, so Runs holds neither them nor their findings.
	// omitempty keeps views of batches without one byte-identical.
	AbandonedRuns []ReviewAbandonedRun `json:"abandoned_runs,omitempty"`
}
type ReviewRoleConclusion struct {
	RunID    string `json:"run_id"`
	PassedAt string `json:"passed_at"`
	Basis    string `json:"basis"`
}
type ReviewOpinion struct {
	Author  string      `json:"author"`
	Basis   string      `json:"basis"`
	Finding *FindingRef `json:"finding,omitempty"`
}
type ReviewCloseRequest struct {
	Mechanical       []ReviewMechanicalAssessment    `json:"mechanical,omitempty"`
	BatchID          string                          `json:"batch_id"`
	ExpectedRevision uint64                          `json:"expected_revision"`
	ViewHash         string                          `json:"view_hash"`
	Author           string                          `json:"author"`
	Roles            map[string]ReviewRoleConclusion `json:"roles"`
	ResolvedFailures map[string]string               `json:"resolved_failures"`
	SupersededRuns   map[string]ReviewSupersededRun  `json:"superseded_runs,omitempty"`
	Opinions         []ReviewOpinion                 `json:"opinions"`
}

// ReviewSupersededRun retires a parallel duplicate of a conclusion-chain run. With
// a user decision reference it also retires a root run that cannot join the chain,
// and the chain that grew from it. Findings and failures of a retired run stay
// binding, and the entry stays in the closure. omitempty keeps closures written
// before the field byte-identical on re-encode.
type ReviewSupersededRun struct {
	Replacement string `json:"replacement"`
	Basis       string `json:"basis"`
	Decision    string `json:"decision,omitempty"`
}
type ReviewGitEdge struct {
	Ancestor   string `json:"ancestor"`
	Descendant string `json:"descendant"`
}
type ReviewGitEvidence struct {
	Mechanical    []ReviewMechanicalGit `json:"mechanical,omitempty"`
	NotApplicable string                `json:"not_applicable,omitempty"`
	CWD           string                `json:"cwd"`
	Head          string                `json:"head"`
	VerifiedAt    string                `json:"verified_at"`
	Edges         []ReviewGitEdge       `json:"edges"`
	// NoDelivery marks the closure of a batch with no delivery commit, and
	// ObservedHead is the HEAD of the repository the client closed from: Head stays
	// the batch target, which needs to be only an ancestor of that HEAD. omitempty
	// keeps closures written before the fields byte-identical on re-encode.
	NoDelivery   bool   `json:"no_delivery,omitempty"`
	ObservedHead string `json:"observed_head,omitempty"`
}
type ReviewClosure struct {
	Schema       int                `json:"schema"`
	PlanID       string             `json:"plan_id"`
	BatchID      string             `json:"batch_id"`
	TargetCommit string             `json:"target_commit"`
	Request      ReviewCloseRequest `json:"request"`
	Git          ReviewGitEvidence  `json:"git"`
	RoleStatuses map[string]string  `json:"role_statuses"`
	View         ReviewBatchView    `json:"view"`
	ClosedAt     string             `json:"closed_at"`
}

func ReviewViewDigest(v ReviewBatchView) string { return ReviewDigest([]byte(reviewJSON(v))) }
func batchRuns(tx *Transaction, b ReviewBatch) ([]ReviewRun, error) {
	index := tx.reviewRuns()
	if errors.Is(index.err, os.ErrNotExist) {
		return nil, nil
	}
	if index.err != nil {
		return nil, index.err
	}
	var result []ReviewRun
	for i := range index.entries {
		entry := &index.entries[i]
		if !entry.valid {
			return nil, reviewError("invalid run entry")
		}
		entry.load(tx)
		if entry.err != nil {
			return nil, entry.err
		}
		if !entry.exists || entry.run.RunID != entry.name {
			return nil, reviewError("invalid run identity")
		}
		if entry.run.BatchID == b.BatchID {
			// Callers own their returned runs, including maps, slices and pointers.
			var run ReviewRun
			if err := decodeReviewDocument(reviewRunName(entry.name), entry.data, &run); err != nil {
				return nil, err
			}
			result = append(result, run)
		}
	}
	slices.SortFunc(result, func(a, b ReviewRun) int { return strings.Compare(a.RunID, b.RunID) })
	return result, nil
}

// aggregateReviewBatch builds the view of b from its originals. The plan kernel
// accepts the view only when every run's publication verifies, every finding
// lineage holds, and every disposition ledger reads; the first that failed names
// the refusal. The view reads no plan state, so the batch is projected alone.
func aggregateReviewBatch(tx *Transaction, b ReviewBatch) (ReviewBatchView, error) {
	// Exclude delivery_stats from the view so protocol 5-7 clients that ignore
	// unknown fields still compute the same view_hash as a protocol 8 server.
	b.DeliveryStats = nil
	view := ReviewBatchView{Schema: 1, Batch: b, Runs: []ReviewRunView{}}
	runs, err := batchRuns(tx, b)
	if err != nil {
		return view, err
	}
	f := reviewplan.Aggregate{Published: true, Lineage: true, Ledger: true}
	refusal := func() error {
		for _, run := range runs {
			if reviewRunAbandoned(run) {
				view.AbandonedRuns = append(view.AbandonedRuns, ReviewAbandonedRun{RunID: run.RunID, Decision: run.Abandonment.Decision, Reason: run.Abandonment.Reason})
				continue
			}
			if err := verifyPublishedReview(tx, run); err != nil {
				f.Published, f.Lineage, f.Ledger = false, false, false
				return err
			}
			rv := ReviewRunView{Run: run, Records: []ReviewDisposition{}}
			if run.ExecutionStatus == "ok" {
				findings, err := runFindings(tx, run)
				if errors.Is(err, errInterpretationPending) {
					rv.FindingsStatus = "pending"
					view.Runs = append(view.Runs, rv)
					continue
				}
				if err == nil {
					err = validateFindingLineage(tx, run, findings)
				}
				if err != nil {
					f.Lineage, f.Ledger = false, false
					return err
				}
				ledger, err := readDispositionLedger(tx, run, true)
				if err != nil {
					f.Ledger = false
					return err
				}
				if run.FindingsSchema == FindingsSchemaReceiver {
					rv.FindingsStatus = "ready"
					var interpretation ReviewInterpretation
					exists, err := readReviewJSON(tx, interpretationName(run.RunID), &interpretation)
					if err != nil {
						f.Ledger = false
						return err
					}
					if exists {
						rv.Interpretation = &interpretation
					}
				}
				rv.Findings = &findings
				rv.Assignment = &ledger.Assignment
				rv.Records = ledger.Records
				rv.Withdrawn = withdrawnRecords(ledger)
			}
			view.Runs = append(view.Runs, rv)
		}
		return nil
	}()
	if !batchViewKernel().step(f) {
		return view, firstError(refusal, reviewError("batch view refused"))
	}
	return view, nil
}

func validateFindingLineage(tx *Transaction, run ReviewRun, f ReviewFindings) error {
	previousItems := map[string]bool{}
	if run.PreviousRunID != "" {
		var previous ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(run.PreviousRunID), &previous)
		if err != nil {
			return err
		}
		if !ok {
			return reviewError("missing lineage run")
		}
		if previous.ExecutionStatus == "ok" {
			pf, err := runFindings(tx, previous)
			if err != nil {
				return err
			}
			for _, item := range pf.all() {
				previousItems[item.ID] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, item := range f.all() {
		if item.Lineage == nil {
			if !allowsPlanEvidence(planevidence.NewFinding{PreviouslyReported: previousItems[item.ID]}) {
				return reviewError("reused finding ID requires explicit lineage")
			}
			continue
		}
		if !allowsPlanEvidence(planevidence.LineageIdentity{SameRun: item.Lineage.RunID == run.PreviousRunID, AlreadyUsed: seen[item.Lineage.key()]}) {
			return reviewError("finding lineage must reference unique immediate predecessor item")
		}
		seen[item.Lineage.key()] = true
		var previous ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(run.PreviousRunID), &previous)
		if err != nil {
			return err
		}
		if !ok {
			return reviewError("missing lineage run")
		}
		pf, err := runFindings(tx, previous)
		if err != nil {
			return err
		}
		found := false
		for _, p := range pf.all() {
			if p.ID == item.Lineage.FindingID {
				found = true
			}
		}
		if !found {
			return reviewError("lineage item not in predecessor")
		}
	}
	return nil
}
func ReadReviewBatchView(root, id string) (v ReviewBatchView, err error) {
	b, err := ReadReviewBatch(root, id)
	if err != nil {
		return v, err
	}
	err = WithTransaction(root, reviewScope(b.TaskIDs, true), func(tx *Transaction) error {
		ok, e := readReviewJSON(tx, reviewBatchName(id), &b)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing batch")
		}
		v, e = aggregateReviewBatch(tx, b)
		return e
	})
	return
}
func PublishReviewDispositionWithTransaction(root, id string, extensions ...TransactionExtension) (v ReviewBatchView, err error) {
	b, err := ReadReviewBatch(root, id)
	if err != nil {
		return v, err
	}
	err = WithTransaction(root, reviewScope(b.TaskIDs, false), func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(v) }()
		ok, e := readReviewJSON(tx, reviewBatchName(id), &b)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing batch")
		}
		v, e = aggregateReviewBatch(tx, b)
		if e != nil {
			return e
		}
		targets, e := reviewCopyTargets(tx, b.TaskIDs)
		if e != nil {
			return e
		}
		for _, task := range targets {
			if e = tx.Put(task, "reviews/batches/"+id+"/disposition.json", reviewJSON(v)); e != nil {
				return e
			}
		}
		return tx.PutGroup(reviewControlGroup, "dispositions/"+id+".json", reviewJSON(v))
	}, extensions...)
	return
}

func allowsReviewConclusion(event reviewconclusion.Event) bool {
	_, ok := reviewconclusion.Step(reviewconclusion.State{}, event, reviewconclusion.Params{})
	return ok
}

// supersededReplacement admits a successful run outside the conclusion chain
// as a parallel duplicate: a chain run with the same commit and reviewer shares
// its predecessor, or its predecessor is itself superseded and it matches the
// conclusion's commit and reviewer. Anything else needs a user decision
// reference, and then only a root run or a run on a retired chain qualifies:
// without one, a full re-run could bypass the incremental fix round or switch
// reviewers mid-batch.
func supersededReplacement(runs map[string]ReviewRunView, chain map[string]bool, conclusion, run ReviewRun, superseded map[string]ReviewSupersededRun) (string, error) {
	s, ok := superseded[run.RunID]
	if !ok {
		return "", reviewError("unconnected successful role run: " + t("board.review_unlinked_run_hint", run.RunID, run.Role, conclusion.RunID))
	}
	if strings.TrimSpace(s.Basis) == "" {
		return "", reviewError("superseded_runs basis required: " + run.RunID)
	}
	if s.Decision != "" && strings.TrimSpace(s.Decision) == "" {
		return "", reviewError("superseded_runs decision is blank: " + run.RunID)
	}
	replacement, ok := runs[s.Replacement]
	if !allowsReviewConclusion(reviewconclusion.Replacement{Found: ok, OnChain: chain[s.Replacement], Success: replacement.Run.ExecutionStatus == "ok"}) {
		return "", reviewError("superseded_runs replacement must be a successful run on the conclusion chain of " + conclusion.RunID + ": " + run.RunID)
	}
	facts := reviewconclusion.Supersede{
		Commit: run.Commit == conclusion.Commit, Reviewer: run.Reviewer == conclusion.Reviewer,
		Decision: s.Decision != "", Root: run.PreviousRunID == "",
	}
	previous, listed := superseded[run.PreviousRunID]
	facts.RetiredPrevious, facts.PreviousDecision = listed, previous.Decision != ""
	for id := range chain {
		twin := runs[id].Run
		if allowsReviewConclusion(reviewconclusion.Twin{Commit: twin.Commit == run.Commit,
			Reviewer: twin.Reviewer == run.Reviewer, Previous: twin.PreviousRunID == run.PreviousRunID}) {
			facts.Twin = true
			break
		}
	}
	if allowsReviewConclusion(facts) {
		return replacement.Run.Commit, nil
	}
	return "", reviewError("superseded_runs entry has no parallel twin (same commit, reviewer and predecessor) on the conclusion chain: " + run.RunID + "; " + t("board.review_superseded_decision_hint"))
}
func latestViewRecords(rv ReviewRunView) []ReviewDisposition {
	return latestDispositions(dispositionLedger{Records: rv.Records})
}

// ReviewFixCommitClaim is one latest fixed record that closure binds to Git: the
// record and the edges its fix commit must satisfy. A review layer that finds an
// edge unsatisfied can then name the record instead of only the two commits.
type ReviewFixCommitClaim struct {
	TaskID    string
	RunID     string
	FindingID string
	RecordID  string
	FixCommit string
	// Reviewed is the reviewed commit of the run. A fix commit equal to it is no fix: the fix must follow it.
	Reviewed string
	Edges    []ReviewGitEdge
}

var closureRecordStatuses = map[string]reviewconclusion.Status{
	"confirmed": reviewconclusion.StatusConfirmed, "unverifiable": reviewconclusion.StatusUnverifiable,
	"waived": reviewconclusion.StatusWaived, "fixed": reviewconclusion.StatusFixed,
}

// fixedRecordEdges lists the Git edges one latest fixed record adds to a closure:
// the fix follows the reviewed commit and precedes the batch target. A must-fix
// finding of the conclusion run is a mechanical fix and precedes passed_at; one of
// an earlier run precedes the conclusion run's commit.
func fixedRecordEdges(prior ReviewRunView, d ReviewDisposition, action reviewconclusion.RecordAction, conclusion ReviewRunView, passedAt, target string) []ReviewGitEdge {
	edges := []ReviewGitEdge{{prior.Run.Commit, d.FixCommit}, {d.FixCommit, target}}
	switch action {
	case reviewconclusion.RecordActionMechanicalFix:
		edges = append(edges, ReviewGitEdge{d.FixCommit, passedAt})
	case reviewconclusion.RecordActionPriorFix:
		edges = append(edges, ReviewGitEdge{d.FixCommit, conclusion.Run.Commit})
	}
	return edges
}

// ReviewFixCommitClaims returns the fixed records a closure request binds to Git,
// each with the edges it adds. It covers the same records and edges as
// ReviewClosureEdges and fails with the same errors, with one exception: a fix
// commit equal to the reviewed commit of its run is kept as a claim here, because
// ReviewClosureEdges refuses it as one error and the review layer lists it per record.
func ReviewFixCommitClaims(v ReviewBatchView, r ReviewCloseRequest) ([]ReviewFixCommitClaim, error) {
	_, _, claims, err := reviewClosureEdges(v, r, true)
	return claims, err
}

// ReviewClosureEdges validates semantic coverage and returns the exact Git claims
// which the review layer must verify. Structural validation makes no Git calls.
func ReviewClosureEdges(v ReviewBatchView, r ReviewCloseRequest) ([]ReviewGitEdge, map[string]string, error) {
	edges, statuses, _, err := reviewClosureEdges(v, r, false)
	return edges, statuses, err
}

// reviewClosureEdges also collects the fixed-record claims. With keepEqualFix, a fix commit equal to
// the reviewed commit stays in the claims instead of failing here, so the claim check lists it.
func reviewClosureEdges(v ReviewBatchView, r ReviewCloseRequest, keepEqualFix bool) ([]ReviewGitEdge, map[string]string, []ReviewFixCommitClaim, error) {
	b := v.Batch
	for _, run := range v.Runs {
		if run.FindingsStatus == "pending" {
			return nil, nil, nil, reviewError("report needs review interpret: " + run.Run.RunID)
		}
	}
	if _, err := ReviewMechanicalClaims(v, r); err != nil {
		return nil, nil, nil, err
	}
	if err := closeRequestRefusal(v, r); err != nil {
		return nil, nil, nil, err
	}
	if err := validateRequirements(b.Requirements); err != nil {
		return nil, nil, nil, err
	}
	statuses := map[string]string{}
	runs := map[string]ReviewRunView{}
	referenced := map[string]bool{}
	for _, rv := range v.Runs {
		runs[rv.Run.RunID] = rv
		if rv.Run.PreviousRunID != "" {
			referenced[rv.Run.PreviousRunID] = true
		}
	}
	var edges []ReviewGitEdge
	var claims []ReviewFixCommitClaim
	add := func(a, d string) { edges = append(edges, ReviewGitEdge{a, d}) }
	if noGitReviewBatch(b.Base, b.TargetCommit, b.Requirements) {
		if len(v.Runs) > 0 {
			return nil, nil, nil, reviewError("non-Git N/A batch cannot contain reviewer runs")
		}
	} else {
		add(b.Base, b.TargetCommit)
	}
	required := 0
	superseded := map[string]bool{}
	for _, role := range reviewRequirementRoles(b.Requirements) {
		if b.Requirements[role] != "required" {
			statuses[role] = b.Requirements[role]
			if _, ok := r.Roles[role]; ok {
				return nil, nil, nil, reviewError("N/A role conclusion")
			}
			continue
		}
		required++
		c, ok := r.Roles[role]
		rv, found := runs[c.RunID]
		if !allowsReviewConclusion(reviewconclusion.RoleCandidate{Supplied: ok, Found: found, Role: rv.Run.Role == role, Success: rv.Run.ExecutionStatus == "ok", Basis: strings.TrimSpace(c.Basis) != ""}) {
			return nil, nil, nil, reviewError("required successful role conclusion: " + role)
		}
		if !validCommit(c.PassedAt) {
			return nil, nil, nil, reviewError("role " + role + " passed_at must be a 40 or 64 character lowercase hex commit, not a timestamp")
		}
		if !allowsReviewConclusion(reviewconclusion.Tip{Referenced: referenced[c.RunID]}) {
			return nil, nil, nil, reviewError("old role conclusion selected")
		}
		chain := map[string]bool{}
		current := rv.Run
		for {
			if chain[current.RunID] {
				return nil, nil, nil, reviewError("role cycle")
			}
			chain[current.RunID] = true
			if current.PreviousRunID == "" {
				break
			}
			next, ok := runs[current.PreviousRunID]
			if !ok {
				return nil, nil, nil, reviewError("missing role predecessor")
			}
			current = next.Run
		}
		for _, other := range v.Runs {
			if other.Run.Role != role {
				continue
			}
			if other.Run.ExecutionStatus == "ok" && !chain[other.Run.RunID] {
				replacement, e := supersededReplacement(runs, chain, rv.Run, other.Run, r.SupersededRuns)
				if e != nil {
					return nil, nil, nil, e
				}
				superseded[other.Run.RunID] = true
				add(other.Run.Commit, replacement)
				continue
			}
			if other.Run.ExecutionStatus != "ok" {
				replacement, ok := runs[r.ResolvedFailures[other.Run.RunID]]
				if !allowsReviewConclusion(reviewconclusion.Replacement{Found: ok, OnChain: chain[replacement.Run.RunID], Success: replacement.Run.ExecutionStatus == "ok"}) {
					return nil, nil, nil, reviewError("failed run requires explicit successful replacement")
				}
				add(other.Run.Commit, replacement.Run.Commit)
			}
		}
		statuses[role] = "PASS"
		add(rv.Run.Commit, c.PassedAt)
		add(c.PassedAt, b.TargetCommit)
		mechanicalFix := false
		for _, prior := range v.Runs {
			if prior.Run.Role != role || prior.Run.ExecutionStatus != "ok" {
				continue
			}
			if prior.Findings == nil || prior.Assignment == nil {
				return nil, nil, nil, reviewError("missing parsed findings and assignment")
			}
			items := map[string]ReviewFinding{}
			for _, f := range prior.Findings.all() {
				items[f.ID] = f
			}
			for _, d := range latestViewRecords(prior) {
				item := items[d.FindingID]
				record, _ := reviewconclusion.Step(reviewconclusion.State{}, reviewconclusion.ClassifyRecord{
					Status: closureRecordStatuses[d.Status], EqualFix: d.FixCommit == prior.Run.Commit,
					KeepEqual: keepEqualFix, MustFix: mustFix(item.Tier), Conclusion: prior.Run.RunID == c.RunID,
					Mechanical: d.Mechanical != "",
				}, reviewconclusion.Params{})
				switch record.Action {
				case reviewconclusion.RecordActionUnresolved:
					return nil, nil, nil, reviewError("unresolved must-fix: " + d.RunID + "/" + d.FindingID)
				case reviewconclusion.RecordActionWaiver:
					statuses[role] = d.Waiver.Policy
					continue
				case reviewconclusion.RecordActionIgnore:
					continue
				case reviewconclusion.RecordActionEqualFix:
					return nil, nil, nil, reviewError("fix must follow reviewed commit")
				case reviewconclusion.RecordActionNeedsReview:
					return nil, nil, nil, reviewError("same-run must-fix " + d.FindingID + " needs disposition.mechanical or a new review run")
				case reviewconclusion.RecordActionMechanicalFix:
					mechanicalFix = true
				}
				recordEdges := fixedRecordEdges(prior, d, record.Action, rv, c.PassedAt, b.TargetCommit)
				edges = append(edges, recordEdges...)
				claims = append(claims, ReviewFixCommitClaim{TaskID: d.TaskID, RunID: d.RunID, FindingID: d.FindingID, RecordID: d.RecordID, FixCommit: d.FixCommit, Reviewed: prior.Run.Commit, Edges: recordEdges})
			}
		}
		if !allowsReviewConclusion(reviewconclusion.PassTarget{Equal: c.PassedAt == rv.Run.Commit, Mechanical: mechanicalFix}) {
			return nil, nil, nil, reviewError("PASSED_AT advance requires mechanical fixes")
		}
	}
	if len(r.Roles) != required {
		return nil, nil, nil, reviewError("unexpected role conclusions")
	}
	for id := range r.SupersededRuns {
		if !superseded[id] {
			return nil, nil, nil, reviewError("superseded_runs entry is not a successful run outside its role's conclusion chain: " + id)
		}
	}
	for id, replacement := range r.ResolvedFailures {
		rv, ok := runs[id]
		if !ok || rv.Run.ExecutionStatus == "ok" || replacement == "" {
			return nil, nil, nil, reviewError("invalid failure resolution")
		}
	}
	for _, op := range r.Opinions {
		if strings.TrimSpace(op.Author) == "" || strings.TrimSpace(op.Basis) == "" {
			return nil, nil, nil, reviewError("opinion author and basis required")
		}
		if op.Finding != nil {
			rv, ok := runs[op.Finding.RunID]
			found := false
			if ok && rv.Findings != nil {
				for _, f := range rv.Findings.all() {
					if f.ID == op.Finding.FindingID {
						found = true
					}
				}
			}
			if !found {
				return nil, nil, nil, reviewError("opinion finding reference")
			}
		}
	}
	slices.SortFunc(edges, func(a, b ReviewGitEdge) int {
		return strings.Compare(a.Ancestor+"/"+a.Descendant, b.Ancestor+"/"+b.Descendant)
	})
	edges = slices.Compact(edges)
	for _, edge := range edges {
		if !validCommit(edge.Ancestor) || !validCommit(edge.Descendant) {
			return nil, nil, nil, reviewError("full commit required")
		}
	}
	return edges, statuses, claims, nil
}
func CloseReviewBatchWithTransaction(root string, r ReviewCloseRequest, evidence ReviewGitEvidence, extensions ...TransactionExtension) (c ReviewClosure, err error) {
	b, err := ReadReviewBatch(root, r.BatchID)
	if err != nil {
		return c, err
	}
	var plan ReviewPlan
	err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error { var e error; plan, e = batchPlan(tx, b); return e })
	if err != nil {
		return c, err
	}
	err = WithTransaction(root, reviewLedgerScope(plan.TaskIDs, false), func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(c) }()
		ok, e := readReviewJSON(tx, reviewBatchName(r.BatchID), &b)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing batch")
		}
		p, e := batchPlan(tx, b)
		if e != nil {
			return e
		}
		at := slices.IndexFunc(p.Batches, func(pb ReviewPlanBatch) bool { return pb.BatchID == b.BatchID })
		pk, e := projectPlan(tx, p, kernelBound(p))
		if e != nil {
			return e
		}
		f := reviewplan.Close{At: uint64(at)}
		var refusal error
		hold := func(fact *bool, err error) {
			if refusal == nil {
				*fact, refusal = err == nil, err
			}
		}
		hold(&f.Bound, verifyPlanCopies(tx, p))
		if refusal == nil {
			hold(&f.PreviousClosed, validatePreviousClosure(tx, p, b))
		}
		var v ReviewBatchView
		if refusal == nil {
			// The view is its own kernel event; a refused view refuses the close.
			if v, e = aggregateReviewBatch(tx, b); e != nil {
				return e
			}
			f.Revision = r.BatchID == b.BatchID && r.ExpectedRevision == b.Revision
			f.ViewHash = r.ViewHash == ReviewViewDigest(v)
		}
		var edges []ReviewGitEdge
		var statuses map[string]string
		if refusal == nil {
			edges, statuses, e = ReviewClosureEdges(v, r)
			hold(&f.Conclusions, e)
		}
		if refusal == nil {
			hold(&f.Git, closeGitEvidence(v, b, p, r, evidence, edges))
		}
		existing := false
		if refusal == nil {
			if existing, e = readReviewJSON(tx, closureName(b.BatchID), &c); e != nil {
				return e
			}
		}
		if existing {
			if !reflect.DeepEqual(c.Request, r) {
				return reviewError("immutable closure")
			}
			return verifyClosureCopies(tx, c)
		}
		if refusal == nil {
			hold(&f.Current, requireCurrentConclusions(tx, b, r))
		}
		if !pk.step(f) {
			return firstError(refusal, closeRefusal(p.PlanID, b.BatchID, f.At, f, pk.state))
		}
		c = ReviewClosure{Schema: 1, PlanID: p.PlanID, BatchID: b.BatchID, TargetCommit: b.TargetCommit, Request: r, Git: evidence, RoleStatuses: statuses, View: v, ClosedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		if e = closeMemberKernels(tx, p, at, c); e != nil {
			return e
		}
		targets, e := reviewCopyTargets(tx, b.TaskIDs)
		if e != nil {
			return e
		}
		for _, id := range targets {
			if e = tx.Put(id, "reviews/batches/"+b.BatchID+"/disposition.json", reviewJSON(v)); e != nil {
				return e
			}
			if e = tx.Put(id, "reviews/batches/"+b.BatchID+"/closed.json", reviewJSON(c)); e != nil {
				return e
			}
		}
		if e = tx.PutGroup(reviewControlGroup, "dispositions/"+b.BatchID+".json", reviewJSON(v)); e != nil {
			return e
		}
		return tx.PutGroup(reviewControlGroup, closureName(b.BatchID), reviewJSON(c))
	}, extensions...)
	return
}

// closeGitEvidence checks the Git evidence of a close: the N/A binding, the
// no-delivery marker, the mechanical fixes, the checkout, head and edges, and
// the verification time.
func closeGitEvidence(v ReviewBatchView, b ReviewBatch, p ReviewPlan, r ReviewCloseRequest, evidence ReviewGitEvidence, edges []ReviewGitEdge) error {
	if noGitReviewBatch(b.Base, b.TargetCommit, b.Requirements) != (strings.TrimSpace(evidence.NotApplicable) != "") {
		return reviewError("Git N/A evidence binding")
	}
	if err := verifyNoDeliveryEvidence(b, evidence); err != nil {
		return err
	}
	if err := verifyMechanicalEvidence(v, r, evidence); err != nil {
		return err
	}
	if !SameReviewCWD(evidence.CWD, p.CWD) || evidence.Head != b.TargetCommit || !reflect.DeepEqual(edges, evidence.Edges) {
		return reviewError("Git evidence binding")
	}
	if _, err := time.Parse(time.RFC3339Nano, evidence.VerifiedAt); err != nil {
		return reviewError("Git verification timestamp")
	}
	return nil
}

// coveringRoles lists the required roles of batch b whose conclusion run in
// closure c covers the current cycle of member id (`runCoversCycle`).
func coveringRoles(tx *Transaction, b ReviewPlanBatch, c ReviewClosure, id string) (reviewobligation.RoleSet, error) {
	var set reviewobligation.RoleSet
	for role, requirement := range b.Requirements {
		if requirement != "required" {
			continue
		}
		run := c.Request.Roles[role].RunID
		at := slices.IndexFunc(c.View.Runs, func(rv ReviewRunView) bool { return rv.Run.RunID == run })
		if at < 0 {
			continue
		}
		covers, err := runCoversCycle(tx, c.View.Runs[at].Run, id)
		if err != nil {
			return 0, err
		}
		if !covers {
			continue
		}
		r, err := kernelRole(role)
		if err != nil {
			return 0, err
		}
		set = set.With(r)
	}
	return set, nil
}

// closeMemberKernels runs the close of the batch at position at through the
// kernel of every member that stayed in the plan, with the roles whose
// conclusion run reviewed the member's current cycle.
func closeMemberKernels(tx *Transaction, p ReviewPlan, at int, c ReviewClosure) error {
	for _, id := range p.TaskIDs {
		excluded, err := memberExcluded(tx, id)
		if err != nil {
			return err
		}
		if excluded {
			continue
		}
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		k, err := loadMemberKernel(tx, p, true, id, kernelBound(p))
		if err != nil {
			return err
		}
		current, err := currentRoles(p.Batches[at], c, true, id, planCycle(s))
		if err != nil {
			return err
		}
		covered, err := coveringRoles(tx, p.Batches[at], c, id)
		if err != nil {
			return err
		}
		if !k.step(reviewobligation.Close{At: uint64(at), Current: current, Covered: covered}) {
			return errKernelState(id)
		}
	}
	return nil
}

// verifyNoDeliveryEvidence binds the no-delivery marker to a batch with no
// delivery commit, so a client cannot claim the relaxed closure for a batch that
// carries one. A closure without the marker is valid for every batch, so
// closures written before the marker keep their meaning.
func verifyNoDeliveryEvidence(b ReviewBatch, g ReviewGitEvidence) error {
	if !g.NoDelivery {
		if g.ObservedHead != "" {
			return reviewError(t("board.review_no_delivery_marker"))
		}
		return nil
	}
	if !ReviewNoDelivery(ReviewPlanBatch{Base: b.Base, TargetCommit: b.TargetCommit, Requirements: b.Requirements}) {
		return reviewError(t("board.review_no_delivery_batch", b.BatchID))
	}
	if !validCommit(g.ObservedHead) {
		return reviewError(t("board.review_no_delivery_marker"))
	}
	return nil
}

func verifyClosureCopies(tx *Transaction, c ReviewClosure) error {
	// A member that left after the closure keeps its copies, and one that left
	// before it never took them. Neither is damage.
	targets, err := reviewCopyTargets(tx, c.View.Batch.TaskIDs)
	if err != nil {
		return err
	}
	closure, disposition := reviewJSON(c), reviewJSON(c.View)
	for _, id := range targets {
		text, err := tx.Read(id, "reviews/batches/"+c.BatchID+"/closed.json")
		if err != nil {
			return err
		}
		if text != closure {
			return reviewError("partial or conflicting closure publication")
		}
		text, err = tx.Read(id, "reviews/batches/"+c.BatchID+"/disposition.json")
		if err != nil {
			return err
		}
		if text != disposition {
			return reviewError("disposition publication mismatch")
		}
	}
	return nil
}

func verifyClosureIntegrity(tx *Transaction, c ReviewClosure) error {
	var b ReviewBatch
	ok, err := readReviewJSON(tx, reviewBatchName(c.BatchID), &b)
	if err != nil {
		return err
	}
	if !ok || c.Schema != 1 || c.TargetCommit != b.TargetCommit || c.PlanID != b.PlanID || c.Git.Head != b.TargetCommit {
		return reviewError("closed batch target mismatch")
	}
	p, err := batchPlan(tx, b)
	if err != nil {
		return err
	}
	if noGitReviewBatch(b.Base, b.TargetCommit, b.Requirements) != (strings.TrimSpace(c.Git.NotApplicable) != "") {
		return reviewError("Git N/A evidence binding")
	}
	if err = verifyNoDeliveryEvidence(b, c.Git); err != nil {
		return err
	}
	if !SameReviewCWD(c.Git.CWD, p.CWD) {
		return reviewError("closed Git CWD mismatch")
	}
	v, err := aggregateReviewBatch(tx, b)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(v, c.View) {
		return reviewError("closed view mismatch")
	}
	edges, statuses, err := ReviewClosureEdges(v, c.Request)
	if err != nil {
		return err
	}
	if err = verifyMechanicalEvidence(v, c.Request, c.Git); err != nil {
		return err
	}
	if !reflect.DeepEqual(edges, c.Git.Edges) || !reflect.DeepEqual(statuses, c.RoleStatuses) {
		return reviewError("closed evidence mismatch")
	}
	if _, err = time.Parse(time.RFC3339Nano, c.Git.VerifiedAt); err != nil {
		return reviewError("closed Git timestamp")
	}
	if _, err = time.Parse(time.RFC3339Nano, c.ClosedAt); err != nil {
		return reviewError("closed timestamp")
	}
	return verifyClosureCopies(tx, c)
}
