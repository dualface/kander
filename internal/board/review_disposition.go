package board

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/statemachine/reviewdisposition"
	"github.com/dualface/kander/v2/internal/statemachine/reviewfindings"
)

type ReviewAssignment struct {
	RunID      string              `json:"run_id"`
	BatchID    string              `json:"batch_id"`
	Author     string              `json:"author"`
	Basis      string              `json:"basis"`
	Items      map[string][]string `json:"items"`
	Owners     map[string]string   `json:"owners"`
	RecordedAt string              `json:"recorded_at"`
}
type ReviewWaiver struct {
	Policy    string `json:"policy"`
	Decision  string `json:"decision"`
	SentAt    string `json:"sent_at,omitempty"`
	TimeoutAt string `json:"timeout_at,omitempty"`
}

type ReviewDisposition struct {
	Authorization     *ExecutionAuthorization `json:"authorization,omitempty" schema:"-"`
	SubmittedRevision uint64                  `json:"submitted_revision,omitempty"`
	RecordID          string                  `json:"record_id"`
	PreviousRecordID  string                  `json:"previous_record_id,omitempty"`
	RunID             string                  `json:"run_id"`
	FindingID         string                  `json:"finding_id"`
	BatchID           string                  `json:"batch_id"`
	TaskID            string                  `json:"task_id"`
	Author            string                  `json:"author"`
	RecordedAt        string                  `json:"recorded_at"`
	ReportHash        string                  `json:"report_hash"`
	Original          string                  `json:"original"`
	Status            string                  `json:"status"`
	Ground            string                  `json:"ground,omitempty"`
	Basis             string                  `json:"basis"`
	FixCommit         string                  `json:"fix_commit,omitempty"`
	Mechanical        string                  `json:"mechanical,omitempty"`
	Verification      string                  `json:"verification,omitempty"`
	Waiver            *ReviewWaiver           `json:"waiver,omitempty"`
	Withdrawal        *ReviewWithdrawal       `json:"withdrawal,omitempty"`
}

const (
	DispositionGroundFactual = "factual"
	DispositionGroundScope   = "scope"
)

type ReviewWithdrawal struct {
	ExclusionID string `json:"exclusion_id"`
	Decision    string `json:"decision"`
}
type dispositionLedger struct {
	Assignment ReviewAssignment    `json:"assignment"`
	Records    []ReviewDisposition `json:"records"`
}

func ledgerName(run string) string { return "runs/" + run + "/dispositions.json" }
func dispositionPath(d ReviewDisposition) string {
	return "reviews/" + d.RunID + "/dispositions/" + d.RecordID + ".json"
}
func dispositionKey(d ReviewDisposition) string { return d.FindingID + "/" + d.TaskID }

func runFindingsView(tx *Transaction, run ReviewRun) (v reviewFindingsView, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", run.RunID, err)
		}
	}()
	if v, err = loadReviewFindings(tx, run); err != nil {
		return reviewFindingsView{}, err
	}
	if !v.available() {
		return v, v.unavailable()
	}
	return v, nil
}

func runFindings(tx *Transaction, run ReviewRun) (ReviewFindings, error) {
	v, err := runFindingsView(tx, run)
	return v.findings, err
}

func reviewRunForConsumption(tx *Transaction, runID string) (run ReviewRun, err error) {
	ok, err := readReviewJSON(tx, reviewRunName(runID), &run)
	if err != nil {
		return
	}
	if !ok || run.RunID != runID || run.ExecutionStatus != "ok" {
		return run, reviewError("successful run required")
	}
	err = verifyPublishedReview(tx, run)
	return
}

func reviewRunForMutation(tx *Transaction, runID string) (run ReviewRun, err error) {
	run, err = reviewRunForConsumption(tx, runID)
	if err != nil {
		return
	}
	closed, err := reviewBatchClosed(tx, run)
	if err == nil && !reviewfindings.Writable(projectReviewFindings(run, findingsFacts{closed: closed}), findingsParams) {
		err = reviewError("batch already closed")
	}
	return
}

