package server

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func TestMemberReceiptReferencesItsImmutableConfirmation(t *testing.T) {
	st, err := board.OpenStore(filepath.Join(t.TempDir(), board.ProjectStoreFilename))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &project{store: st}
	const id, generation = "20261209-saved-receipt-task", 4
	const target = "refs/heads/v2"
	member := api.IntegrationMember{TaskID: id, Revision: 2, Generation: generation, DeliveryCommit: strings.Repeat("a", 40)}
	original := api.Integration{ID: api.IntegrationID(target), Revision: 12, Generation: 3, Phase: "integrated", ObservedTarget: member.DeliveryCommit,
		Request: api.IntegrationRequest{TargetRef: target, ExecutionID: "old-integration", Purpose: "deliver", Members: []api.IntegrationMember{member}}}
	hash, err := payloadDigest(original)
	if err != nil {
		t.Fatal(err)
	}
	ref := integrationReceiptRef{Digest: hash, TargetRef: target, ExecutionID: original.Request.ExecutionID, Generation: original.Generation, Revision: original.Revision}
	link := memberReceiptLink{Receipt: &ref}
	store := func(name string, v any) {
		t.Helper()
		if err := p.writeTx(t.Context(), func(tx *board.Tx) error {
			return p.putServiceJSON(tx, name, v)
		}); err != nil {
			t.Fatal(err)
		}
	}
	receipt := taskIntegrationName(id, generation)
	check := func(valid bool) {
		t.Helper()
		var got api.Integration
		var found bool
		var readErr error
		if err := p.readTx(t.Context(), func(r *board.ReadTx) error {
			got, found, readErr = p.readMemberReceiptTx(r, id, generation)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !found || valid && (readErr != nil || !reflect.DeepEqual(got, original)) || !valid && !api.IsCode(readErr, api.CodeEvidenceIncomplete) {
			t.Fatalf("unexpected receipt: found %t, got %+v, error %v", found, got, readErr)
		}
	}
	store(receipt, original)
	check(true)
	store(receipt, link)
	check(false)
	store(ref.name(), original)
	next := original
	next.Request.ExecutionID = "replacement"
	next.Generation++
	store(integrationName(original.ID), integrationRecord{Value: next})
	check(true)
	for _, change := range []func(*api.Integration){
		func(v *api.Integration) { v.Request.ExecutionID = "replacement" },
		func(v *api.Integration) { v.Request.TargetRef = "refs/heads/other" },
		func(v *api.Integration) { v.Revision++ },
		func(v *api.Integration) { v.Generation++ },
		func(v *api.Integration) { v.Request.Members = nil },
		func(v *api.Integration) { v.ObservedTarget = strings.Repeat("b", 40) },
	} {
		changed := original
		change(&changed)
		store(ref.name(), changed)
		check(false)
	}
	store(receipt, memberReceiptLink{})
	check(false)
	store(receipt, link)
	store(ref.name(), original)
	check(true)
}
