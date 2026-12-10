package server

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/importpublication"
)

// TestImportPublicationShellRefinesKernel checks ValidateIntent (Schema 1 and
// Schema 2), DecideStep across cuts, recorded-checkpoint replay, and
// settleFailedImport refinement against the generated importpublication kernel.
func TestImportPublicationShellRefinesKernel(t *testing.T) {
	digestA := strings.Repeat("a", 64)
	digestB := strings.Repeat("b", 64)
	digestC := strings.Repeat("c", 64)
	baseRec := importRecord{Snapshot: digestA, Source: "/tmp/src", Files: 2, Tasks: 2, AddedTasks: 1, ImportedAt: time.Now().UTC()}

	t.Run("validate-intent-schema1-and-schema2", func(t *testing.T) {
		cases := []struct {
			name    string
			pending importPublication
			wantOK  bool
		}{
			{"schema1 explicit staged", importPublication{Schema: 1, Record: baseRec, EmptyDigest: digestB, StagedDigest: digestC}, true},
			{"schema1 omitted staged fallback", importPublication{Schema: 1, Record: baseRec, EmptyDigest: digestB, StagedDigest: ""}, true},
			{"schema1 invalid empty digest", importPublication{Schema: 1, Record: baseRec, EmptyDigest: "bad", StagedDigest: digestC}, false},
			{"schema2 valid", importPublication{Schema: 2, Record: baseRec, TargetDigest: digestB, StagedDigest: digestC}, true},
			{"schema2 missing staged", importPublication{Schema: 2, Record: baseRec, TargetDigest: digestB, StagedDigest: ""}, false},
			{"schema2 invalid target", importPublication{Schema: 2, Record: baseRec, TargetDigest: "UPPER", StagedDigest: digestC}, false},
			{"unknown schema 3", importPublication{Schema: 3, Record: baseRec, TargetDigest: digestB, StagedDigest: digestC}, false},
			{"added exceeds tasks", importPublication{Schema: 2, Record: importRecord{Snapshot: digestA, Source: "/tmp/src", Files: 1, Tasks: 1, AddedTasks: 2}, TargetDigest: digestB, StagedDigest: digestC}, false},
			{"empty source", importPublication{Schema: 2, Record: importRecord{Snapshot: digestA, Source: "", Files: 1, Tasks: 1, AddedTasks: 1}, TargetDigest: digestB, StagedDigest: digestC}, false},
		}
		for _, tc := range cases {
			got := validateImportPublicationIntent(tc.pending)
			if got != tc.wantOK {
				t.Fatalf("%s: validateImportPublicationIntent=%v, want %v", tc.name, got, tc.wantOK)
			}
			action := decideImportPublicationStep(importPubProjection{intentPresent: true, intentValid: got, board: importpublication.BoardStateTarget, staging: importpublication.StagingStateStaged})
			if !tc.wantOK && action != importpublication.PubActionRejectInvalidIntent {
				t.Fatalf("%s: invalid intent action=%v, want RejectInvalidIntent", tc.name, action)
			}
		}
	})

	t.Run("recorded-checkpoint-fires-on-replay", func(t *testing.T) {
		target, _ := newImportFixture(t, "existing")
		source, _ := newImportFixture(t, "incoming")
		dir := t.TempDir()
		s, err := Open(Options{DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		p, _ := importProject(t, s, target)
		s.importFault = func(step string) error {
			if step == "recorded" {
				return errImportCrash
			}
			return nil
		}
		if _, err := s.Import("demo", "", source); !errors.Is(err, errImportCrash) {
			t.Fatalf("first crash: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		// Replay directly via publishImport with a fault hook that verifies
		// the "recorded" checkpoint still fires even though the receipt exists.
		var pending importPublication
		found, err := readJSON(p.root, filepath.Join("control", "import-pending.json"), &pending)
		if err != nil || !found {
			t.Fatalf("pending intent missing: found=%v err=%v", found, err)
		}
		probeServer := &Server{}
		probe := &project{server: probeServer, root: p.root, board: p.board}
		proj, err := probe.observeImportPublication(pending)
		if err != nil {
			t.Fatal(err)
		}
		if got := decideImportPublicationStep(proj); got != importpublication.PubActionRemoveBackup {
			t.Fatalf("at recorded cut: action=%v, want RemoveBackup", got)
		}
		recordedSeen := false
		sentinel := errors.New("stop-at-recorded-replay")
		probeServer.importFault = func(step string) error {
			if step == "recorded" {
				recordedSeen = true
				return sentinel
			}
			return nil
		}
		if err := probe.publishImport(pending); !errors.Is(err, sentinel) || !recordedSeen {
			t.Fatalf("recorded checkpoint did not fire on replay: seen=%v err=%v", recordedSeen, err)
		}
		// Backup and intent must still exist because checkpoint failed before cleanup.
		if _, err := os.Lstat(filepath.Join(p.root, "board.before-import")); err != nil {
			t.Fatalf("backup removed before recorded checkpoint: %v", err)
		}
		probeServer.importFault = nil
		if err := probe.publishImport(pending); err != nil {
			t.Fatalf("clean replay failed: %v", err)
		}
	})

	t.Run("settle-failure-refinement", func(t *testing.T) {
		// 1. Simulated crash -> LeaveForStartup (importBroken stays false).
		s, err := Open(Options{DataDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		source, _ := newImportFixture(t, "base")
		p, _ := importProject(t, s, source)
		if got := decideImportSettleFailure(true, false, true, false); got != importpublication.SettleActionLeaveForStartup {
			t.Fatalf("simulated crash action=%v", got)
		}
		if err := p.settleFailedImport(errImportCrash); !errors.Is(err, errImportCrash) || p.importBroken {
			t.Fatalf("simulated crash: err=%v broken=%v", err, p.importBroken)
		}

		// 2. Failure before intent -> DiscardStaging (removes board.import, not broken).
		writeImportFixture(t, filepath.Join(p.root, "board.import"), "leftover.txt", "x")
		if got := decideImportSettleFailure(false, false, false, false); got != importpublication.SettleActionDiscardStaging {
			t.Fatalf("pre-intent action=%v", got)
		}
		cause := errors.New("stage failure")
		if err := p.settleFailedImport(cause); !errors.Is(err, cause) || p.importBroken {
			t.Fatalf("pre-intent settle: err=%v broken=%v", err, p.importBroken)
		}
		if _, err := os.Lstat(filepath.Join(p.root, "board.import")); !os.IsNotExist(err) {
			t.Fatalf("board.import was not discarded: %v", err)
		}

		// 3. Unreadable intent -> MarkBroken and lockBoard returns CodeNotReady.
		if err := os.WriteFile(filepath.Join(p.root, "control", "import-pending.json"), []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := decideImportSettleFailure(false, true, false, false); got != importpublication.SettleActionMarkBroken {
			t.Fatalf("readErr action=%v", got)
		}
		if err := p.settleFailedImport(cause); err == nil || !p.importBroken {
			t.Fatalf("corrupt intent settle: err=%v broken=%v", err, p.importBroken)
		}
		if err := p.lockBoard(); !api.IsCode(err, api.CodeNotReady) {
			t.Fatalf("lockBoard on broken import=%v, want CodeNotReady", err)
		}

		// 4. Recoverable intent -> MarkRecovered (recovers in process, not broken).
		p.importBroken = false
		if err := os.Remove(filepath.Join(p.root, "control", "import-pending.json")); err != nil {
			t.Fatal(err)
		}
		source2, added := newImportFixture(t, "recover-inproc")
		s.importFault = func(step string) error {
			if step == "prepared" {
				return errors.New("transient publish error")
			}
			return nil
		}
		if _, err := s.Import("demo", "", source2); err == nil {
			t.Fatal("expected transient publish error")
		}
		// publishImport ran inside settleFailedImport, which succeeded!
		if p.importBroken {
			t.Fatal("recoverable in-process failure left project marked broken")
		}
		after := scanImportTestTree(t, p.board)
		if _, ok := after.sums["backlog/"+added+"/spec.md"]; !ok {
			t.Fatalf("in-process recovery did not publish %s", added)
		}
	})
}

// TestImportPublicationSchema1Recovery verifies backward-compatible startup
// recovery of Schema 1 intents (EmptyDigest + both omitted and explicit
// StagedDigest) across all cuts and repeated restarts.
func TestImportPublicationSchema1Recovery(t *testing.T) {
	for _, omitStaged := range []bool{true, false} {
		name := "explicit-staged"
		if omitStaged {
			name = "omitted-staged-fallback"
		}
		t.Run(name, func(t *testing.T) {
			source := v1Board(t)
			dir := t.TempDir()
			s, err := Open(Options{DataDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			s.importFault = func(step string) error {
				if step == "prepared" {
					return errImportCrash
				}
				return nil
			}
			if _, err := s.Import("demo", "", source); !errors.Is(err, errImportCrash) {
				t.Fatalf("simulated crash: %v", err)
			}
			info, err := s.projectByName("demo")
			if err != nil {
				t.Fatal(err)
			}
			p, err := s.project(info.ID)
			if err != nil {
				t.Fatal(err)
			}
			// Rewrite control/import-pending.json to Schema 1 format.
			var pending importPublication
			found, err := readJSON(p.root, filepath.Join("control", "import-pending.json"), &pending)
			if err != nil || !found {
				t.Fatalf("read pending: found=%v err=%v", found, err)
			}
			s1 := importPublication{
				Schema:      1,
				Record:      pending.Record,
				EmptyDigest: pending.TargetDigest,
			}
			if omitStaged {
				// In Schema 1 without StagedDigest, stagedDigest() falls back to Record.Snapshot.
				// Make Record.Snapshot equal the actual staged digest so the fixture is consistent.
				s1.Record.Snapshot = pending.StagedDigest
				s1.StagedDigest = ""
			} else {
				s1.StagedDigest = pending.StagedDigest
			}
			if err := writeJSON(p.root, filepath.Join("control", "import-pending.json"), s1); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			// First restart finishes Schema 1 publication; second restart is a clean no-op.
			for restart := range 2 {
				reopened, err := Open(Options{DataDir: dir})
				if err != nil {
					t.Fatalf("restart %d: %v", restart, err)
				}
				var rec importRecord
				ok, err := readJSON(p.root, importRecordPath(s1.Record.Snapshot), &rec)
				if err != nil || !ok || rec.Snapshot != s1.Record.Snapshot {
					t.Fatalf("restart %d receipt: ok=%v rec=%+v err=%v", restart, ok, rec, err)
				}
				for _, artifact := range []string{"board.import", "board.before-import", filepath.Join("control", "import-pending.json")} {
					if _, err := os.Lstat(filepath.Join(p.root, artifact)); !os.IsNotExist(err) {
						t.Fatalf("restart %d leftover %s: %v", restart, artifact, err)
					}
				}
				if err := reopened.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}

	t.Run("omitted-staged-same-digest-fast-path", func(t *testing.T) {
		emptySrc := filepath.Join(t.TempDir(), "kanban")
		if err := board.InitStorage(emptySrc); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		s, err := Open(Options{DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		s.importFault = func(step string) error {
			if step == "prepared" {
				return errImportCrash
			}
			return nil
		}
		if _, err := s.Import("demo", "", emptySrc); !errors.Is(err, errImportCrash) {
			t.Fatalf("simulated crash: %v", err)
		}
		info, err := s.projectByName("demo")
		if err != nil {
			t.Fatal(err)
		}
		p, err := s.project(info.ID)
		if err != nil {
			t.Fatal(err)
		}
		var pending importPublication
		found, err := readJSON(p.root, filepath.Join("control", "import-pending.json"), &pending)
		if err != nil || !found {
			t.Fatalf("read pending: found=%v err=%v", found, err)
		}
		if pending.TargetDigest != pending.StagedDigest {
			t.Fatalf("expected equal empty digests, got %s vs %s", pending.TargetDigest, pending.StagedDigest)
		}
		s1 := importPublication{
			Schema:      1,
			Record:      pending.Record,
			EmptyDigest: pending.TargetDigest,
		}
		s1.Record.Snapshot = pending.StagedDigest
		s1.StagedDigest = ""
		if err := writeJSON(p.root, filepath.Join("control", "import-pending.json"), s1); err != nil {
			t.Fatal(err)
		}
		// Replay through publishImport and prove no backup-renamed or published step runs.
		probeServer := &Server{
			importFault: func(step string) error {
				if step == "backup-renamed" || step == "published" {
					t.Errorf("zero-rename Schema 1 fast path unexpectedly triggered %s", step)
				}
				return nil
			},
		}
		probe := &project{server: probeServer, root: p.root, board: p.board}
		if err := probe.publishImport(s1); err != nil {
			t.Fatalf("Schema 1 same-digest replay failed: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(Options{DataDir: dir})
		if err != nil {
			t.Fatalf("post-recovery reopen: %v", err)
		}
		defer reopened.Close()
		var rec importRecord
		ok, err := readJSON(p.root, importRecordPath(s1.Record.Snapshot), &rec)
		if err != nil || !ok || rec.Snapshot != s1.Record.Snapshot {
			t.Fatalf("receipt: ok=%v rec=%+v err=%v", ok, rec, err)
		}
		for _, artifact := range []string{"board.import", "board.before-import", filepath.Join("control", "import-pending.json")} {
			if _, err := os.Lstat(filepath.Join(p.root, artifact)); !os.IsNotExist(err) {
				t.Fatalf("leftover %s: %v", artifact, err)
			}
		}
	})
}

// TestImportPublicationZeroAddMergeSameDigestRecovery exercises the
// targetDigest == stagedDigest path (zero-addition merge where all incoming
// cards already exist identically on target), including a crash after recorded
// with partial deletion of board.import and idempotent restart convergence.
func TestImportPublicationZeroAddMergeSameDigestRecovery(t *testing.T) {
	source, existingID := newImportFixture(t, "same-card")
	dir := t.TempDir()
	s, err := Open(Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	p, first := importProject(t, s, source)
	before := scanImportTestTree(t, p.board)

	// Add a runtime-only file to source so the source snapshot digest differs
	// from first.Snapshot, while the merged board tree equals targetDigest!
	writeImportFixture(t, source, ".kander/caches/test/new-runtime.json", `{"v":1}`)
	s.importFault = func(step string) error {
		if step == "recorded" {
			return errImportCrash
		}
		return nil
	}
	if _, err := s.Import("demo", "", source); !errors.Is(err, errImportCrash) {
		t.Fatalf("zero-add crash: %v", err)
	}
	// Verify pending intent has TargetDigest == StagedDigest and no backup was created.
	var pending importPublication
	found, err := readJSON(p.root, filepath.Join("control", "import-pending.json"), &pending)
	if err != nil || !found {
		t.Fatalf("pending intent missing: %v %v", found, err)
	}
	if pending.TargetDigest != pending.StagedDigest {
		t.Fatalf("expected targetDigest == stagedDigest, got %s vs %s", pending.TargetDigest, pending.StagedDigest)
	}
	if pending.Record.Snapshot == first.Snapshot {
		t.Fatal("expected distinct snapshot digest for zero-add merge")
	}
	if _, err := os.Lstat(filepath.Join(p.root, "board.before-import")); !os.IsNotExist(err) {
		t.Fatalf("zero-add merge unexpectedly created board.before-import: %v", err)
	}
	// Simulate partial removal of board.import during post-recorded cleanup.
	if err := os.RemoveAll(filepath.Join(p.root, "board.import", "backlog")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen twice: first recovers cleanly from partial board.import, second is idempotent.
	for restart := range 2 {
		reopened, err := Open(Options{DataDir: dir})
		if err != nil {
			t.Fatalf("restart %d: %v", restart, err)
		}
		again, err := reopened.Import("demo", "", source)
		if err != nil || !again.Existing || again.AddedTasks != 0 || len(again.ExistingTasks) != 1 || again.ExistingTasks[0] != existingID {
			t.Fatalf("restart %d replay: %+v %v", restart, again, err)
		}
		if got := scanImportTestTree(t, p.board); got.digest != before.digest {
			t.Fatalf("restart %d board digest changed", restart)
		}
		for _, artifact := range []string{"board.import", "board.before-import", filepath.Join("control", "import-pending.json")} {
			if _, err := os.Lstat(filepath.Join(p.root, artifact)); !os.IsNotExist(err) {
				t.Fatalf("restart %d leftover %s: %v", restart, artifact, err)
			}
		}
		if err := reopened.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// TestImportPublicationRecoveryAcrossAllThreeEntries verifies crash recovery
// across pre-intent and post-intent cuts for offline, loopback online, and
// trusted-network upload import entries.
func TestImportPublicationRecoveryAcrossAllThreeEntries(t *testing.T) {
	entries := []struct {
		name string
		run  func(t *testing.T, s *Server, url, source string) error
	}{
		{"offline", func(t *testing.T, s *Server, _, source string) error {
			_, err := s.Import("demo", "", source)
			return err
		}},
		{"loopback-online", func(t *testing.T, s *Server, url, source string) error {
			_, err := onlineImport(t, s, url, api.ImportRequest{Project: "demo", From: source})
			return err
		}},
		{"upload", func(t *testing.T, _ *Server, url, source string) error {
			_, err := uploadTestBoard(t, url, api.ImportRequest{Project: "demo", From: source})
			return err
		}},
	}
	cuts := []struct {
		name          string
		fault         string
		partialBackup bool
	}{
		{"copied", "copied", false},
		{"backup-renamed", "backup-renamed", false},
		{"published", "published", false},
		{"recorded", "recorded", false},
		{"recorded-partial-backup", "recorded", true},
	}
	for _, entry := range entries {
		for _, cut := range cuts {
			t.Run(entry.name+"/"+cut.name, func(t *testing.T) {
				target, _ := newImportFixture(t, "base")
				source, added := newImportFixture(t, "incoming")
				dir := t.TempDir()
				s, h := openTest(t, dir, nil)
				p, _ := importProject(t, s, target)
				before := scanImportTestTree(t, p.board)
				s.importFault = func(step string) error {
					if step == cut.fault {
						return errImportCrash
					}
					return nil
				}
				if err := entry.run(t, s, h.URL, source); err == nil {
					t.Fatalf("expected interruption at %s", cut.name)
				}
				h.Close()
				if cut.partialBackup {
					// Simulate a crash mid-RemoveAll of board.before-import after recorded.
					if err := os.RemoveAll(filepath.Join(p.root, "board.before-import", "backlog")); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				reopened, err := Open(Options{DataDir: dir})
				if err != nil {
					t.Fatalf("reopen after %s/%s: %v", entry.name, cut.name, err)
				}
				defer reopened.Close()
				after := scanImportTestTree(t, p.board)
				assertOriginalImportFiles(t, before, after)
				_, hasAdded := after.sums["backlog/"+added+"/spec.md"]
				if cut.fault == "copied" {
					// Pre-intent crash must preserve original target and discard staging.
					if hasAdded || after.digest != before.digest {
						t.Fatalf("pre-intent crash changed target board")
					}
				} else if !hasAdded {
					t.Fatalf("post-intent crash at %s did not recover added card %s", cut.name, added)
				}
				for _, artifact := range []string{"board.import", "board.before-import", filepath.Join("control", "import-pending.json")} {
					if _, err := os.Lstat(filepath.Join(p.root, artifact)); !os.IsNotExist(err) {
						t.Fatalf("leftover %s after %s/%s: %v", artifact, entry.name, cut.name, err)
					}
				}
			})
		}
	}
}

// TestImportPublicationFailClosedOnTamperedOrMissingDirs verifies fail-closed
// zero-mutation protection across tampered/missing directories before and after
// recorded, conflicting receipts, and zero-diff tampered staging.
func TestImportPublicationFailClosedOnTamperedOrMissingDirs(t *testing.T) {
	setupCut := func(t *testing.T, cut string, zeroAdd bool) (dir string, pRoot string, addedID string) {
		t.Helper()
		target, _ := newImportFixture(t, "existing")
		var source string
		if zeroAdd {
			source = filepath.Join(t.TempDir(), "kanban")
			if err := os.CopyFS(source, os.DirFS(target)); err != nil {
				t.Fatal(err)
			}
			writeImportFixture(t, source, ".kander/caches/test/zero-add.json", `{"v":1}`)
		} else {
			source, addedID = newImportFixture(t, "incoming")
		}
		dir = t.TempDir()
		s, err := Open(Options{DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		p, _ := importProject(t, s, target)
		s.importFault = func(step string) error {
			if step == cut {
				return errImportCrash
			}
			return nil
		}
		if _, err := s.Import("demo", "", source); !errors.Is(err, errImportCrash) {
			t.Fatalf("setup cut %s: %v", cut, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		return dir, p.root, addedID
	}

	cases := []struct {
		name      string
		cut       string
		zeroAdd   bool
		wantErr   string
		corruptFn func(t *testing.T, pRoot, addedID string)
	}{
		{
			name: "tampered-board-before-recorded", cut: "prepared",
			wantErr: "import destination differs",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				writeImportFixture(t, filepath.Join(pRoot, "board"), "tamper.txt", "corrupted")
			},
		},
		{
			name: "tampered-board-after-recorded", cut: "recorded",
			wantErr: "import destination differs",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				writeImportFixture(t, filepath.Join(pRoot, "board"), "tamper.txt", "corrupted-after-recorded")
			},
		},
		{
			name: "missing-board-after-recorded", cut: "recorded",
			wantErr: "recorded import is missing its published board",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				if err := os.RemoveAll(filepath.Join(pRoot, "board")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "reverted-board-after-recorded", cut: "recorded",
			wantErr: "recorded import is missing its published board",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				if err := os.RemoveAll(filepath.Join(pRoot, "board")); err != nil {
					t.Fatal(err)
				}
				if err := os.CopyFS(filepath.Join(pRoot, "board"), os.DirFS(filepath.Join(pRoot, "board.before-import"))); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "conflicting-receipt", cut: "published",
			wantErr: "import record conflicts with the publication intent",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				var pending importPublication
				if found, err := readJSON(pRoot, filepath.Join("control", "import-pending.json"), &pending); err != nil || !found {
					t.Fatalf("read pending: %v %v", found, err)
				}
				badRec := pending.Record
				badRec.Source = "/different/source"
				if err := writeJSON(pRoot, importRecordPath(pending.Record.Snapshot), badRec); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "tampered-backup-before-recorded", cut: "backup-renamed",
			wantErr: "import backup conflicts with the publication intent",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				writeImportFixture(t, filepath.Join(pRoot, "board.before-import"), "tamper.txt", "bad-backup")
			},
		},
		{
			name: "backup-present-with-unpublished-board", cut: "prepared",
			wantErr: "import backup conflicts with the publication intent",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				if err := os.CopyFS(filepath.Join(pRoot, "board.before-import"), os.DirFS(filepath.Join(pRoot, "board"))); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing-staging-unpublished", cut: "prepared",
			wantErr: "prepared import staging directory is missing",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				if err := os.RemoveAll(filepath.Join(pRoot, "board.import")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "tampered-staging-zero-add-before-recorded", cut: "prepared", zeroAdd: true,
			wantErr: "prepared import staging digest changed",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				writeImportFixture(t, filepath.Join(pRoot, "board.import"), "tamper.txt", "changed")
			},
		},
		{
			name: "missing-both-board-and-backup", cut: "backup-renamed",
			wantErr: "import lost its original board",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				if err := os.RemoveAll(filepath.Join(pRoot, "board.before-import")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "copied-staging-over-board-before-recorded", cut: "prepared",
			wantErr: "import destination differs",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				if err := os.RemoveAll(filepath.Join(pRoot, "board")); err != nil {
					t.Fatal(err)
				}
				if err := os.CopyFS(filepath.Join(pRoot, "board"), os.DirFS(filepath.Join(pRoot, "board.import"))); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing-backup-at-published-before-recorded", cut: "published",
			wantErr: "import backup conflicts",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				if err := os.RemoveAll(filepath.Join(pRoot, "board.before-import")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing-staging-zero-add-before-recorded", cut: "prepared", zeroAdd: true,
			wantErr: "prepared import staging directory is missing",
			corruptFn: func(t *testing.T, pRoot, _ string) {
				if err := os.RemoveAll(filepath.Join(pRoot, "board.import")); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, pRoot, addedID := setupCut(t, tc.cut, tc.zeroAdd)
			tc.corruptFn(t, pRoot, addedID)
			before := dataFiles(t, pRoot)

			// Verify publishImport returns the exact expected rejection error and
			// does zero filesystem mutations.
			var pending importPublication
			found, err := readJSON(pRoot, filepath.Join("control", "import-pending.json"), &pending)
			if err != nil || !found {
				t.Fatalf("read pending: %v %v", found, err)
			}
			srv := waitForUnopenedRetry(t, Options{DataDir: dir}, "demo")
			defer srv.Close()
			if !maps.Equal(before, dataFiles(t, pRoot)) {
				t.Fatalf("%s: failed recovery mutated disk state", tc.name)
			}
			// Directly invoke publishImport on the preserved disk state to assert
			// the exact rejection message from the kernel.
			probe := &project{server: srv, root: pRoot, board: filepath.Join(pRoot, "board")}
			if err := probe.publishImport(pending); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("%s: err=%v, want substring %q", tc.name, err, tc.wantErr)
			}
			if !maps.Equal(before, dataFiles(t, pRoot)) {
				t.Fatalf("%s: direct publishImport rejection mutated disk state", tc.name)
			}
		})
	}
}

// TestImportPublicationNegativeControls verifies that kernel guards flip
// between acceptance/cleanup and rejection on exact boundary toggles.
func TestImportPublicationNegativeControls(t *testing.T) {
	// 1. After recorded, partial backup -> RemoveBackup; before recorded -> RejectBackupConflict.
	afterRec := decideImportPublicationStep(importPubProjection{
		intentPresent: true, intentValid: true,
		board:   importpublication.BoardStateStaged,
		staging: importpublication.StagingStateAbsent,
		backup:  importpublication.BackupStatePartial,
		receipt: importpublication.ReceiptStateMatches,
	})
	beforeRec := decideImportPublicationStep(importPubProjection{
		intentPresent: true, intentValid: true,
		board:   importpublication.BoardStateStaged,
		staging: importpublication.StagingStateAbsent,
		backup:  importpublication.BackupStatePartial,
		receipt: importpublication.ReceiptStateAbsent,
	})
	if afterRec != importpublication.PubActionRemoveBackup || beforeRec != importpublication.PubActionRejectBackupConflict {
		t.Fatalf("backup recorded guard failed: after=%v before=%v", afterRec, beforeRec)
	}

	// 2. Zero-add merge: after recorded, partial staging -> RemoveStaging; before recorded -> RejectStagingDigest.
	afterStg := decideImportPublicationStep(importPubProjection{
		intentPresent: true, intentValid: true, sameDigest: true,
		board:   importpublication.BoardStateStaged,
		staging: importpublication.StagingStatePartial,
		backup:  importpublication.BackupStateAbsent,
		receipt: importpublication.ReceiptStateMatches,
	})
	beforeStg := decideImportPublicationStep(importPubProjection{
		intentPresent: true, intentValid: true, sameDigest: true,
		board:   importpublication.BoardStateStaged,
		staging: importpublication.StagingStatePartial,
		backup:  importpublication.BackupStateAbsent,
		receipt: importpublication.ReceiptStateAbsent,
	})
	if afterStg != importpublication.PubActionRemoveStaging || beforeStg != importpublication.PubActionRejectStagingDigest {
		t.Fatalf("staging recorded guard failed: after=%v before=%v", afterStg, beforeStg)
	}

	// 3. SameDigest guard: board==staged && staging==staged && backup==absent before recorded
	// advances only when SameDigest=true; on distinct-digest imports it is rejected.
	zeroAddWrite := decideImportPublicationStep(importPubProjection{
		intentPresent: true, intentValid: true, sameDigest: true,
		board:   importpublication.BoardStateStaged,
		staging: importpublication.StagingStateStaged,
		backup:  importpublication.BackupStateAbsent,
		receipt: importpublication.ReceiptStateAbsent,
	})
	distinctCopiedBoard := decideImportPublicationStep(importPubProjection{
		intentPresent: true, intentValid: true, sameDigest: false,
		board:   importpublication.BoardStateStaged,
		staging: importpublication.StagingStateStaged,
		backup:  importpublication.BackupStateAbsent,
		receipt: importpublication.ReceiptStateAbsent,
	})
	if zeroAddWrite != importpublication.PubActionWriteRecord || distinctCopiedBoard != importpublication.PubActionRejectBoardDigest {
		t.Fatalf("sameDigest guard failed: zeroAdd=%v distinctCopied=%v", zeroAddWrite, distinctCopiedBoard)
	}

	// 4. Even after recorded, missing or tampered board is still rejected.
	missingBoardAfterRec := decideImportPublicationStep(importPubProjection{
		intentPresent: true, intentValid: true,
		board:   importpublication.BoardStateAbsent,
		staging: importpublication.StagingStateAbsent,
		backup:  importpublication.BackupStatePartial,
		receipt: importpublication.ReceiptStateMatches,
	})
	tamperedBoardAfterRec := decideImportPublicationStep(importPubProjection{
		intentPresent: true, intentValid: true,
		board:   importpublication.BoardStateOther,
		staging: importpublication.StagingStateAbsent,
		backup:  importpublication.BackupStatePartial,
		receipt: importpublication.ReceiptStateMatches,
	})
	if missingBoardAfterRec != importpublication.PubActionRejectRecordedWithoutPublished ||
		tamperedBoardAfterRec != importpublication.PubActionRejectBoardDigest {
		t.Fatalf("post-recorded board guard failed: missing=%v tampered=%v", missingBoardAfterRec, tamperedBoardAfterRec)
	}
}