func (tx *Tx) MapLegacyReview(m LegacyFindingMap) error {
	if _, err := tx.ReadReviewRun(m.RunID); err != nil {
		return err
	}
	return tx.runBoardTx(func(tx *Transaction) error {
		run, err := reviewRunForMutation(tx, m.RunID)
		if err != nil {
			return err
		}
		if !reviewfindings.LegacySchema(projectReviewFindings(run, findingsFacts{}), findingsParams) {
			return reviewError("new reports cannot use legacy mapping")
		}
		data, _, err := tx.ReadGroup(reviewControlGroup, "runs/"+m.RunID+"/originals/report.md")
		if err != nil {
			return err
		}
		if err = validateLegacyMap(m, data); err != nil {
			return err
		}
		if err = validateFindingLineage(tx, run, m.Findings); err != nil {
			return err
		}
		name := "runs/" + m.RunID + "/legacy-map.json"
		var old LegacyFindingMap
		exists, err := readReviewJSON(tx, name, &old)
		if err != nil {
			return err
		}
		if exists {
			m.RecordedAt = old.RecordedAt
		}
		facts, _, _ := reportFindingsFacts(data)
		facts.legacy = exists
		event := reviewfindings.MapLegacy{Valid: true, Same: !exists || reflect.DeepEqual(old, m), Lineage: true}
		if _, ok := stepFindings(projectReviewFindings(run, facts), event); !ok {
			if exists {
				return reviewError("immutable legacy map")
			}
			return reviewError("legacy mapping refused")
		}
		if exists {
			return nil
		}
		m.RecordedAt = time.Now().UTC().Format(time.RFC3339Nano)
		targets, err := reviewCopyTargets(tx, run.TaskIDs)
		if err != nil {
			return err
		}
		for _, id := range targets {
			if err = tx.Put(id, "reviews/"+m.RunID+"/legacy-map.json", reviewJSON(m)); err != nil {
				return err
			}
		}
		return tx.PutGroup(reviewControlGroup, name, reviewJSON(m))
	})
}

func (tx *Tx) AssignReviewFindings(a ReviewAssignment) error {
	if _, err := tx.ReadReviewRun(a.RunID); err != nil {
		return err
	}
	return tx.runBoardTx(func(tx *Transaction) error {
		run, err := reviewRunForMutation(tx, a.RunID)
		if err != nil {
			return err
		}
		if a.BatchID != run.BatchID || strings.TrimSpace(a.Author) == "" || strings.TrimSpace(a.Basis) == "" || a.Items == nil {
			return reviewError("assignment provenance")
		}
		v, err := runFindingsView(tx, run)
		if err != nil {
			return err
		}
		f := v.findings
		if err = validateFindingLineage(tx, run, f); err != nil {
			return err
		}

		facts := reviewfindings.Assign{Provenance: true, Lineage: true, Covers: true, Members: true, Active: true, Owners: true, Same: true}
		allows := func(e reviewfindings.Assign) bool { _, ok := stepFindings(v.state, e); return ok }
		covers := facts
		covers.Covers = len(a.Items) == len(f.all())
		if !allows(covers) {
			return reviewError("assignment items must use finding IDs as keys and task IDs as values, covering every finding")
		}
		a.Owners = map[string]string{}
		for _, item := range f.all() {
			ids, err := normalizedReviewTasks(a.Items[item.ID])
			if err != nil {
				return err
			}
			a.Items[item.ID] = ids
			for _, id := range ids {
				member := facts
				member.Members = containsID(run.TaskIDs, id)
				if !allows(member) {
					return reviewError("foreign assignment")
				}
				excluded, err := memberExcluded(tx, id)
				if err != nil {
					return err
				}
				active := facts
				active.Active = !excluded
				if !allows(active) {
					return reviewError("assigned card left the plan: " + id)
				}
				s, err := tx.Snapshot(id)
				if err != nil {
					return err
				}
				owner := MetadataFrom(s.Text, FieldOwner)
				owned := facts
				owned.Owners = strings.TrimSpace(owner) != ""
				if !allows(owned) {
					return reviewError("assigned card owner required")
				}
				a.Owners[id] = owner
			}
		}
		var old dispositionLedger
		exists, err := readReviewJSON(tx, ledgerName(a.RunID), &old)
		if err != nil {
			return err
		}
		if exists {
			a.RecordedAt = old.Assignment.RecordedAt
		}
		v.state.Assigned = exists
		facts.Same = !exists || reflect.DeepEqual(a, old.Assignment)
		if !allows(facts) {
			if exists {
				return reviewError("immutable assignment conflict")
			}
			return reviewError("assignment refused")
		}
		if exists {
			return nil
		}
		a.RecordedAt = time.Now().UTC().Format(time.RFC3339Nano)
		targets, err := reviewCopyTargets(tx, run.TaskIDs)
		if err != nil {
			return err
		}
		for _, id := range targets {
			if err = tx.Put(id, "reviews/"+run.RunID+"/assignment.json", reviewJSON(a)); err != nil {
				return err
			}
		}
		return tx.PutGroup(reviewControlGroup, ledgerName(run.RunID), reviewJSON(dispositionLedger{Assignment: a, Records: []ReviewDisposition{}}))
	})
}

