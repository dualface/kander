package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func v1Board(t *testing.T) string {
	t.Helper()
	return v1BoardWithTarget(t, "")
}

func v1BoardWithTarget(t *testing.T, integrationTarget string) string {
	t.Helper()
	return v1BoardIn(t, FastTempDir(t), integrationTarget)
}

func v1BoardIn(t *testing.T, base, integrationTarget string) string {
	t.Helper()
	root := filepath.Join(base, "kanban")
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
	t.Parallel()
	source := v1BoardWithTarget(t, "release/v2")
	_, before, err := snapshotTree(source)
	testassert.NoErr(t, err)

	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer h.Close()
	defer s.Close()
	result, err := s.Import("demo", "git@example.invalid:demo.git", source)
	testassert.False(t, err != nil || result.Tasks != 2 || result.Existing, "import: %+v %v", result, err)

	if _, after, _ := snapshotTree(source); after != before {
		t.Fatal("the source board must stay byte-identical")
	}
	again, err := s.Import("demo", "git@example.invalid:demo.git", source)
	testassert.False(t, err != nil || !again.Existing || again.Snapshot != result.Snapshot, "the same snapshot imports once: %+v %v", again, err)

	c, _ := client.New(h.URL, "host-b")
	p := c.Project(result.Project.ID)
	list, err := p.List(t.Context(), "")
	testassert.False(t, err != nil || len(list.Tasks) != 2, "imported tasks: %+v %v", list, err)

	var busy string
	for _, task := range list.Tasks {
		if task.State == "working" {
			busy = task.TaskID
		}
	}
	shown, err := p.Show(t.Context(), busy)
	testassert.False(t, err != nil || shown.Claim != nil, "an imported working card has no claim: %+v %v", shown.Claim, err)

	if target, err := board.IntegrationTargetOf(shown.Text); err != nil || target != "release/v2" {
		t.Fatalf("imported card target = %q: %v", target, err)
	}
	_, err = p.Move(t.Context(), "", busy, api.Move{State: "done", Result: "completed"}, nil)
	expectServerCode(t, err, api.CodeLeaseInvalid)
	g, err := p.Takeover(t.Context(), "", busy, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-b", Owner: "codex", Decision: "user:migration"})
	testassert.False(t, err != nil || g.Claim.Generation != 1, "an imported working card is taken over from generation 0: %+v %v", g.Claim, err)
}

func TestImportRefusesASecondInstance(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer h.Close()
	defer s.Close()
	testassert.Err(t, testassert.ErrOf(Open(Options{DataDir: dir})), "an import must not run beside a serving instance")
}

func expectServerCode(t *testing.T, err error, code string) {
	t.Helper()
	expectCode(t, err, code)
}

func TestImportSnapshotPreservesFilesWhileTheSourceLockIsHeld(t *testing.T) {
	t.Parallel()
	root := FastTempDir(t)
	v1InitDir(t, root)
	lockDir := filepath.Join(root, ".kander", "locks")
	testassert.NoErr(t, os.MkdirAll(lockDir, 0o700))

	boardLockPath := filepath.Join(lockDir, "board.lock")
	testassert.NoErr(t, os.WriteFile(boardLockPath, nil, 0o600))

	const other = ".kander/locks/evidence.lock"
	testassert.NoErr(t, fs.WriteTextAtomic(root, filepath.Join(root, filepath.FromSlash(other)), "original bytes\n", false))

	before, digest, err := snapshotTree(root)
	testassert.NoErr(t, err)

	f, err := fs.OpenLockFile(root, boardLockPath)
	testassert.NoErr(t, err)

	defer func() { _ = f.Close() }()
	lock, err := fs.LockExclusive(f)
	testassert.NoErr(t, err)

	defer func() { _ = lock.Unlock() }()
	after, actual, err := snapshotTree(root)
	testassert.NoErr(t, err)
	testassert.False(t, actual != digest || !slices.Equal(after, before) || !slices.Contains(after, ".kander/locks/board.lock"), "locked snapshot lost a file or changed its digest: %v", after)

	for rel, expected := range map[string]string{".kander/locks/board.lock": "", other: "original bytes\n"} {
		data, err := fs.ReadRegularFile(root, filepath.Join(root, filepath.FromSlash(rel)))
		testassert.False(t, err != nil || string(data) != expected, "copy %s while locked: %q %v", rel, data, err)
	}
}
