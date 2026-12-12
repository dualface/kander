package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/api"
	checks "github.com/dualface/kander/v2/internal/statemachine/clientpublicationchecks"
	route "github.com/dualface/kander/v2/internal/statemachine/clientpublicationroute"
)

func publicationKernelSession(t *testing.T) *Session {
	t.Helper()
	return &Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "project"}}
}

func TestClientPublicationHistoryCapacityAndRecovery(t *testing.T) {
	s := publicationKernelSession(t)
	raw := json.RawMessage(`{"run":"r"}`)
	path, err := s.historyPath("review-assign", raw)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 255)
	for i := range ids {
		ids[i] = fmt.Sprintf("review-%03d", i)
	}
	seed := func(raw []byte) {
		t.Helper()
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.Marshal(ids)
	seed(data)
	appendID := func(id string) ([]string, error) {
		return s.publicationHistory("review-assign", "review-assign", raw, id)
	}
	// Two writers contend for the last slot. Exactly one may append.
	results := make(chan error, 2)
	for _, id := range []string{"review-a", "review-b"} {
		go func() { _, err := appendID(id); results <- err }()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatalf("last slot granted incorrectly: %v %v", first, second)
	}
	full, err := appendID("")
	if err != nil || len(full) != 256 || !slices.Equal(full[:255], ids) {
		t.Fatalf("history len=%d err=%v", len(full), err)
	}
	if got, err := appendID(full[255]); err != nil || !slices.Equal(got, full) {
		t.Fatalf("failed to retry at capacity: %v", err)
	}
	fullBytes, _ := json.Marshal(full)
	overflow, _ := json.Marshal(append(full, "too-many"))
	for _, bad := range [][]byte{fullBytes, overflow, []byte("[invalid")} {
		seed(bad)
		if _, err := appendID("review-new"); err == nil {
			t.Fatal("accepted malformed or overfull history")
		}
		if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, bad) {
			t.Fatalf("refusal rewrote history: %v", err)
		}
	}
	if _, err := publicationDecision(checks.History{Locked: false, Valid: true, Add: true}); err == nil {
		t.Fatal("accepted unlocked append")
	}
}

func TestClientPublicationMaterialConflictPreservesFirstFile(t *testing.T) {
	s := publicationKernelSession(t)
	raw := json.RawMessage(`{"evidence":{"verified_at":"first","commit":"one"}}`)
	if _, err := s.freezePublicationMaterial("review-close:batch", raw, nil); err != nil {
		t.Fatal(err)
	}
	root, err := s.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(root, "review-material", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("frozen material %v: %v", files, err)
	}
	conflict := []byte(`{"evidence":{"commit":"other"}}`)
	if err := os.WriteFile(files[0], conflict, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.freezePublicationMaterial("review-close:batch", raw, nil); err == nil {
		t.Fatal("accepted mismatched frozen material")
	}
	if got, err := os.ReadFile(files[0]); err != nil || !bytes.Equal(got, conflict) {
		t.Fatalf("conflict changed material: %s %v", got, err)
	}
}

func TestClientPublicationRoutesCannotCross(t *testing.T) {
	for _, first := range []route.Event{route.Single{Direct: true}, route.Single{Disposition: true, Coordinator: true}, route.Replay{}, route.Choose{Coordinator: true}} {
		flow := newPublicationFlow()
		if err := flow.advance(first); err != nil {
			t.Fatal(err)
		}
		original := flow.state
		for _, event := range []route.Event{route.Replay{}, route.Choose{}, route.Freeze{}, route.Record{}, route.Prepare{}, route.Member{}} {
			if err := flow.advance(event); err == nil || flow.state != original {
				t.Fatalf("%T changed terminal phase %v", event, original.Phase)
			}
		}
	}
}

// A stale approval on the first member cannot be masked by a valid approval
// on the final member. On retry, a previous request counts until superseded.
type publicationApprovalStub struct {
	ProjectService
	requests []api.CollabRequest
}

func (s *publicationApprovalStub) Show(_ context.Context, id string) (api.Task, error) {
	return api.Task{TaskID: id, State: "working", Revision: 2, Claim: &api.ClaimView{Generation: 3, Status: api.ClaimActive}}, nil
}
func (s *publicationApprovalStub) Publication(context.Context, string) (api.Publication, error) {
	return api.Publication{}, &api.Error{Code: api.CodeNotFound}
}
func (s *publicationApprovalStub) PreparePublication(_ context.Context, p api.PublicationPrepare) (api.Publication, error) {
	approvals := map[string]api.PublicationApproval{}
	for i, member := range p.Members {
		a := api.PublicationApproval{TaskID: member.TaskID, Generation: member.Generation, Revision: member.Revision, Digest: "digest"}
		if i == 0 {
			a.Generation--
		}
		approvals[member.TaskID] = a
	}
	return api.Publication{PublicationPrepare: p, Approvals: approvals, Digest: "digest"}, nil
}
func (s *publicationApprovalStub) Requests(context.Context, string) ([]api.CollabRequest, error) {
	return s.requests, nil
}
func (s *publicationApprovalStub) CreateRequest(_ context.Context, _, _ string, r api.NewCollabRequest) (api.CollabRequest, error) {
	v := api.CollabRequest{Kind: r.Kind, Message: r.Message, TargetGeneration: r.TargetGeneration}
	s.requests = append(s.requests, v)
	return v, nil
}

func TestClientPublicationStaleApprovalRemainsPending(t *testing.T) {
	t.Setenv(EnvExecutionID, "")
	s := publicationKernelSession(t)
	stub := &publicationApprovalStub{}
	s.Project = stub
	for i, want := range []int{1, 1, 2} {
		if i == 2 {
			stub.requests[0].Status = api.RequestSuperseded
		}
		proof, err := s.ReviewAuthority(t.Context(), "review-assign", map[string]string{"run": "r"}, []string{"member-a", "member-b"})
		var pending *ConfirmationPending
		if proof != nil || !errors.As(err, &pending) || len(stub.requests) != want {
			t.Fatalf("retry %d: proof=%+v err=%v requests=%d", i, proof, err, len(stub.requests))
		}
	}
}