func submitAllowed(pair reviewdisposition.State, event reviewdisposition.Event, status reviewdisposition.Status) bool {
	if submit, ok := event.(reviewdisposition.Submit); ok {
		submit.Status = status
		event = submit
	}
	_, ok := stepPair(pair, event)
	return ok
}

func validateDisposition(d ReviewDisposition, run ReviewRun, item ReviewFinding, a ReviewAssignment) error {
	pair := pairState(a, item.ID, d.TaskID, false)
	allows := func(status reviewdisposition.Status, gate, security bool) bool {
		return submitAllowed(pair, recordEvent(d, gate, security, reviewdisposition.DupNone, reviewdisposition.RefEmpty), status)
	}
	switch {
	case !ValidReviewID(d.RecordID):
		return reviewError("disposition record_id must start with a lowercase letter or digit and then use only [a-z0-9-]")
	case d.RunID != run.RunID:
		return reviewError("disposition run_id must equal the review run")
	case d.BatchID != run.BatchID:
		return reviewError("disposition batch_id must equal the review run batch")
	case d.FindingID != item.ID:
		return reviewError("disposition finding_id must equal the finding")
	case !allows(reviewdisposition.StatusConfirmed, true, true):
		return reviewError("disposition task_id is not assigned finding " + d.FindingID)
	case !allowsPlanEvidence(planevidence.DispositionAuthor{Submitted: d.SubmittedRevision != 0, SameOwner: d.Author == a.Owners[d.TaskID]}):
		return reviewError(fmt.Sprintf("disposition author %q is not assignment owner %q for task %s", d.Author, a.Owners[d.TaskID], d.TaskID))
	case d.Author == "":
		return reviewError("disposition author is required")
	}
	switch {
	case d.ReportHash != run.Hashes["report.md"]:
		return reviewError("disposition report_hash must equal the SHA-256 of report.md")
	case d.Original != item.Text:
		return reviewError("disposition original must equal the finding text")
	}
	if problems := judgmentProblems(d, mustFix(item.Tier), securityReviewRole(run.Role), allows); len(problems) > 0 {
		return problems[0]
	}
	return nil
}

type judgmentCheck func(status reviewdisposition.Status, gate, security bool) bool

