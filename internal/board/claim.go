package board

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/executionledger"
)

type claimRecord struct {
	Kind    string `json:"kind"`
	ClaimID string `json:"claim_id"`
}

func NewClaimMetadata(text string) (string, error) {
	id, err := operationID()
	if err != nil {
		return "", err
	}
	return appendLifecycleRecord(text, "LIFECYCLE_DECISION", lifecycleJSON(claimRecord{Kind: "claim", ClaimID: id})), nil
}

func claimRecords(text string) []claimRecord {
	body, _ := SectionBody(text, "LIFECYCLE_DECISION")
	var records []claimRecord
	for _, line := range strings.Split(body, "\n") {
		var r claimRecord
		if json.Unmarshal([]byte(line), &r) == nil && r.Kind == "claim" {
			records = append(records, r)
		}
	}
	return records
}

func claimIdentity(text string) string {
	records := claimRecords(text)
	if len(records) == 0 {
		return ""
	}
	return records[len(records)-1].ClaimID
}

func claimLines(text string) int { return len(claimRecords(text)) }

type lifecycleHandoff struct {
	Kind         string `json:"kind"`
	OldCycle     string `json:"old_cycle"`
	NewCycle     string `json:"new_cycle"`
	DispatchID   string `json:"dispatch_id"`
	Decision     string `json:"decision_reference"`
	Owner        string `json:"owner"`
	CardRevision uint64 `json:"card_revision"`
}

func stageReclaim(tx *Transaction, s Snapshot, target, text string, o MoveOptions) (string, *lifecycleHandoff, error) {
	if o.Owner == "" || target != "working" {
		return text, nil, nil
	}
	releases, err := cardReleases(s)
	if err != nil {
		return "", nil, err
	}
	var released *DispatchRelease
	for i := range releases {
		if releases[i].Cycle == planCycle(s) {
			released = &releases[i]
		}
	}
	l, err := readExecutionLedger(tx, s)
	if err != nil {
		return "", nil, err
	}
	decided := strings.TrimSpace(o.Decision) != ""
	if s.Entry.State != "review" {

		var refusal error
		switch {
		case released != nil:
			refusal = kanbanError("board.transaction_decision_required")
		case o.Decision != "":
			refusal = kanbanError("board.transaction_invalid", "--decision")
		}
		accepted, err := ledgerStep(s, l, func(k *ledgerKernel) executionledger.Event {
			return executionledger.Claim{At: k.at(s.Revision), Owner: true, Decision: o.Decision != "", Released: released != nil, Chain: true}
		})
		if err != nil {
			return "", nil, err
		}
		if !accepted && refusal != nil {
			return "", nil, refusal
		}
		return text, nil, nil
	}
	handoff := lifecycleHandoff{Kind: "reclaim", OldCycle: planCycle(s), NewCycle: planCycle(Snapshot{Entry: s.Entry, Text: text}), Decision: o.Decision, Owner: o.Owner, CardRevision: s.Revision + 1}
	var refusal error
	if !decided {
		refusal = kanbanError("board.transaction_decision_required")
	} else if released != nil {
		if refusal = verifyCardRelease(tx, s, *released); refusal == nil {
			handoff.DispatchID = released.Termination.Authorization.DispatchID
		}
	} else {
		refusal = verifyDispatchlessHandoff(tx, s, releases, handoff)
	}
	accepted, err := ledgerStep(s, l, func(k *ledgerKernel) executionledger.Event {
		return executionledger.Reclaim{At: k.at(s.Revision), Decision: decided, Proof: decided && refusal == nil}
	})
	if err != nil {
		return "", nil, err
	}
	if !accepted {
		return "", nil, firstError(refusal, kanbanError("board.transaction_decision_required"))
	}
	return appendLifecycleRecord(text, "LIFECYCLE_DECISION", lifecycleJSON(handoff)), &handoff, nil
}

func cycleReleased(s Snapshot) (bool, error) {
	releases, err := cardReleases(s)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(releases, func(r DispatchRelease) bool { return r.Cycle == planCycle(s) }), nil
}

func verifyDispatchlessHandoff(tx *Transaction, s Snapshot, releases []DispatchRelease, h lifecycleHandoff) error {
	for _, r := range releases {
		if r.Cycle == h.OldCycle {
			return recordConflict("dispatchless handoff hides a dispatch release")
		}
	}
	if !IsLegacyGroupCard(s.Text) {
		return nil
	}
	entries, err := tx.listTaskSubdir(s, "dispatches")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		d, err := readDispatch(tx, s.Entry.TaskID, entry.Name)
		if err != nil {
			return err
		}
		receipt := cmp.Or(d.Completed, d.Accepted)
		if d.Release != nil || d.Settlement != nil || receipt == nil || receipt.CardRevision >= h.CardRevision {
			continue
		}
		ended := slices.ContainsFunc(releases, func(r DispatchRelease) bool {
			return r.CardRevision > receipt.CardRevision && r.CardRevision < h.CardRevision
		})
		if !ended {
			return recordConflict("dispatchless handoff hides a dispatch binding")
		}
	}
	return nil
}

func lifecycleHandoffs(tx *Transaction, s Snapshot, from string, unrecorded []ExecutionTransition) ([]lifecycleHandoff, error) {
	if from == planCycle(s) {
		return nil, nil
	}
	releases, err := cardReleases(s)
	if err != nil {
		return nil, err
	}
	crossUnrecorded := func(cycle string) string {
		at := slices.IndexFunc(unrecorded, func(t ExecutionTransition) bool { return t.FromCycle == cycle })
		if at < 0 {
			return cycle
		}
		return unrecorded[at].ToCycle
	}
	body, _ := SectionBody(s.Text, "LIFECYCLE_DECISION")
	cycle := crossUnrecorded(from)
	var result []lifecycleHandoff
	var revision uint64
	for _, line := range strings.Split(body, "\n") {
		var h lifecycleHandoff
		if json.Unmarshal([]byte(line), &h) != nil || h.Kind != "reclaim" || h.OldCycle != cycle {
			continue
		}
		if h.NewCycle == h.OldCycle || h.NewCycle == "" || strings.TrimSpace(h.Decision) == "" || h.Owner == "" || h.CardRevision > s.Revision || h.CardRevision <= revision {
			return nil, recordConflict("invalid lifecycle handoff")
		}
		if h.DispatchID == "" {
			if err := verifyDispatchlessHandoff(tx, s, releases, h); err != nil {
				return nil, err
			}
		} else {
			found := false
			for _, r := range releases {
				if r.Cycle == h.OldCycle && r.Termination.Authorization.DispatchID == h.DispatchID && r.CardRevision < h.CardRevision {
					if err := verifyCardRelease(tx, s, r); err != nil {
						return nil, err
					}
					found = true
					break
				}
			}
			if !found {
				return nil, recordConflict("handoff lacks dispatch release original")
			}
		}
		result = append(result, h)
		cycle, revision = crossUnrecorded(h.NewCycle), h.CardRevision
	}
	if cycle != planCycle(s) {
		return nil, missingHandoffError()
	}
	return result, nil
}

func lifecycleJSON(value any) string { b, _ := json.Marshal(value); return string(b) }

func appendLifecycleRecord(text, section, record string) string {
	if _, exists := SectionBody(text, section); exists {
		return appendRecordSection(text, section, record)
	}
	at := strings.Index(text, "\n## ")
	if at < 0 {
		return appendRecordSection(text, section, record)
	}
	return text[:at] + "\n## " + section + "\n\n" + record + "\n" + text[at:]
}
