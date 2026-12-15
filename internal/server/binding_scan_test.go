package server

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func TestLocalBindingCheckpointReadFailureRemainsFatal(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	p := f.policyProject()
	const group = "20261130-binding-group"
	task, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "member", Title: "Member", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(task.Text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	if _, err := f.project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.writeTx(t.Context(), func(tx *board.Tx) error {
		_, err := tx.ClaimCoordinatorFull(board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "coordinator-test", Basis: "test", Members: []string{task.TaskID}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.writeTx(t.Context(), func(tx *board.Tx) error {
		return tx.PutDocumentNoBump(task.TaskID, "spec.md", []byte{0xff})
	}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"", "local"} {
		_, _, err := f.srv.register(api.RegisterProject{Name: "golf", Local: api.LocalRemote("client", strings.Repeat("a", 64)), Mode: mode})
		if err == nil {
			t.Fatalf("mode %q ignored unreadable checkpoint member", mode)
		}
		if !strings.Contains(err.Error(), group) || !strings.Contains(err.Error(), task.TaskID) {
			t.Fatalf("member failure lost its identity: %v", err)
		}
		if p.info.Remote != "" {
			t.Fatalf("mode %q bound project despite member error: %s", mode, p.info.Remote)
		}
	}
}