func judgmentProblems(d ReviewDisposition, gate, security bool, allows judgmentCheck) (problems []error) {
	report := func(text string) { problems = append(problems, reviewError(text)) }
	withdrawn := d.Status == "withdrawn"
	if strings.TrimSpace(d.Basis) == "" {
		report("disposition basis is required")
	}
	checkGround := func() {
		if d.Ground != "" && d.Ground != DispositionGroundFactual && d.Ground != DispositionGroundScope {
			report(t("board.disposition_ground_value"))
		}
	}
	checkMechanical := func() {
		if d.Mechanical != "" && !mechanicalCategory(d.Mechanical) {
			report("mechanical category")
		}
	}
	status := kernelDispositionStatus(d.Status)
	if status == reviewdisposition.StatusOther {
		report("disposition status")
		if d.FixCommit != "" && !validCommit(d.FixCommit) {
			report("fixed requires fix_commit as a 40 or 64 character lowercase hex commit")
		}
		checkGround()
		checkMechanical()
		if d.Waiver != nil && (!security || strings.TrimSpace(d.Waiver.Decision) == "") {
			report("waiver only for applicable security role decisions")
		}
		return problems
	}
	if !gate && !withdrawn && !allows(status, false, true) {
		report("non-blocking status")
	}
	if withdrawn {
		if d.Withdrawal == nil || strings.TrimSpace(d.Withdrawal.ExclusionID) == "" || strings.TrimSpace(d.Withdrawal.Decision) == "" {
			report("withdrawn requires withdrawal.exclusion_id and withdrawal.decision")
		}
	} else if d.Withdrawal != nil {
		report("withdrawal without withdrawn status")
	}
	if gate && !withdrawn && !allows(status, true, true) {
		report("must-fix cannot be deferred")
	}
	if d.Status == "fixed" && !validCommit(d.FixCommit) {
		report("fixed requires fix_commit as a 40 or 64 character lowercase hex commit")
	}
	if d.Status == "fixed" && strings.TrimSpace(d.Verification) == "" {
		report("fixed requires verification")
	}
	if d.Ground != "" && d.Status != "rejected" {
		report(t("board.disposition_ground_status"))
	}
	checkGround()
	if d.Status != "fixed" && (d.FixCommit != "" || d.Mechanical != "") {
		report("fix evidence without fixed status")
	}
	checkMechanical()
	if d.Status == "waived" {
		if !allows(status, true, security) || d.Waiver == nil || strings.TrimSpace(d.Waiver.Decision) == "" {
			report("waiver only for applicable security role decisions")
		}
		if d.Waiver != nil && d.Waiver.Policy != "accepted-risk" && d.Waiver.Policy != "timed-out" {
			report("waiver policy")
		}
		if d.Waiver != nil && d.Waiver.Policy == "timed-out" {
			sent, e1 := time.Parse(time.RFC3339Nano, d.Waiver.SentAt)
			end, e2 := time.Parse(time.RFC3339Nano, d.Waiver.TimeoutAt)
			if e1 != nil || e2 != nil || end.Sub(sent) < 15*time.Minute || end.After(time.Now()) {
				report("security timeout evidence")
			}
		}
	} else if d.Waiver != nil {
		report("waiver without waived status")
	}
	return problems
}

func (d ReviewDisposition) RejectRetiredFields() error {
	if d.Authorization != nil {
		return reviewError("disposition authorization is a retired field and cannot be submitted")
	}
	return nil
}

func (tx *Tx) SubmitReviewDispositionFull(d ReviewDisposition, expectedRevision uint64) error {
	if err := d.RejectRetiredFields(); err != nil {
		return err
	}
	if _, err := tx.ReadReviewRun(d.RunID); err != nil {
		return err
	}
	return tx.runBoardTx(func(tx *Transaction) error {
		run, err := reviewRunForMutation(tx, d.RunID)
		if err != nil {
			return err
		}
		if d.Status == "withdrawn" {
			return withdrawReviewFinding(tx, run, d, expectedRevision)
		}
		s, err := tx.Expect(d.TaskID, "working", expectedRevision)
		if err != nil {
			return err
		}
		if err = tx.requireFullExecution(s); err != nil {
			return err
		}
		if err = tx.requireFullExecution(s); err != nil {
			return err
		}
		if MetadataFrom(s.Text, FieldOwner) != d.Author {
			return reviewError("only current executing owner may submit")
		}
		d.SubmittedRevision = s.Revision
		ledger, fresh, err := appendDisposition(tx, run, &d)
		if err != nil || !fresh {
			return err
		}
		if err = tx.Put(d.TaskID, dispositionPath(d), reviewJSON(d)); err != nil {
			return err
		}
		return tx.PutGroup(reviewControlGroup, ledgerName(d.RunID), reviewJSON(ledger))
	})
}

