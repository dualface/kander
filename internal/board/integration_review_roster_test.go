package board

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A damaged seal can cover a plan with a genuinely unassigned late member.
// The earlier member passes its own gate under that seal. It cannot answer
// Assigned or Done on behalf of the second member in the same transaction.
func TestGroupIntegrationReviewChecksEachMember(t *testing.T) {
	w := newMembersWorld(t, "shared-closed", false)
	if err := w.extend(ReviewPlanExtension{AddMembers: []string{w.second}}); err != nil {
		t.Fatal(err)
	}
	w.refresh(t)
	w.plan.Sealed = true
	ids := []string{w.first, w.second}
	err := WithTransaction(w.root, reviewScope(ids, false), func(tx *Transaction) error {
		text := reviewJSON(w.plan)
		for _, id := range ids {
			if err := tx.Put(id, "reviews/plan.json", text); err != nil {
				return err
			}
		}
		return tx.PutGroup(reviewControlGroup, planName(w.plan.PlanID), text)
	})
	if err != nil {
		t.Fatal(err)
	}
	scope := IntegrationScope(ids, "")
	err = WithTransaction(w.root, scope, func(tx *Transaction) error {
		review := GroupIntegrationReview(tx)
		for _, id := range ids {
			progress, err := review(id)
			want, wantErr := IntegrationReview(tx, id)
			if id == w.first && (err != nil || progress.Status != "closed") {
				t.Fatalf("first member: %+v, %v", progress, err)
			}
			if id == w.second && (err == nil || !slices.Contains(progress.Pending, "unassigned-member")) {
				t.Fatalf("unassigned member: %+v, %v", progress, err)
			}
			if !reflect.DeepEqual(progress, want) || (err == nil) != (wantErr == nil) || err != nil && err.Error() != wantErr.Error() {
				t.Fatalf("group and individual gate differ for %s: %+v, %v; %+v, %v", id, progress, err, want, wantErr)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// A new request must read every copy again, including that of a peer.
	err = WithTransaction(w.root, reviewScope(ids, false), func(tx *Transaction) error {
		return tx.Put(w.second, "reviews/plan.json", "{}")
	})
	if err != nil {
		t.Fatal(err)
	}
	err = WithTransaction(w.root, scope, func(tx *Transaction) error {
		_, err := GroupIntegrationReview(tx)(w.first)
		if err == nil || !strings.Contains(err.Error(), "plan copy mismatch: "+w.second) {
			t.Fatalf("corrupted second copy should block the first member: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
