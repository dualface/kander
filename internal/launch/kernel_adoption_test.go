package launch

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientadoption"
)

// Refuse the first occurrence only. The retry must reconstruct a safe
// starting point from the completed writes of the original attempt.
func refuseAdoptionStep(t *testing.T, target clientadoption.Event) {
	t.Helper()
	previous := stepAdoption
	rejected := false
	stepAdoption = func(s clientadoption.State, e clientadoption.Event, p clientadoption.Params) (clientadoption.State, bool) {
		if !rejected && reflect.TypeOf(e) == reflect.TypeOf(target) {
			rejected = true
			return s, false
		}
		return previous(s, e, p)
	}
	t.Cleanup(func() {
		stepAdoption = previous
		if !rejected {
			t.Errorf("did not reach %T", target)
		}
	})
}

func TestRemoteAdoptionKernelRefusalPreservesRepairPrefix(t *testing.T) {
	const reference = "retry-kernel"
	const repaired = "codex " + reference
	for _, tc := range []struct {
		event                      clientadoption.Event
		marker, server, credential string
	}{
		{clientadoption.PaneMarker{}, "", "codex", "codex"},
		{clientadoption.ServerSession{}, reference, "codex", "codex"},
		{clientadoption.LocalCredential{}, reference, repaired, "codex"},
		{clientadoption.Recheck{}, reference, repaired, repaired},
		{clientadoption.ServerAdopt{}, reference, repaired, repaired},
	} {
		t.Run(reflect.TypeOf(tc.event).Name(), func(t *testing.T) {
			f := setupPaneAdoption(t, "", "codex", false)
			f.rollout(t, reference)
			refuseAdoptionStep(t, tc.event)
			if code, _, _ := runTestAdoption(f.task); code == 0 {
				t.Fatal("adoption bypassed a refusal")
			}
			f.assertMarker(t, tc.marker, tc.marker != "")
			state, credential := adoptionState(t, f.service, f.task)
			if state.Record.Status != board.ExecutionUnresolved || state.Record.Session != tc.server || credential.Session != tc.credential {
				t.Fatalf("unexpected repair prefix: status %s, server %q, credential %q", state.Record.Status, state.Record.Session, credential.Session)
			}
			if tc.marker != "" {
				requireRetryAdoption(t, f, reference)
				return
			}
			if code, _, errOut := runTestAdoption(f.task); code != 0 {
				t.Fatalf("fresh retry failed: %s", errOut)
			}
			f.assertMarker(t, reference, true)
		})
	}
}

func frozenRecovery(t *testing.T, phase string, edit func(*coordinatorRecoveryCall)) (*remote.Session, *retryRecoveryService, board.CoordinatorRecover, remote.LocalAction) {
	t.Helper()
	service := &retryRecoveryService{}
	session := &remote.Session{Home: t.TempDir(), Project: service}
	request := board.CoordinatorRecover{GroupID: "test-group", Member: "test-task"}
	journal, _, err := session.BeginAction("coordinator-recover", request)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	journal.Value.Phase = phase
	if edit != nil {
		call := coordinatorRecoveryCall{Schema: 1, Key: "original", Input: api.GroupRecover{Request: request}}
		edit(&call)
		journal.Value.Result, err = json.Marshal(call)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := journal.Save(); err != nil {
		t.Fatal(err)
	}
	return session, service, request, journal.Value
}

func TestRemoteGroupRecoveryDamagedReceiptRefusesReplay(t *testing.T) {
	for _, tc := range []struct {
		name, phase string
		edit        func(*coordinatorRecoveryCall)
	}{
		{"missing frozen call", "pending", nil},
		{"missing result", "complete", func(*coordinatorRecoveryCall) {}},
		{"result before completion", "pending", func(c *coordinatorRecoveryCall) { c.Result = &board.CoordinatorCheckpoint{} }},
		{"foreign execution", "pending", func(c *coordinatorRecoveryCall) { c.Input.Lost = &api.RecoveryLease{ExecutionID: "other"} }},
		{"changed member", "failed", func(c *coordinatorRecoveryCall) { c.Input.Request.Member = "other" }},
		{"unexpected phase", "unresolved", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, service, request, before := frozenRecovery(t, tc.phase, tc.edit)
			if _, err := recoverRemoteCoordinatorMember(t.Context(), session, request); err == nil {
				t.Fatal("accepted damaged receipt")
			}
			after, found, err := session.PeekAction("coordinator-recover", request)
			if err != nil || !found || !reflect.DeepEqual(before, after) || len(service.keys) > 0 {
				t.Fatalf("replayed or overwrote damaged receipt: phase=%q keys=%v err=%v", after.Phase, service.keys, err)
			}
		})
	}
}

func TestRemoteGroupRecoveryRefusalKeepsOriginalKey(t *testing.T) {
	for _, event := range []clientadoption.Event{clientadoption.Dispatch{}, clientadoption.Outcome{}} {
		t.Run(reflect.TypeOf(event).Name(), func(t *testing.T) {
			session, service, request, before := frozenRecovery(t, "pending", func(*coordinatorRecoveryCall) {})
			refuseAdoptionStep(t, event)
			if _, err := recoverRemoteCoordinatorMember(t.Context(), session, request); err == nil {
				t.Fatal("recovery bypassed refusal")
			}
			after, found, err := session.PeekAction("coordinator-recover", request)
			var expected []string
			if _, sent := event.(clientadoption.Outcome); sent {
				expected = []string{"original"}
			}
			if err != nil || !found || !reflect.DeepEqual(before, after) || !slices.Equal(service.keys, expected) {
				t.Fatalf("wrong refusal cut: phase=%q keys=%v err=%v", after.Phase, service.keys, err)
			}
			for range 2 {
				if _, err := recoverRemoteCoordinatorMember(t.Context(), session, request); err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(service.keys, append(expected, "original")) {
				t.Fatalf("retry keys=%v", service.keys)
			}
		})
	}
}