func appendDisposition(tx *Transaction, run ReviewRun, d *ReviewDisposition) (ledger dispositionLedger, fresh bool, err error) {
	exists, err := readReviewJSON(tx, ledgerName(d.RunID), &ledger)
	if err != nil {
		return ledger, false, err
	}
	if !exists {
		return ledger, false, reviewError("assignment required")
	}
	findings, err := runFindings(tx, run)
	if err != nil {
		return ledger, false, err
	}
	var item ReviewFinding
	for _, f := range findings.all() {
		if f.ID == d.FindingID {
			item = f
		}
	}
	last := ""
	for _, record := range ledger.Records {
		if dispositionKey(record) == dispositionKey(*d) {
			last = record.RecordID
		}
	}
	if err = validateDisposition(*d, run, item, ledger.Assignment); err != nil {
		return ledger, false, err
	}
	dup := reviewdisposition.DupNone
	for _, record := range ledger.Records {
		if record.RecordID == d.RecordID {
			d.RecordedAt = record.RecordedAt
			d.SubmittedRevision = record.SubmittedRevision
			dup = reviewdisposition.DupConflict
			if reflect.DeepEqual(*d, record) {
				dup = reviewdisposition.DupSame
			}
			break
		}
	}
	event := recordEvent(*d, mustFix(item.Tier), securityReviewRole(run.Role), dup, chainRef(d.PreviousRecordID, last))
	if _, ok := stepPair(pairState(ledger.Assignment, d.FindingID, d.TaskID, last != ""), event); !ok {
		if dup == reviewdisposition.DupConflict {
			return ledger, false, reviewError("immutable author record")
		}
		return ledger, false, dispositionRefusal(*d, last)
	}
	if dup == reviewdisposition.DupSame {
		return ledger, false, nil
	}

	if err := newWaiverShape(d.Waiver); err != nil {
		return ledger, false, err
	}
	d.RecordedAt = time.Now().UTC().Format(time.RFC3339Nano)
	ledger.Records = append(ledger.Records, *d)
	return ledger, true, nil
}

func withdrawReviewFinding(tx *Transaction, run ReviewRun, d ReviewDisposition, expectedRevision uint64) error {
	s, err := tx.Expect(d.TaskID, "", expectedRevision)
	if err != nil {
		return err
	}
	if err = requireWithdrawalBinding(tx, d); err != nil {
		return err
	}
	d.SubmittedRevision = s.Revision
	ledger, fresh, err := appendDisposition(tx, run, &d)
	if err != nil || !fresh {
		return err
	}
	return tx.PutGroup(reviewControlGroup, ledgerName(d.RunID), reviewJSON(ledger))
}

func requireWithdrawalBinding(tx *Transaction, d ReviewDisposition) error {
	allows := func(declared, excluded, named bool) bool {
		_, ok := stepPair(reviewdisposition.State{Assigned: true}, reviewdisposition.Withdraw{Dup: reviewdisposition.DupNone,
			Ref: reviewdisposition.RefEmpty, Expect: true, Declared: declared, Excluded: excluded, Named: named, Ledger: true,
			Available: true, Shape: true, AuthorOk: true, FieldsOk: true, Bound: true, EvidenceOk: true, WaiverOk: true})
		return ok
	}
	if !allows(d.Withdrawal != nil, true, true) {
		return reviewError("withdrawn requires withdrawal.exclusion_id and withdrawal.decision")
	}
	e, excluded, err := readMemberExclusion(tx, d.TaskID)
	if err != nil {
		return err
	}
	if !allows(true, excluded, true) {
		return reviewError("withdrawn is only for an excluded member: " + d.TaskID)
	}
	if !allows(true, true, e.ExclusionID == d.Withdrawal.ExclusionID) {
		return reviewError("withdrawal must name the exclusion of " + d.TaskID + ": " + e.ExclusionID)
	}
	return nil
}

