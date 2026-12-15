package server

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func v1Board(t *testing.T) string {
	t.Helper()
	return v1BoardWithTarget(t, "")
}

func v1BoardWithTarget(t *testing.T, integrationTarget string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "kanban")
	v1WithStore(t, root, func(tx *board.Tx) error {
		if _, err := tx.NewTask(board.NewTaskInput{Kind: "feature", Slug: "idle", Title: "Idle", Language: "en"}); err != nil {
			return err
		}
		target, err := tx.NewTask(board.NewTaskInput{Kind: "feature", Slug: "busy", Title: "Busy", Language: "en"})
		if err != nil {
			return err
		}
		id := target.Entry.TaskID
		text := strings.ReplaceAll(target.Text, "<FILL_IN>", "filled")
		if integrationTarget != "" {
			text = strings.Replace(text, "- RESULT:", "- INTEGRATION_TARGET: "+integrationTarget+"\n- RESULT:", 1)
		}
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
		if err := tx.UpdateDocumentFull(id, board.UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: target.Revision}); err != nil {
			return err
		}
		if _, err := tx.MoveTask(id, "todo", board.MoveOptions{}); err != nil {
			return err
		}
		_, err = tx.MoveTask(id, "working", board.MoveOptions{Owner: "claude"})
		return err
	})
	return root
}

func TestImportFillsAnEmptyProjectAndKeepsTheSource(t *testing.T) {
	source := v1BoardWithTarget(t, "release/v2")
	_, before, err := snapshotTree(source)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s, h := openTest(t, dir, nil)
	defer h.Close()
	defer s.Close()
	result, err := s.Import("demo", "git@example.invalid:demo.git", source)
	if err != nil || result.Tasks != 2 || result.Existing {
		t.Fatalf("import: %+v %v", result, err)
	}
	if _, after, _ := snapshotTree(source); after != before {
		t.Fatal("the source board must stay byte-identical")
	}
	again, err := s.Import("demo", "git@example.invalid:demo.git", source)
	if err != nil || !again.Existing || again.Snapshot != result.Snapshot {
		t.Fatalf("the same snapshot imports once: %+v %v", again, err)
	}

	c, _ := client.New(h.URL, "host-b")
	p := c.Project(result.Project.ID)
	list, err := p.List(t.Context(), "")
	if err != nil || len(list.Tasks) != 2 {
		t.Fatalf("imported tasks: %+v %v", list, err)
	}
	var busy string
	for _, task := range list.Tasks {
		if task.State == "working" {
			busy = task.TaskID
		}
	}
	shown, err := p.Show(t.Context(), busy)
	if err != nil || shown.Claim != nil {
		t.Fatalf("an imported working card has no claim: %+v %v", shown.Claim, err)
	}
	if target, err := board.IntegrationTargetOf(shown.Text); err != nil || target != "release/v2" {
		t.Fatalf("imported card target = %q: %v", target, err)
	}
	_, err = p.Move(t.Context(), "", busy, api.Move{State: "done", Result: "completed"}, nil)
	expectServerCode(t, err, api.CodeLeaseInvalid)
	g, err := p.Takeover(t.Context(), "", busy, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-b", Owner: "codex", Decision: "user:migration"})
	if err != nil || g.Claim.Generation != 1 {
		t.Fatalf("an imported working card is taken over from generation 0: %+v %v", g.Claim, err)
	}
}

func TestImportRefusesASecondInstance(t *testing.T) {
	dir := t.TempDir()
	s, h := openTest(t, dir, nil)
	defer h.Close()
	defer s.Close()
	if _, err := Open(Options{DataDir: dir}); err == nil {
		t.Fatal("an import must not run beside a serving instance")
	}
}

func expectServerCode(t *testing.T, err error, code string) {
	t.Helper()
	if !api.IsCode(err, code) {
		t.Fatalf("want %s, got %v", code, err)
	}
}
