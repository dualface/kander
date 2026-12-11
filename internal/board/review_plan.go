package board

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
	"github.com/dualface/kander/v2/internal/workflow"
)

type ReviewPlanBatch struct {
	BatchID         string            `json:"batch_id"`
	PreviousBatchID string            `json:"previous_batch_id,omitempty"`
	TaskIDs         []string          `json:"task_ids"`
	Base            string            `json:"base"`
	TargetCommit    string            `json:"target_commit"`
	Requirements    map[string]string `json:"requirements"`
	// RequirementDecisions names, per role, the decision record of a batch
	// member that justifies marking N/A a role the project policy requires.
	// The server checks it when the plan creates the batch.
	RequirementDecisions map[string]string `json:"requirement_decisions,omitempty"`
	// DeliveryStats is the client-measured delivery size for this batch. The
	// server validates its shape and stores it only on the batch record, never
	// on the plan record.
	DeliveryStats *ReviewDeliveryStats `json:"delivery_stats,omitempty"`
}

// ReviewPlan freezes the execution cycle and every intended batch before closure.
// Each requirement is required or N/A with its reason and applicable rule basis.
type ReviewPlan struct {
	Revision       uint64            `json:"revision"`
	Sealed         bool              `json:"sealed"`
	Schema         int               `json:"schema"`
	PlanID         string            `json:"plan_id"`
	Author         string            `json:"author"`
	Basis          string            `json:"basis"`
	CWD            string            `json:"cwd"`
	ReportLanguage string            `json:"report_language"`
	TaskIDs        []string          `json:"task_ids"`
	Cycles         map[string]string `json:"cycles"`
	Batches        []ReviewPlanBatch `json:"batches"`
	// CycleBatchFrom maps a rebound member to the position of the first batch that
	// can review its new cycle. That cycle needs a batch from there on.
	CycleBatchFrom map[string]int `json:"cycle_batch_from,omitempty"`
	// DropObligations keeps the review a drop of required batches still owes.
	// omitempty keeps plans without one byte-identical on re-encode.
	DropObligations []ReviewDropObligation `json:"drop_obligations,omitempty"`
	// DroppedRoles maps a member to the roles dropped batches required of it. Unlike
	// an obligation it stays after a decision or a release: a later reset voids the
	// review evidence, so it owes these roles again. omitempty keeps plans without
	// one byte-identical on re-encode.
	DroppedRoles map[string][]string `json:"dropped_roles,omitempty"`
	// ResolvedBatches accepts unplanned batches; see ResolveReviewBatch. omitempty
	// keeps plans without one byte-identical on re-encode.
	ResolvedBatches []ReviewBatchResolution `json:"resolved_batches,omitempty"`
	RecordedAt      string                  `json:"recorded_at"`
	// PolicyRevision is the project policy revision of the request that
	// creates the plan; the client fills it in. It is checked and never
	// stored, so the plan record does not change with the policy.
	PolicyRevision uint64 `json:"policy_revision,omitzero"`
}

func planName(id string) string     { return "plans/" + id + ".json" }
func taskPlanName(id string) string { return "task-plans/" + id + ".json" }
func closureName(id string) string  { return "closures/" + id + ".json" }
func validateRequirements(r map[string]string) error {
	roles := reviewRequirementRoles(r)
	if roles == nil {
		return reviewError("requirements must contain PMQA and Security, or the historical four-role or six-role sets")
	}
	for _, role := range roles {
		value, ok := r[role]
		if !ok {
			return reviewError("requirements must contain PMQA and Security, or the historical four-role or six-role sets")
		}
		if value != "required" && (!strings.HasPrefix(value, "N/A: ") || strings.TrimSpace(strings.TrimPrefix(value, "N/A: ")) == "") {
			return reviewError("requirement reason and rule basis: " + role)
		}
	}
	return nil
}

func validateNewRequirements(r map[string]string) error {
	if err := validateRequirements(r); err != nil {
		return err
	}
	if len(r) != 2 {
		return reviewError("new requirements must contain PMQA and Security")
	}
	return nil
}

// Keep the historical four-role and six-role orders so old closure hashes remain stable.
func reviewRequirementRoles(requirements map[string]string) []string {
	switch len(requirements) {
	case 2:
		return []string{"PMQA", "Security"}
	case 4:
		return []string{"PM", "QA", "CSA", "Hacker"}
	case 6:
		return []string{"PM", "QA", "CSA", "Hacker", "PMQA", "Security"}
	default:
		return nil
	}
}