func readDispositionLedger(tx *Transaction, run ReviewRun, complete bool) (dispositionLedger, error) {
	var l dispositionLedger
	ok, err := readReviewJSON(tx, ledgerName(run.RunID), &l)
	if err != nil {
		return l, err
	}
	if !ok {
		if !complete {
			return l, nil
		}
		return l, reviewError("assignment and author dispositions required: " + run.RunID)
	}
	f, err := runFindings(tx, run)
	if err != nil {
		return l, err
	}
	if l.Assignment.RunID != run.RunID || l.Assignment.BatchID != run.BatchID || len(l.Assignment.Items) != len(f.all()) {
		return l, reviewError("assignment coverage/binding")
	}
	targets, err := reviewCopyTargets(tx, run.TaskIDs)
	if err != nil {
		return l, err
	}
	for _, id := range targets {
		text, err := tx.Read(id, "reviews/"+run.RunID+"/assignment.json")
		if err != nil {
			return l, err
		}
		if text != reviewJSON(l.Assignment) {
			return l, reviewError("assignment copy mismatch")
		}
	}
	var mapping LegacyFindingMap
	mapped, err := readReviewJSON(tx, "runs/"+run.RunID+"/legacy-map.json", &mapping)
	if err != nil {
		return l, err
	}
	if mapped {
		for _, id := range targets {
			text, err := tx.Read(id, "reviews/"+run.RunID+"/legacy-map.json")
			if err != nil {
				return l, err
			}
			if text != reviewJSON(mapping) {
				return l, reviewError("legacy mapping copy mismatch")
			}
		}
	}
	items := map[string]ReviewFinding{}
	for _, item := range f.all() {
		items[item.ID] = item
		ids := l.Assignment.Items[item.ID]
		if len(ids) == 0 {
			return l, reviewError("empty finding assignment")
		}
		normalized, e := normalizedReviewTasks(ids)
		if e != nil || !slices.Equal(ids, normalized) {
			return l, reviewError("assignment members")
		}
		for _, id := range ids {
			if !containsID(run.TaskIDs, id) {
				return l, reviewError("foreign assignment")
			}
		}
	}
	latest, seen := map[string]string{}, map[string]bool{}
	for _, d := range l.Records {
		chain := latest[dispositionKey(d)] != ""
		if err = validateDisposition(d, run, items[d.FindingID], l.Assignment); err != nil {
			return l, err
		}
		dup := reviewdisposition.DupNone
		if seen[d.RecordID] {
			dup = reviewdisposition.DupConflict
		}
		event := recordEvent(d, mustFix(items[d.FindingID].Tier), securityReviewRole(run.Role), dup, chainRef(d.PreviousRecordID, latest[dispositionKey(d)]))
		if _, ok := stepPair(pairState(l.Assignment, d.FindingID, d.TaskID, chain), event); !ok {
			return l, reviewError("author record lineage")
		}
		seen[d.RecordID] = true
		latest[dispositionKey(d)] = d.RecordID
		if _, err = time.Parse(time.RFC3339Nano, d.RecordedAt); err != nil {
			return l, reviewError("author timestamp")
		}
		if d.Status == "withdrawn" {
			if err = requireWithdrawalBinding(tx, d); err != nil {
				return l, err
			}
			continue
		}
		excluded, err := memberExcluded(tx, d.TaskID)
		if err != nil {
			return l, err
		}
		if excluded {
			continue
		}
		text, err := tx.Read(d.TaskID, dispositionPath(d))
		if err != nil {
			return l, err
		}
		if text != reviewJSON(d) {
			return l, reviewError("author original mismatch")
		}
	}
	if complete {
		for _, item := range f.all() {
			for _, id := range l.Assignment.Items[item.ID] {
				if latest[item.ID+"/"+id] != "" {
					continue
				}
				excluded, err := memberExcluded(tx, id)
				if err != nil {
					return l, err
				}
				if excluded {
					return l, reviewError(t("board.review_withdrawal_required", run.RunID, item.ID, id))
				}
				return l, reviewError(fmt.Sprintf("missing author disposition: %s/%s/%s", run.RunID, item.ID, id))
			}
		}
	}
	return l, nil
}
func latestDispositions(l dispositionLedger) []ReviewDisposition {
	latest := map[string]ReviewDisposition{}
	for _, d := range l.Records {
		latest[dispositionKey(d)] = d
	}
	out := make([]ReviewDisposition, 0, len(latest))
	for _, d := range latest {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b ReviewDisposition) int { return strings.Compare(dispositionKey(a), dispositionKey(b)) })
	return out
}
