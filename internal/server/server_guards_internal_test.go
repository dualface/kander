package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestMemberReceiptReferencesItsImmutableConfirmation(t *testing.T) {
	t.Parallel()
	st, err := board.OpenStore(filepath.Join(FastTempDir(t), board.ProjectStoreFilename))
	testassert.NoErr(t, err)

	t.Cleanup(func() { _ = st.Close() })
	p := &project{store: st}
	const id, generation = "20261209-saved-receipt-task", 4
	const target = "refs/heads/v2"
	member := api.IntegrationMember{TaskID: id, Revision: 2, Generation: generation, DeliveryCommit: strings.Repeat("a", 40)}
	original := api.Integration{ID: api.IntegrationID(target), Revision: 12, Generation: 3, Phase: "integrated", ObservedTarget: member.DeliveryCommit,
		Request: api.IntegrationRequest{TargetRef: target, ExecutionID: "old-integration", Purpose: "deliver", Members: []api.IntegrationMember{member}}}
	hash, err := payloadDigest(original)
	testassert.NoErr(t, err)

	ref := integrationReceiptRef{Digest: hash, TargetRef: target, ExecutionID: original.Request.ExecutionID, Generation: original.Generation, Revision: original.Revision}
	link := memberReceiptLink{Receipt: &ref}
	store := func(name string, v any) {
		t.Helper()
		testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
			return p.putServiceJSON(tx, name, v)
		}))
	}
	receipt := taskIntegrationName(id, generation)
	check := func(valid bool) {
		t.Helper()
		var got api.Integration
		var found bool
		var readErr error
		testassert.NoErr(t, p.readTx(t.Context(), func(r *board.ReadTx) error {
			got, found, readErr = p.readMemberReceiptTx(r, id, generation)
			return nil
		}))
		testassert.False(t, !found || valid && (readErr != nil || !reflect.DeepEqual(got, original)) || !valid && !api.IsCode(readErr, api.CodeEvidenceIncomplete), "unexpected receipt: found %t, got %+v, error %v", found, got, readErr)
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

func openReceiptUnitProject(t *testing.T) *project {
	t.Helper()
	dir := FastTempDir(t)
	store, err := board.OpenStore(filepath.Join(dir, board.ProjectStoreFilename))
	testassert.NoErr(t, err)

	t.Cleanup(func() { _ = store.Close() })
	return &project{root: dir, store: store}
}

func TestFinishPreservesTheResponseCommittedByTheDomainTransaction(t *testing.T) {
	t.Parallel()
	p := openReceiptUnitProject(t)
	pending := receipt{Key: "operation", Operation: "producer", Digest: "request-digest", Status: receiptPending}
	committed := pending
	committed.Status, committed.HTTP, committed.Body = receiptDone, http.StatusOK, json.RawMessage(`{"revision":12,"observed_at":"committed-time"}`)
	at := receiptScope{key: pending.Key}.receipt(pending.Operation)
	testassert.NoErr(t, p.writeReceipt(at, committed))

	out := p.finish(at, pending, outcome{status: http.StatusOK, body: map[string]any{"revision": 12, "observed_at": "later-time"}})
	testassert.False(t, out.err != nil || out.status != http.StatusOK, "finish: %+v", out)

	raw, ok := out.body.(json.RawMessage)
	testassert.False(t, !ok || string(raw) != string(committed.Body), "transaction result was replaced: %s", raw)

	stored, found, err := p.readReceipt(at.key())
	testassert.False(t, err != nil || !found || string(stored.Body) != string(committed.Body), "committed response was rewritten: %+v %v", stored, err)
}

func TestPendingBoardRecoveryDoesNotPoisonTheOperationReceipt(t *testing.T) {
	t.Parallel()
	p := openReceiptUnitProject(t)
	original := receipt{Schema: receiptSchema, Key: "pending-operation", Operation: "new", Digest: "original-digest", Status: receiptPending}
	at := receiptScope{key: original.Key}.receipt(original.Operation)
	testassert.NoErr(t, p.writeReceipt(at, original))

	out := p.finish(at, original, outcome{err: &board.Error{Code: "board.transaction_pending", Message: "recovery required"}})
	testassert.False(t, out.err == nil || asAPIError(out.err).Code != api.CodeNotReady || asAPIError(out.err).Status != http.StatusServiceUnavailable, "pending recovery was cached as a domain rejection: %+v", out)

	after, found, err := p.readReceipt(at.key())
	testassert.False(t, err != nil || !found || !reflect.DeepEqual(original, after), "pending receipt changed: %+v %v", after, err)
}

func scopedReceiptPath(operation, key, token string) string {
	return receiptScope{key: key, holder: holderDigest(holder{token: token})}.receipt(operation).key()
}

func TestRequestShapeAcceptsAndRefuses(t *testing.T) {
	t.Parallel()
	valid := func(kind string) api.NewCollabRequest {
		return api.NewCollabRequest{Kind: kind, Message: "hello", FromClient: "host-a"}
	}
	cases := []struct {
		name    string
		input   api.NewCollabRequest
		refused string
	}{
		{"note", valid(api.RequestNote), ""},
		{"review", valid(api.RequestReview), ""},
		{"stop", valid(api.RequestStop), ""},
		{"retired fix", valid("fix"), `unknown request kind "fix"`},
		{"retired sync", valid("sync"), `unknown request kind "sync"`},
		{"retired wrap-up", valid("wrap-up"), `unknown request kind "wrap-up"`},
		{"unknown kind", valid("surprise"), `unknown request kind "surprise"`},
		{"empty message", api.NewCollabRequest{Kind: api.RequestNote, Message: " \t\n", FromClient: "host-a"}, "request needs a message"},
		{"long message", api.NewCollabRequest{Kind: api.RequestNote, Message: strings.Repeat("a", api.MaxRequestMessage+1), FromClient: "host-a"}, "request message exceeds 64 KiB"},
		{"bad client", api.NewCollabRequest{Kind: api.RequestNote, Message: "hello", FromClient: "bad client"}, "request needs a valid client identity"},
	}
	for _, tc := range cases {
		err := checkRequestShape(tc.input)
		if tc.refused == "" {
			testassert.CheckNoErr(t, err, "%s: refused: %v", tc.name, err)

			continue
		}
		if !api.IsCode(err, api.CodeInvalidRequest) {
			t.Errorf("%s: want invalid_request, got %v", tc.name, err)
			continue
		}
		var failure *api.Error
		testassert.CheckFalse(t, !errors.As(err, &failure) || failure.Message != tc.refused, "%s: message %v, want %q", tc.name, err, tc.refused)
		testassert.CheckNotContains(t, failure.Message, "request needs kind, client and a message", "%s: refused with the legacy combined message", tc.name)
	}
}