func planCycle(s Snapshot) string {
	identity := s.Entry.TaskID + "\n" + MetadataFrom(s.Text, FieldStartedAt)
	if claim := claimIdentity(s.Text); claim != "" {
		identity += "\n" + claim
	}
	return ReviewDigest([]byte(identity))
}
func CreateReviewPlan(root string, p ReviewPlan) error {
	return createReviewPlan(root, p, true, nil)
}

// CreateHistoricalReviewPlan records a plan using the read-compatible 2/4/6-key
// requirement shapes. Production `kander review plan` uses CreateReviewPlan.
func CreateHistoricalReviewPlan(root string, p ReviewPlan) error {
	return createReviewPlan(root, p, false, nil)
}

// createReviewPlan records p; attest is recorded on each batch the plan
// creates.
func createReviewPlan(root string, p ReviewPlan, restrictNewShape bool, attest BatchAttestations, extensions ...TransactionExtension) error {
	// p.Batches shares its array with the caller, which may still digest the
	// request it sent (the service receipt does); the member sort below writes
	// into the batches, so it works on a copy.
	p.Batches = slices.Clone(p.Batches)
	p.PolicyRevision = 0
	if p.Schema != 1 || !ValidReviewID(p.PlanID) || strings.TrimSpace(p.Author) == "" || strings.TrimSpace(p.Basis) == "" || p.CWD == "" || len(p.Batches) == 0 {
		return reviewError("review plan identity/provenance")
	}
	ids, err := normalizedReviewTasks(p.TaskIDs)
	if err != nil {
		return err
	}
	p.TaskIDs = ids
	return WithTransaction(root, reviewScope(ids, false), func(tx *Transaction) error {
		language, err := reviewCards(tx, ids, p.ReportLanguage, "")
		if err != nil {
			return err
		}
		p.ReportLanguage = language
		p.Cycles = map[string]string{}
		p.CycleBatchFrom = nil
		p.DropObligations = nil
		p.DroppedRoles = nil
		p.ResolvedBatches = nil
		for _, id := range ids {
			s, err := tx.Snapshot(id)
			if err != nil {
				return err
			}
			p.Cycles[id] = planCycle(s)
		}
		seen, covered := map[string]bool{}, map[string]bool{}
		deliveryStats := map[string]ReviewDeliveryStats{}
		rangeBase := p.Batches[0].Base
		for i, b := range p.Batches {
			if !allowsPlanEvidence(planevidence.NewBatch{
				ValidID:   ValidReviewID(b.BatchID),
				Duplicate: seen[b.BatchID],
				Targets:   validReviewTargets(b.Base, b.TargetCommit, b.Requirements),
			}) {
				return reviewError("plan batch identity/version")
			}
			seen[b.BatchID] = true
			if !allowsPlanEvidence(planevidence.PlanPredecessor{
				First: i == 0, Empty: b.PreviousBatchID == "", SamePrevious: i > 0 && b.PreviousBatchID == p.Batches[i-1].BatchID,
			}) {
				return reviewError("explicit previous batch chain required")
			}
			members, err := normalizedReviewTasks(b.TaskIDs)
			if err != nil {
				return err
			}
			p.Batches[i].TaskIDs = members
			for _, id := range members {
				if !containsID(ids, id) {
					return reviewError("foreign plan member")
				}
				covered[id] = true
			}
			if err = validateRequirements(b.Requirements); err != nil {
				return err
			}
			if b.DeliveryStats != nil {
				if err = validateDeliveryStats(*b.DeliveryStats, rangeBase, b); err != nil {
					return err
				}
				deliveryStats[b.BatchID] = *b.DeliveryStats
				p.Batches[i].DeliveryStats = nil
			}
		}
		coversAll := len(covered) == len(ids)
		var refusal error
		if !allowsPlanEvidence(planevidence.CoveredAtCreation{Sealed: p.Sealed, Covered: coversAll}) {
			refusal = reviewError("plan must cover every member")
		}
		var old ReviewPlan
		exists, err := readReviewJSON(tx, planName(p.PlanID), &old)
		if err != nil {
			return err
		}
		if exists {
			if refusal != nil {
				return refusal
			}
			p.RecordedAt = old.RecordedAt
			p.Revision = old.Revision
			p.CycleBatchFrom = old.CycleBatchFrom
			p.DropObligations = old.DropObligations
			p.DroppedRoles = old.DroppedRoles
			p.ResolvedBatches = old.ResolvedBatches
			if !reflect.DeepEqual(old, p) {
				fields, err := differingPlanFields(old, p)
				if err != nil {
					return err
				}
				return planIDConflict("immutable review plan conflict", t("board.review_plan_conflict", p.PlanID, strings.Join(old.TaskIDs, ", "), strings.Join(fields, ", ")))
			}
			return verifyPlanCopies(tx, p)
		}
		if refusal == nil {
			for _, b := range p.Batches {
				if restrictNewShape {
					if err = validateNewRequirements(b.Requirements); err != nil {
						return err
					}
				}
			}
		}
		chain := true
		if refusal == nil {
			for i, b := range p.Batches[1:] {
				if previous := p.Batches[i]; b.Base != previous.TargetCommit {
					chain, refusal = false, reviewError(t("board.review_plan_chain_gap", b.BatchID, b.Base, previous.BatchID, previous.TargetCommit))
					break
				}
			}
		}
		noUnplannedRuns := true
		if refusal == nil {
			unplannedBatch, _, err := unplannedReviewRun(tx, p, p.TaskIDs, true, false)
			if err != nil {
				return err
			}
			if unplannedBatch != "" {
				noUnplannedRuns, refusal = false, reviewError("unplanned execution batch: "+unplannedBatch)
			}
		}
		membersFree := true
		if refusal == nil {
			for _, id := range ids {
				var pointer struct {
					PlanID string `json:"plan_id"`
				}
				planned, err := readReviewJSON(tx, taskPlanName(id), &pointer)
				if err != nil {
					return err
				}
				if planned {
					membersFree, refusal = false, reviewError("execution already has a review plan: "+id+" "+t("board.review_plan_member_planned", pointer.PlanID))
					break
				}
			}
		}
		groupFree, groupCovered := true, true
		if refusal == nil && restrictNewShape {
			var group string
			var parallel, unplanned []string
			group, groupFree, groupCovered, parallel, unplanned, err = groupPlanFacts(tx, p)
			if err != nil {
				return err
			}
			if !groupFree {
				refusal = parallelGroupPlanRefusal(group, parallel)
			} else if p.Sealed && !groupCovered {
				refusal = unplannedGroupMembersRefusal(group, unplanned)
			} else if len(unplanned) > 0 {
				// Any review run on an unplanned active sibling outside p.TaskIDs is
				// off-plan for that sibling even if p names the same batch ID.
				unplannedBatch, memberID, _, err := unplannedReviewRunMember(tx, ReviewPlan{}, unplanned, true, false)
				if err != nil {
					return err
				}
				if unplannedBatch != "" {
					noUnplannedRuns = false
					refusal = reviewError(fmt.Sprintf("unplanned execution batch: %s (unplanned group member %s)", unplannedBatch, memberID))
				}
			}
		}
		params := reviewplan.Params{MaxBatch: kernelBound(p)}
		createEv := reviewplan.Create{
			Batches:         uint64(len(p.Batches)),
			Seal:            p.Sealed,
			CoversAll:       coversAll,
			Chain:           chain,
			NoUnplannedRuns: noUnplannedRuns,
			MembersFree:     membersFree,
			GroupFree:       groupFree,
			GroupCovered:    groupCovered,
		}
		if _, ok := reviewplan.Step(reviewplan.Initial(params), createEv, params); !ok {
			return firstError(refusal, createRefusal(p.PlanID, createEv))
		}
		p.Revision = 1
		p.RecordedAt = time.Now().UTC().Format(time.RFC3339Nano)
		for _, b := range p.Batches {
			var existing ReviewBatch
			exists, err := readReviewJSON(tx, reviewBatchName(b.BatchID), &existing)
			if err != nil {
				return err
			}
			if fields := differingBatchFields(existing, b, p.ReportLanguage); exists && len(fields) > 0 {
				return planIDConflict("existing batch/plan mismatch", t("board.review_plan_batch_mismatch", b.BatchID, batchHolder(existing), strings.Join(fields, ", ")))
			}
			if !exists {
				existing = ReviewBatch{Schema: 1, BatchID: b.BatchID, TaskIDs: b.TaskIDs, Base: b.Base, TargetCommit: b.TargetCommit, Requirements: b.Requirements, ReportLanguage: p.ReportLanguage, Revision: 1}
				if stats, ok := deliveryStats[b.BatchID]; ok {
					existing.DeliveryStats = &stats
				}
				attest.attest(&existing)
			}
			if existing.PlanID != "" {
				return planIDConflict("batch already planned", t("board.review_plan_batch_planned", b.BatchID, existing.PlanID, strings.Join(existing.TaskIDs, ", ")))
			}
			existing.PlanID = p.PlanID
			existing.PreviousBatchID = b.PreviousBatchID
			if err = tx.PutGroup(reviewControlGroup, reviewBatchName(b.BatchID), reviewJSON(existing)); err != nil {
				return err
			}
		}
		for _, id := range ids {
			if err = tx.PutGroup(reviewControlGroup, "tracked-cycles/"+id+".json", reviewJSON(map[string]string{"cycle": p.Cycles[id]})); err != nil {
				return err
			}
			if err = tx.PutGroup(reviewControlGroup, taskPlanName(id), reviewJSON(map[string]string{"plan_id": p.PlanID})); err != nil {
				return err
			}
			if err = tx.Put(id, "reviews/plan.json", reviewJSON(p)); err != nil {
				return err
			}
		}
		return tx.PutGroup(reviewControlGroup, planName(p.PlanID), reviewJSON(p))
	}, extensions...)
}

