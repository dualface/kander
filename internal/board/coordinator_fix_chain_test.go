package board

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFixRefusesFutureRunInPreparationAndReconcile(t *testing.T) {
	useEnglish(t)
	root, c, in, first, record := coordinatorAdvancedFix(t)
	next := first.ReviewInput
	next.RunID, next.PreviousRunID = "pm-after-delivery", first.RunID
	next.Commit, next.ReviewedCommit = record.FixCommit, first.Commit
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{{ID: "later-finding", Tier: "medium", Text: "New finding", Evidence: "file.go:2"}}
	run := gateRun(t, root, next, findings)
	assignGate(t, root, run, map[string][]string{"later-finding": {in.TaskID}})
	ref := DispatchFindingReference{FindingRef: FindingRef{run.RunID, "later-finding"}, PreviousRunID: first.RunID}
	in.Evidence.Fix.Findings = []DispatchFindingReference{ref}

	newRound := in
	newRound.ID = "future-run-prepare"
	before := transactionSnapshot(t, root, in.TaskID)
	_, err := PrepareDispatch(root, newRound)
	wantLines(t, err, "not at or after run commit", run.Commit)
	after := transactionSnapshot(t, root, in.TaskID)
	if before.Revision != after.Revision || before.Text != after.Text {
		t.Fatal("rejected preparation changed its card")
	}
	if _, err := os.Stat(filepath.Join(after.Entry.Path, "dispatches", newRound.ID)); !os.IsNotExist(err) {
		t.Fatalf("rejected preparation wrote a round: %v", err)
	}

	// Simulate a stored round with matching copies that both cite a future run.
	for _, name := range []string{"intent", "state"} {
		path := filepath.Join(after.Entry.Path, dispatchPath(in.ID, name))
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var d Dispatch
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		d.Input.Evidence.Fix.Findings = []DispatchFindingReference{ref}
		if err := os.WriteFile(path, []byte(reviewJSON(d)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := ReadDispatch(root, in.TaskID, in.ID)
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil)
	m := blocked.Members[in.TaskID]
	if err == nil || m.Blocked == nil || !strings.Contains(m.Blocked.Reason, "not at or after run commit") || !strings.Contains(m.Blocked.Reason, run.Commit) {
		t.Fatalf("reconcile did not block on the future run: %v, %+v", err, m.Blocked)
	}
	got, err := ReadDispatch(root, in.TaskID, in.ID)
	if err != nil || !reflect.DeepEqual(got, d) || transactionSnapshot(t, root, in.TaskID).Revision != after.Revision {
		t.Fatalf("blocked reconcile changed the round or the card: %v", err)
	}
}