// planIDConflict refuses a plan whose batch or plan ID an earlier record holds.
// The prefix stays the English text of the refusal; the detail names only IDs and
// field names, never a requirement value, an author, a basis, or a path.
func planIDConflict(prefix, detail string) error {
	return reviewError(prefix + ": " + detail + " " + t("board.review_plan_id_hint"))
}

// batchHolder says what holds a batch ID: a plan, or a review run outside any plan.
func batchHolder(b ReviewBatch) string {
	members := strings.Join(b.TaskIDs, ", ")
	if b.PlanID == "" {
		return t("board.review_plan_holder_run", members)
	}
	return t("board.review_plan_holder_plan", b.PlanID, members)
}

// differingBatchFields names, in a fixed order, the binding fields of the stored
// batch that the new plan batch does not repeat.
func differingBatchFields(existing ReviewBatch, b ReviewPlanBatch, reportLanguage string) []string {
	var fields []string
	for _, f := range []struct {
		name string
		same bool
	}{
		{"base", existing.Base == b.Base},
		{"target_commit", existing.TargetCommit == b.TargetCommit},
		{"task_ids", reflect.DeepEqual(existing.TaskIDs, b.TaskIDs)},
		{"requirements", reflect.DeepEqual(existing.Requirements, b.Requirements)},
		{"report_language", existing.ReportLanguage == reportLanguage},
	} {
		if !f.same {
			fields = append(fields, f.name)
		}
	}
	return fields
}

// differingPlanFields names the top-level keys of the stored plan record whose
// value differs from the new plan, in sorted order.
func differingPlanFields(old, p ReviewPlan) ([]string, error) {
	oldKeys, err := planRecordKeys(old)
	if err != nil {
		return nil, err
	}
	newKeys, err := planRecordKeys(p)
	if err != nil {
		return nil, err
	}
	var fields []string
	for key, value := range oldKeys {
		if other, ok := newKeys[key]; !ok || string(other) != string(value) {
			fields = append(fields, key)
		}
	}
	for key := range newKeys {
		if _, ok := oldKeys[key]; !ok {
			fields = append(fields, key)
		}
	}
	slices.Sort(fields)
	return fields, nil
}

func planRecordKeys(p ReviewPlan) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	var keys map[string]json.RawMessage
	if err = json.Unmarshal(raw, &keys); err != nil {
		return nil, err
	}
	return keys, nil
}

// The same plan ID may be allocated again after cleanup. A well-formed
// replacement has neither the archived card nor an entry for its cycle.
func retiredPlanInstance(p ReviewPlan, found bool, id, planID string) bool {
	_, cycle := p.Cycles[id]
	return workflow.Allows(memberdelivery.RetiredInstance{Found: found,
		Valid:  p.Schema == 1 && p.PlanID == planID && len(p.TaskIDs) > 0,
		Member: containsID(p.TaskIDs, id), CycleEntry: cycle})
}

func readTaskPlan(tx *Transaction, id string) (p ReviewPlan, exists bool, err error) {
	var pointer struct {
		PlanID string `json:"plan_id"`
	}
	exists, err = readReviewJSON(tx, taskPlanName(id), &pointer)
	if err != nil || !exists {
		return
	}
	if !ValidReviewID(pointer.PlanID) {
		return p, true, reviewError("plan pointer")
	}
	var found bool
	if tx.reviewReads != nil {
		p, found = tx.reviewReads.plans[pointer.PlanID]
	}
	if !found {
		found, err = readReviewJSON(tx, planName(pointer.PlanID), &p)
		if err != nil {
			return p, true, err
		}
	}
	retired := retiredPlanInstance(p, found, id, pointer.PlanID)
	if retired {
		e, ok, err := readMemberExclusion(tx, id)
		if err != nil {
			return p, true, err
		}
		if workflow.Allows(memberdelivery.RetiredPointer{Retired: ok && e.retiredPlan, Matches: pointer.PlanID == e.PlanID, Missing: retired}) {
			// The receipt was durable before cleanup removed the plan.
			// Its task pointer may outlive the removal or reuse of that ID.
			return ReviewPlan{}, false, nil
		}
	}
	if !found || p.Schema != 1 || p.PlanID != pointer.PlanID || !containsID(p.TaskIDs, id) {
		return p, true, reviewError("missing/invalid plan")
	}
	if tx.reviewReads != nil {
		tx.reviewReads.plans[p.PlanID] = p
	}
	return
}
func verifyPlanCopies(tx *Transaction, p ReviewPlan) error {
	return verifyPlanCopiesFor(tx, p, true)
}
func verifyPlanCopiesFor(tx *Transaction, p ReviewPlan, currentCycle bool) error {
	if !allowsPlanEvidence(planevidence.PlanRecord{
		Schema:   p.Schema == 1,
		Identity: ValidReviewID(p.PlanID),
		Batches:  len(p.Batches) != 0,
	}) {
		return reviewError("plan schema")
	}
	expectedCopy := reviewJSON(p)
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
		var tracked struct {
			Cycle string `json:"cycle"`
		}
		ok, e := readReviewJSON(tx, "tracked-cycles/"+id+".json", &tracked)
		if e != nil {
			return e
		}
		if !allowsPlanEvidence(planevidence.TrackedCycle{Found: ok, Matches: tracked.Cycle == p.Cycles[id]}) {
			return reviewError("tracked cycle/plan mismatch: " + id)
		}
		if currentCycle && p.Cycles[id] != planCycle(s) {
			return reviewError("plan execution cycle mismatch")
		}
		// An archived card is final, so plan writes leave its copy behind.
		if allowsPlanEvidence(planevidence.CopyMember{Excluded: excluded, Archived: s.Entry.State == "archived"}) {
			text, err := tx.Read(id, "reviews/plan.json")
			if err != nil {
				return err
			}
			if text != expectedCopy {
				return reviewError("plan copy mismatch: " + id)
			}
		}
		current, exists, err := readTaskPlan(tx, id)
		if err != nil {
			return err
		}
		if !exists || !reflect.DeepEqual(current, p) {
			return reviewError("plan membership pointer")
		}
		l := MetadataFrom(s.Text, FieldLanguage)
		if l != "" && l != p.ReportLanguage {
			return reviewError("plan language mismatch")
		}
	}
	return nil
}

// LookupReviewBatch reads a batch record and reports whether it exists.
func LookupReviewBatch(root, id string) (b ReviewBatch, found bool, err error) {
	if !ValidReviewID(id) {
		return b, false, reviewError("batch_id")
	}
	err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		var e error
		found, e = readReviewJSON(tx, reviewBatchName(id), &b)
		return e
	})
	return b, found, err
}

func ReadReviewBatch(root, id string) (b ReviewBatch, err error) {
	if !ValidReviewID(id) {
		return b, reviewError("batch_id")
	}
	err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		ok, e := readReviewJSON(tx, reviewBatchName(id), &b)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing batch")
		}
		return nil
	})
	return
}
func batchPlan(tx *Transaction, b ReviewBatch) (ReviewPlan, error) {
	var p ReviewPlan
	ok, err := readReviewJSON(tx, planName(b.PlanID), &p)
	if err != nil {
		return p, err
	}
	if !ok || p.PlanID != b.PlanID {
		return p, reviewError("batch review plan required")
	}
	return p, validatePlanBatchCopy(p, b)
}

func validatePlanBatchCopy(p ReviewPlan, b ReviewBatch) error {
	for _, pb := range p.Batches {
		if pb.BatchID == b.BatchID {
			if !allowsPlanEvidence(planevidence.BatchCopy{
				Base:         pb.Base == b.Base,
				Members:      slices.Equal(pb.TaskIDs, b.TaskIDs),
				Requirements: reflect.DeepEqual(pb.Requirements, b.Requirements),
				Predecessor:  pb.PreviousBatchID == b.PreviousBatchID,
				Language:     p.ReportLanguage == b.ReportLanguage,
			}) {
				return reviewError("batch plan binding")
			}
			if pb.TargetCommit != b.TargetCommit {
				return planBatchTargetMismatch(pb.TargetCommit, b.TargetCommit, b.BatchID)
			}
			return nil
		}
	}
	return reviewError("unplanned batch")
}
func validatePreviousClosure(tx *Transaction, p ReviewPlan, b ReviewBatch) error {
	seen := map[string]bool{b.BatchID: true}
	for b.PreviousBatchID != "" {
		if seen[b.PreviousBatchID] {
			return reviewError("closed batch cycle")
		}
		seen[b.PreviousBatchID] = true
		var previous ReviewClosure
		ok, err := readReviewJSON(tx, closureName(b.PreviousBatchID), &previous)
		if err != nil {
			return err
		}
		if !ok {
			var void ReviewBatch
			found, err := readReviewJSON(tx, reviewBatchName(b.PreviousBatchID), &void)
			if err != nil {
				return err
			}
			if allowsPlanEvidence(planevidence.ClosedBinding{
				Found:     found,
				SameBatch: void.BatchID == b.PreviousBatchID,
				SamePlan:  void.PlanID == b.PlanID,
				SameBase:  void.TargetCommit == b.Base,
			}) {
				skip, err := voidReviewBatch(tx, void.TaskIDs)
				if err != nil {
					return err
				}
				if skip {
					if err := validatePlanBatchCopy(p, void); err != nil {
						return err
					}
					b = void
					continue
				}
			}
		}
		if !allowsPlanEvidence(planevidence.ClosedBinding{
			Found:     ok,
			SameBatch: previous.BatchID == b.PreviousBatchID,
			SamePlan:  previous.PlanID == b.PlanID,
			SameBase:  previous.TargetCommit == b.Base,
		}) {
			return reviewError(fmt.Sprintf("previous closed batch required: %s", b.PreviousBatchID))
		}
		if err = verifyClosureIntegrity(tx, previous); err != nil {
			return err
		}
		b = previous.View.Batch
	}
	return nil
}

func hasRequiredReview(requirements map[string]string) bool {
	for _, value := range requirements {
		if value == "required" {
			return true
		}
	}
	return false
}

func noGitReviewBatch(base, target string, requirements map[string]string) bool {
	return workflow.CompletionAllows(completionevidence.NonGitBatch{
		BaseNA:       base == "N/A",
		TargetNA:     target == "N/A",
		Requirements: validateRequirements(requirements) == nil,
		Required:     hasRequiredReview(requirements),
	})
}
func validReviewTargets(base, target string, requirements map[string]string) bool {
	return workflow.CompletionAllows(completionevidence.TargetPair{
		Base:   validCommit(base),
		Target: validCommit(target),
		Exempt: noGitReviewBatch(base, target, requirements),
	})
}

// ReviewNeedsGit separates explicit non-Git N/A plans from commit-bound batches.
func ReviewNeedsGit(b ReviewPlanBatch) bool {
	return !noGitReviewBatch(b.Base, b.TargetCommit, b.Requirements)
}

// CreateReviewPlanWithTransaction binds service authority to plan publication.
// attest is recorded on each batch the plan creates.
func CreateReviewPlanWithTransaction(root string, plan ReviewPlan, attest BatchAttestations, extensions ...TransactionExtension) error {
	return createReviewPlan(root, plan, true, attest, extensions...)
}

// ReviewNoDelivery reports a batch with no delivery commit: one full SHA as both
// base and target, and no role that needs a run. Review has nothing to cover, so
// closing it needs only a target that the client repository still holds, not a
// HEAD that equals it. The explicit non-Git N/A batch is no such batch.
func ReviewNoDelivery(b ReviewPlanBatch) bool {
	return workflow.CompletionAllows(completionevidence.NoDeliveryBatch{
		Commit:       validCommit(b.Base),
		Same:         b.Base == b.TargetCommit,
		Requirements: validateRequirements(b.Requirements) == nil,
		Required:     hasRequiredReview(b.Requirements),
	})
}
