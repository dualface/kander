package board

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func journalHistory(t *testing.T, root, partition string, count int) {
	t.Helper()
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("history-%04d", i)
		r := OperationRecord{Schema: 1, ID: name, Phase: "committed"}
		path := control(root, "operations", partition, name+".json")
		testassert.NoErr(t, writeJSON(root, path, r, false))
		stamp := time.Unix(1000+int64(i), 0)
		testassert.NoErr(t, os.Chtimes(path, stamp, stamp))
	}
}

func TestJournalPartitionPublishAndReadFastPath(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "journal-fast", false)
	files, err := fs.ListDirectory(root, control(root, "operations", "pending"))
	testassert.False(t, err != nil || len(files) != 0, "pending after commit: %v %v", files, err)
	testassert.NoErr(t, testassert.ErrOf(fs.ReadRegularFile(root, control(root, "operations", "committed", s.OperationID+".json"))))
	// Invalid JSON and a large sparse record prove that readers do not decode
	// committed images, while full recovery inspection still rejects them.
	for _, name := range []string{"invalid", "huge"} {
		path := control(root, "operations", "committed", name+".json")
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(file.WriteString("invalid JSON")))
		if name == "huge" {
			testassert.NoErr(t, file.Truncate(128<<20))
		}
		testassert.NoErr(t, file.Close())
	}
	testassert.NoErr(t, testassert.ErrOf(ReadSnapshot(root, s.Entry.TaskID)))
	testassert.NoErr(t, testassert.ErrOf(ScanContext(context.Background(), root)))
	testassert.NoErr(t, pendingContext(context.Background(), root, []string{s.Entry.TaskID}))
	testassert.Err(t, testassert.ErrOf(operationRecords(root)), "full journal inspection accepted invalid JSON")
}

func TestJournalRejectsStructuralCorruption(t *testing.T) {
	for _, partition := range []string{"", "pending", "committed"} {
		for _, kind := range []string{"bad-name.json", "not-json", "directory", "hidden", "symlink", "duplicate"} {
			t.Run(partition+"/"+kind, func(t *testing.T) {
				root := tempBoard(t)
				s := transactionCard(t, root, "journal-shape", false)
				path := control(root, "operations", partition, "unexpected.txt")
				switch kind {
				case "bad-name.json":
					path = control(root, "operations", partition, "bad name.json")
				case "hidden":
					path = control(root, "operations", partition, ".hidden")
				case "directory":
					testassert.NoErr(t, os.Mkdir(path, 0700))
				case "symlink":
					if err := os.Symlink(t.TempDir(), path); err != nil {
						t.Skipf("symlink unavailable: %v", err)
					}
				case "duplicate":
					if partition == "committed" {
						path = control(root, "operations", "pending", s.OperationID+".json")
					} else {
						path = control(root, "operations", partition, s.OperationID+".json")
					}
				}
				if kind != "directory" && kind != "symlink" {
					testassert.NoErr(t, os.WriteFile(path, []byte("{}"), 0600))
				}
				testassert.Err(t, testassert.ErrOf(ReadSnapshot(root, s.Entry.TaskID)), "accepted malformed journal structure")
				testassert.NoErr(t, testassert.ErrOf(os.Lstat(path)), "removed evidence")
			})
		}
	}
}

func TestJournalLegacyPendingAndInitHint(t *testing.T) {
	for _, partition := range []string{"", "pending"} {
		t.Run(partition, func(t *testing.T) {
			root := tempBoard(t)
			s := transactionCard(t, root, "journal-prepared", false)
			r := OperationRecord{Schema: 1, ID: "unfinished", Phase: "prepared", Revisions: map[string]uint64{s.Entry.TaskID: s.Revision + 1}}
			testassert.NoErr(t, writeJSON(root, control(root, "operations", partition, r.ID+".json"), r, false))
			_, _, stderr := capture(t, func() int {
				for _, read := range []func() error{
					func() error { _, err := ReadSnapshot(root, s.Entry.TaskID); return err },
					func() error { _, err := Scan(root); return err },
				} {
					err := read()
					testassert.CheckErrContains(t, err, r.ID, "missing pending operation ID")
				}
				return 0
			})
			testassert.False(t, partition == "" && !strings.Contains(stderr, "kander server maintain --project NAME"), "missing legacy layout hint")
		})
	}
}

func TestJournalPartitionPreservesBytesAndResumes(t *testing.T) {
	root := tempBoard(t)
	testassert.NoErr(t, ensureControl(root))
	originals := map[string]string{
		"old-a.json": "{\"schema\":1,\"operation_id\":\"old-a\",\"phase\":\"committed\"}\n\n",
		"old-b.json": "{ \"schema\":1, \"operation_id\":\"old-b\", \"phase\":\"prepared\" }\n",
	}
	for name, text := range originals {
		testassert.NoErr(t, os.WriteFile(control(root, "operations", name), []byte(text), 0600))
	}
	locks, err := acquire(root, LockScope{ExclusiveBoard: true})
	testassert.NoErr(t, err)
	defer locks.close()
	records, err := operationRecords(root)
	testassert.NoErr(t, err)
	stop := errors.New("interrupted partition")
	err = partitionJournalWithCheckpoint(root, records, InitOptions{}, func(string) error { return stop })
	testassert.ErrIs(t, err, stop)
	records, err = operationRecords(root)
	testassert.False(t, err != nil || len(records) != 2, "lost records after partial partition: %v %v", records, err)
	testassert.NoErr(t, partitionJournal(root, records, InitOptions{}))
	_, _, stderr := capture(t, func() int {
		testassert.CheckNoErr(t, partitionJournal(root, records, InitOptions{}))
		return 0
	})
	testassert.Contains(t, stderr, "0", "missing zero partition count: %s", stderr)
	for _, record := range records {
		partition := "pending"
		if record.Phase == "committed" {
			partition = "committed"
		}
		data, err := fs.ReadRegularFile(root, control(root, "operations", partition, record.ID+".json"))
		testassert.False(t, err != nil || string(data) != originals[record.ID+".json"], "changed legacy bytes: %q %v", data, err)
	}
}

func TestJournalInitMaintenanceAndRetention(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "journal-maintenance", false)
	testassert.NoErr(t, fs.Rename(root, s.Entry.Path, filepath.Join(root, "working", s.Entry.TaskID)))
	journalHistory(t, root, "", committedJournalRetention+5)
	testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "legacy partition bypassed active writer maintenance")
	testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{Maintenance: true})))
	files, err := fs.ListDirectory(root, control(root, "operations", "committed"))
	if err != nil || len(files) != committedJournalRetention {
		t.Fatalf("retention: %d %v", len(files), err)
	}
	for i := 0; i < 6; i++ {
		if ok, err := fs.RegularFileExists(root, control(root, "operations", "committed", fmt.Sprintf("history-%04d.json", i))); err != nil || ok {
			t.Fatalf("old history survived: %d %v", i, err)
		}
	}
	if n, err := MigrateCards(root, InitOptions{}); err != nil || n != 0 {
		t.Fatalf("repeat init: %d %v", n, err)
	}
}

func TestJournalRetentionPinsMigrationEvidence(t *testing.T) {
	root := tempBoard(t)
	r := migrationRecord(t, root)
	testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
	path := control(root, "operations", "committed", r.ID+".json")
	old := time.Unix(1, 0)
	testassert.NoErr(t, os.Chtimes(path, old, old))
	journalHistory(t, root, "committed", committedJournalRetention+5)
	testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
	records, err := operationRecords(root)
	if err != nil || len(records) != committedJournalRetention+1 {
		t.Fatalf("lost pinned migration: %d %v", len(records), err)
	}
	testassert.NoErr(t, validateMigrationStaging(root, records))
	testassert.NoErr(t, testassert.ErrOf(fs.ReadRegularFile(root, path)))
}

func TestJournalCleanupFailureDoesNotUndoCommit(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "journal-warning", false)
	r := OperationRecord{Schema: 1, ID: "warning-operation", Phase: "prepared", Revisions: map[string]uint64{s.Entry.TaskID: s.Revision + 1}}
	path := control(root, "operations", "pending", r.ID+".json")
	testassert.NoErr(t, writeOperation(root, path, r, false))
	_, _, stderr := capture(t, func() int {
		err := applyRecordWithCheckpoint(root, path, &r, func(at string) error {
			if at == "journal-committed-phase" {
				return os.WriteFile(control(root, "migrations", "not-a-directory"), []byte("preserve"), 0600)
			}
			return nil
		})
		testassert.CheckNoErr(t, err, "cleanup changed publication result")
		return 0
	})
	testassert.Contains(t, stderr, "not-a-directory", "cleanup failure not warned: %s", stderr)
	current := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.False(t, current.Revision != s.Revision+1 || current.OperationID != r.ID, "committed result lost")
	testassert.NoErr(t, testassert.ErrOf(fs.ReadRegularFile(root, control(root, "operations", "committed", r.ID+".json"))))
}

func TestJournalPartitionCrashChild(t *testing.T) {
	root := os.Getenv("KANDER_TEST_PARTITION_ROOT")
	if root == "" {
		return
	}
	stage := os.Getenv("KANDER_TEST_PARTITION_STAGE")
	locks, err := acquire(root, LockScope{ExclusiveBoard: true})
	testassert.NoErr(t, err)
	defer locks.close()
	checkpoint := func(at string) error {
		if at == stage {
			crashBoundary()
		}
		return nil
	}
	if stage == "journal-partitioned" {
		records, err := operationRecords(root)
		testassert.NoErr(t, err)
		err = partitionJournalWithCheckpoint(root, records, InitOptions{}, checkpoint)
		testassert.NoErr(t, err)
		return
	}
	file := journalFile{"crash-partition.json", "pending"}
	r, err := readJournalRecord(root, file)
	testassert.NoErr(t, err)
	testassert.NoErr(t, applyRecordWithCheckpoint(root, file.path(root), &r, checkpoint))
}

func TestJournalPartitionKillRestart(t *testing.T) {
	for _, stage := range []string{"prepared", "journal-committed-phase", "journal-pruned", "journal-partitioned"} {
		t.Run(stage, func(t *testing.T) {
			root := tempBoard(t)
			s := transactionCard(t, root, "partition-crash", false)
			before := s.Text
			r := OperationRecord{Schema: 1, ID: "crash-partition", Phase: "prepared", Revisions: map[string]uint64{s.Entry.TaskID: s.Revision + 1}, Files: []FileChange{{Path: filepath.Join("backlog", s.Entry.TaskID, "spec.md"), Before: &before, After: before + "\ncrash recovery\n"}}}
			testassert.NoErr(t, writeOperation(root, control(root, "operations", "pending", r.ID+".json"), r, false))
			partition := "committed"
			if stage == "journal-partitioned" {
				partition = ""
			}
			journalHistory(t, root, partition, committedJournalRetention+5)
			// An unrelated prepared record must survive even a kill during pruning.
			other := OperationRecord{Schema: 1, ID: "other-pending", Phase: "prepared", Revisions: map[string]uint64{"20260908-other-task": 1}}
			testassert.NoErr(t, writeOperation(root, control(root, "operations", "pending", other.ID+".json"), other, false))
			cmd := exec.Command(os.Args[0], "-test.run=^TestJournalPartitionCrashChild$")
			cmd.Env = append(os.Environ(), "KANDER_TEST_PARTITION_ROOT="+root, "KANDER_TEST_PARTITION_STAGE="+stage)
			stdout, err := cmd.StdoutPipe()
			testassert.NoErr(t, err)
			cmd.Stderr = os.Stderr
			testassert.NoErr(t, cmd.Start())
			t.Cleanup(func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			})
			reached := make(chan bool, 1)
			go func() {
				scanner := bufio.NewScanner(stdout)
				reached <- scanner.Scan() && scanner.Text() == "crash-boundary"
			}()
			select {
			case ok := <-reached:
				testassert.True(t, ok, "child failed before checkpoint")
			case <-time.After(15 * time.Second):
				t.Fatal("checkpoint timeout")
			}
			testassert.NoErr(t, cmd.Process.Kill())
			testassert.Err(t, cmd.Wait(), "child was not killed")
			testassert.NoErr(t, testassert.ErrOf(fs.ReadRegularFile(root, control(root, "operations", "pending", other.ID+".json"))), "pruning lost prepared transaction")
			if stage == "prepared" || stage == "journal-partitioned" {
				testassert.Err(t, testassert.ErrOf(ReadSnapshot(root, s.Entry.TaskID)), "pending update became visible")
			}
			testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
			testassert.NoErr(t, RecoverTransactions(root), "repeat recovery")
			current := transactionSnapshot(t, root, s.Entry.TaskID)
			testassert.False(t, current.Revision != s.Revision+1 || current.Text != r.Files[0].After || current.OperationID != r.ID, "incorrect recovery: %+v", current)
			pending, err := fs.ListDirectory(root, control(root, "operations", "pending"))
			testassert.False(t, err != nil || len(pending) != 0, "pending after recovery: %v %v", pending, err)
			committed, err := fs.ListDirectory(root, control(root, "operations", "committed"))
			if err != nil || len(committed) != committedJournalRetention {
				t.Fatalf("pruning did not resume: %d %v", len(committed), err)
			}
		})
	}
}

func TestJournalCleanupSerializesWithProcessReader(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "cleanup-reader", false)
	journalHistory(t, root, "committed", committedJournalRetention+5)
	var cmd *exec.Cmd
	var messages <-chan string
	err := withJournalLock(root, false, func() error {
		cmd, messages = journalChild(t, root, "reader", s.Entry.TaskID)
		journalChildBlocked(t, messages)
		return pruneCommitted(root, func(string) error { return nil })
	})
	testassert.NoErr(t, err)
	journalChildComplete(t, cmd, messages)
	if _, err := os.Stat(control(root, "operations", "committed", fmt.Sprintf("history-%04d.json", 0))); !os.IsNotExist(err) {
		t.Fatal("old record not pruned", err)
	}
}

func TestJournalProcessChild(t *testing.T) {
	root := os.Getenv("KANDER_TEST_JOURNAL_ROOT")
	if root == "" {
		return
	}
	mode := os.Getenv("KANDER_TEST_JOURNAL_MODE")
	id := os.Getenv("KANDER_TEST_JOURNAL_TASK")
	if mode == "reader" {
		fmt.Println("ready")
		testassert.NoErr(t, testassert.ErrOf(ReadSnapshot(root, id)))
	} else {
		locks, err := acquire(root, LockScope{Tasks: []string{id}})
		testassert.NoErr(t, err)
		defer locks.close()
		records, err := operationRecords(root)
		testassert.NoErr(t, err)
		var prepared *OperationRecord
		for i := range records {
			if records[i].ID == "overlap" {
				prepared = &records[i]
				break
			}
		}
		testassert.NotNil(t, prepared, "missing prepared record")
		fmt.Println("ready")
		testassert.NoErr(t, applyRecord(root, control(root, "operations", prepared.ID+".json"), prepared))
	}
	fmt.Println("complete")
}

func journalChild(t *testing.T, root, mode, id string) (*exec.Cmd, <-chan string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestJournalProcessChild$")
	cmd.Env = append(os.Environ(), "KANDER_TEST_JOURNAL_ROOT="+root, "KANDER_TEST_JOURNAL_MODE="+mode, "KANDER_TEST_JOURNAL_TASK="+id)
	stdout, err := cmd.StdoutPipe()
	testassert.NoErr(t, err)
	cmd.Stderr = os.Stderr
	testassert.NoErr(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	messages := make(chan string, 4)
	go func() {
		defer close(messages)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			messages <- scanner.Text()
		}
	}()
	select {
	case message := <-messages:
		testassert.Eq(t, message, "ready", "unexpected child output %q", message)
	case <-time.After(10 * time.Second):
		t.Fatal("child did not reach synchronization point")
	}
	return cmd, messages
}
func journalChildBlocked(t *testing.T, messages <-chan string) {
	t.Helper()
	select {
	case message := <-messages:
		t.Fatalf("journal overlap was not excluded: %q", message)
	case <-time.After(150 * time.Millisecond):
	}
}
func journalChildComplete(t *testing.T, cmd *exec.Cmd, messages <-chan string) {
	t.Helper()
	select {
	case message := <-messages:
		testassert.Eq(t, message, "complete", "child failed: %q", message)
	case <-time.After(10 * time.Second):
		t.Fatal("child remained blocked")
	}
	testassert.NoErr(t, cmd.Wait())
}

func TestJournalReadSerializesWithCommittedReplacement(t *testing.T) {
	root := tempBoard(t)
	a := transactionCard(t, root, "journal-writer", false)
	b := transactionCard(t, root, "journal-reader", false)
	path := control(root, "operations", "overlap.json")
	before := a.Text
	after := a.Text + "\nwriter record\n"
	record := OperationRecord{Schema: 1, ID: "overlap", Phase: "prepared", Revisions: map[string]uint64{a.Entry.TaskID: a.Revision + 1}, Files: []FileChange{{Path: filepath.Join("backlog", a.Entry.TaskID, "spec.md"), Before: &before, After: after}}}
	// Pause publication after data/version persistence, just before committed.
	testassert.NoErr(t, writeOperation(root, path, record, false))
	testassert.NoErr(t, fs.WriteTextAtomic(root, a.Entry.Document, after, true))
	testassert.NoErr(t, writeJSON(root, control(root, "versions", a.Entry.TaskID+".json"), versionRecord{Revision: a.Revision + 1, OperationID: record.ID}, true))
	locks, err := acquire(root, LockScope{Tasks: []string{b.Entry.TaskID}, ReadOnly: true})
	testassert.NoErr(t, err)
	defer locks.close()
	var cmd *exec.Cmd
	var messages <-chan string
	err = withJournalLock(root, true, func() error {
		// On Windows this read handle does not share DELETE. A journal writer
		// must wait until it closes, instead of failing atomic replacement.
		handle, err := fs.OpenRegularFileIfExists(root, path)
		if err != nil {
			return err
		}
		if handle == nil {
			return fmt.Errorf("missing journal")
		}
		defer handle.Close()
		cmd, messages = journalChild(t, root, "writer", a.Entry.TaskID)
		journalChildBlocked(t, messages)

		return nil
	})
	testassert.NoErr(t, err)
	journalChildComplete(t, cmd, messages)
	records, err := operationRecords(root)
	testassert.NoErr(t, err)
	for _, record := range records {
		testassert.Eq(t, record.Phase, "committed", "left prepared record %s", record.ID)
	}
	current, err := ReadSnapshot(root, a.Entry.TaskID)
	testassert.NoErr(t, err)
	testassert.False(t, current.Text != after || current.Revision != a.Revision+1, "lost committed update: %+v", current)

}

func TestJournalScanWaitsForTemporaryPublicationHandle(t *testing.T) {
	root := tempBoard(t)
	a := transactionCard(t, root, "temporary-writer", false)
	b := transactionCard(t, root, "temporary-reader", false)
	locks, err := acquire(root, LockScope{Tasks: []string{a.Entry.TaskID}})
	testassert.NoErr(t, err)
	defer locks.close()
	var cmd *exec.Cmd
	var messages <-chan string
	err = withJournalLock(root, false, func() error {
		closeTemporary := holdJournalTemporary(t, root)
		defer closeTemporary()
		cmd, messages = journalChild(t, root, "reader", b.Entry.TaskID)
		journalChildBlocked(t, messages)
		return nil
	})
	testassert.NoErr(t, err)
	journalChildComplete(t, cmd, messages)
	records, err := operationRecords(root)
	testassert.NoErr(t, err)
	for _, record := range records {
		testassert.Eq(t, record.Phase, "committed", "left prepared record %s", record.ID)
	}
}

// Version preflight precedes all writes. File conflicts stop the ordered loop
// at the first incompatible image, retaining any preceding successful write.
func TestJournalReplayConflictOrder(t *testing.T) {
	for _, invalidVersions := range []bool{false, true} {
		name := "ordered-files"
		if invalidVersions {
			name = "unordered-version-preflight"
		}
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			cards := []Snapshot{transactionCard(t, root, "first-replay", true), transactionCard(t, root, "second-replay", true)}
			ids := []string{cards[0].Entry.TaskID, cards[1].Entry.TaskID}
			names := []string{"first.md", "second.md", "third.md", "fourth.md"}
			path := func(i int) string { return filepath.Join(cards[i%2].Entry.Path, names[i]) }
			stop := errors.New("prepared")
			err := withTransactionCheckpoint(t.Context(), root, LockScope{Tasks: ids}, func(at string) error {
				if at == "prepared" {
					return stop
				}
				return nil
			}, func(tx *Transaction) error {
				for i, name := range names {
					if err := tx.Put(ids[i%2], name, "journal"); err != nil {
						return err
					}
				}
				return nil
			})
			testassert.ErrIs(t, err, stop, "prepare two-card transaction")
			for _, i := range []int{1, 2} {
				testassert.NoErr(t, os.WriteFile(path(i), []byte("external"), 0o600))
			}
			allowedErrors := []string{}
			if invalidVersions {
				for _, c := range cards {
					v := versionRecord{Revision: c.Revision + 1, OperationID: "other"}
					testassert.NoErr(t, writeJSON(root, control(root, "versions", c.Entry.TaskID+".json"), v, true))
					allowedErrors = append(allowedErrors, kanbanError("board.transaction_conflict", c.Entry.TaskID).Message)
				}
			} else {
				rel, err := filepath.Rel(root, path(1))
				testassert.NoErr(t, err)
				allowedErrors = append(allowedErrors, kanbanError("board.transaction_conflict", rel).Message)
			}
			for range 2 {
				var refusal *Error
				if err := RecoverTransactions(root); !errors.As(err, &refusal) ||
					refusal.Code != "board.transaction_conflict" || !slices.Contains(allowedErrors, refusal.Message) {
					t.Fatalf("unexpected first refusal: %v, allowed %v", err, allowedErrors)
				}
				for i, name := range names {
					data, err := os.ReadFile(path(i))
					switch {
					case i == 3 || i == 0 && invalidVersions:
						if !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("%s should remain absent: %q, %v", name, data, err)
						}
					case i == 0:
						testassert.False(t, err != nil || string(data) != "journal", "earlier write %s: %q, %v", name, data, err)
					default:
						testassert.False(t, err != nil || string(data) != "external", "conflicted file %s: %q, %v", name, data, err)
					}
				}
				for _, c := range cards {
					want, owner := c.Revision, c.OperationID
					if invalidVersions {
						want, owner = want+1, "other"
					}
					v, err := readVersion(root, c.Entry.TaskID)
					testassert.False(t, err != nil || v.Revision != want || v.OperationID != owner, "refusal changed version of %s: %+v, %v", c.Entry.TaskID, v, err)
				}
			}
		})
	}
}

func TestJournalReplayAcrossMemberMoves(t *testing.T) {
	for _, cut := range []string{"prepared", "file-written", "entry-renamed", "version-written", "journal-committed-phase"} {
		t.Run(cut, func(t *testing.T) {
			root := tempBoard(t)
			dir := transactionCard(t, root, "replay-dir", true)
			peer := transactionCard(t, root, "replay-peer", false)
			oldData := []byte{}
			newData := []byte{0, 0xff, 0xfe, 42}
			testassert.NoErr(t, os.WriteFile(filepath.Join(dir.Entry.Path, "artifact.bin"), oldData, 0o600))
			scope := LockScope{Tasks: []string{dir.Entry.TaskID, peer.Entry.TaskID}, ExclusiveBoard: true}
			stop := errors.New("interrupt publication")
			err := withTransactionCheckpoint(t.Context(), root, scope, func(at string) error {
				if at == cut {
					return stop
				}
				return nil
			}, func(tx *Transaction) error {
				for _, s := range []Snapshot{dir, peer} {
					if err := tx.Put(s.Entry.TaskID, "spec.md", s.Text+"\nupdated\n"); err != nil {
						return err
					}
					if err := tx.Relocate(s.Entry.TaskID, "todo"); err != nil {
						return err
					}
				}
				return tx.PutBytes(dir.Entry.TaskID, "artifact.bin", newData)
			})
			testassert.ErrIs(t, err, stop, "did not interrupt at %s", cut)
			pending, err := PendingOperationIDs(root)
			testassert.NoErr(t, err)
			ids := pending.Prepared
			if cut == "journal-committed-phase" {
				testassert.Eq(t, len(ids), 0, "committed transaction still prepared: %v", ids)
				ids = pending.Unpartitioned
			}
			testassert.Eq(t, len(ids), 1, "missing interrupted operation: %+v", pending)
			if cut != "journal-committed-phase" {
				nextCut := map[string]string{"prepared": "file-written", "file-written": "entry-renamed",
					"entry-renamed": "version-written", "version-written": "revision"}[cut]
				checkMemberMoveCut(t, root, cut, ids[0], dir, peer)
				file := journalFile{name: ids[0] + ".json", partition: "pending"}
				r, err := readJournalRecord(root, file)
				testassert.NoErr(t, err)
				// Resume using only the on-disk record. The publication holds no
				// locks now and this isolated board has no other users.
				err = applyRecordWithCheckpoint(root, file.path(root), &r, func(at string) error {
					if at == nextCut {
						return stop
					}
					return nil
				})
				testassert.ErrIs(t, err, stop, "second cut %s after %s", nextCut, cut)
				checkMemberMoveCut(t, root, nextCut, ids[0], dir, peer)
			}
			for range 2 {
				testassert.NoErr(t, RecoverTransactions(root))
				for _, before := range []Snapshot{dir, peer} {
					after := transactionSnapshot(t, root, before.Entry.TaskID)
					testassert.False(t, after.Text != before.Text+"\nupdated\n" || after.Entry.State != "todo" ||
						after.OperationID != ids[0] || after.Revision != before.Revision+1, "replayed %s into %s, revision %d, operation %s", before.Entry.TaskID, after.Entry.State, after.Revision, after.OperationID)
					v, err := readVersion(root, before.Entry.TaskID)
					testassert.False(t, err != nil || !v.ContractFrozen, "contract freeze after replay: %+v, %v", v, err)
					testassert.ErrIs(t, testassert.ErrOf(os.Stat(before.Entry.Path)), os.ErrNotExist, "source after replay")
				}
				b, err := os.ReadFile(filepath.Join(root, "todo", dir.Entry.TaskID, "artifact.bin"))
				testassert.False(t, err != nil || !slices.Equal(b, newData), "replayed attachment = %x, %v", b, err)
			}
		})
	}
}

func checkMemberMoveCut(t *testing.T, root, cut, op string, first, second Snapshot) {
	t.Helper()
	moved := map[string]int{"entry-renamed": 1, "version-written": 2, "revision": 2}[cut]
	advanced := 0
	for i, card := range []Snapshot{first, second} {
		want := card.Entry.Path
		other := filepath.Join(root, "todo", filepath.Base(want))
		if i < moved {
			want, other = other, want
		}
		testassert.ErrIs(t, testassert.ErrOf(os.Stat(other)), os.ErrNotExist, "unexpected duplicate at %s, cut %s", other, cut)
		if card.Entry.IsDirectory() {
			want = filepath.Join(want, "spec.md")
		}
		data, err := os.ReadFile(want)
		text := card.Text
		if cut != "prepared" && (cut != "file-written" || i == 0) {
			text += "\nupdated\n"
		}
		testassert.False(t, err != nil || string(data) != text, "member %s bytes at %s: %v", card.Entry.TaskID, cut, err)
		v, err := readVersion(root, card.Entry.TaskID)
		testassert.NoErr(t, err)
		if v.Revision == card.Revision+1 && v.OperationID == op && v.ContractFrozen {
			advanced++
		} else if v.Revision != card.Revision || v.OperationID != card.OperationID {
			t.Fatalf("partial revision at %s: %+v", cut, v)
		}
	}
	if want := map[string]int{"version-written": 1, "revision": 2}[cut]; advanced != want {
		t.Fatalf("%d revisions advanced at %s, want %d", advanced, cut, want)
	}
}

// A current writer requires directory cards, but a prepared legacy journal
// may still refer to a flat card that was already renamed before a crash.
func TestJournalReplayLegacyRelocation(t *testing.T) {
	const id = "20260101-flat-replay-task"
	before, staged := "# Legacy\n", "# Reviewed\n"
	for _, tc := range []struct {
		name, observed, versionOwner string
		success                      bool
	}{
		{"target matches", staged, "", true},
		{"target changed", "# Different\n", "", false},
		{"published by this operation", staged, "move-flat", true},
		{"published by another operation", staged, "other-move", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			source := filepath.Join("backlog", id+".md")
			target := filepath.Join("todo", id+".md")
			writeCard(t, root, "todo", id, tc.observed)
			testassert.NoErr(t, ensureControl(root))
			if tc.versionOwner != "" {
				v := versionRecord{Revision: 1, OperationID: tc.versionOwner, ContractFrozen: true}
				testassert.NoErr(t, writeJSON(root, control(root, "versions", id+".json"), v, false))
			}
			r := OperationRecord{Schema: 1, ID: "move-flat", Phase: "prepared",
				Revisions: map[string]uint64{id: 1}, Files: []FileChange{{Path: source, Before: &before, After: staged}},
				Entries: []EntryChange{{From: source, To: target, Kind: "small", Text: staged}}}
			testassert.NoErr(t, writeOperation(root, control(root, "operations", "pending", r.ID+".json"), r, false))
			err := RecoverTransactions(root)
			var conflict *Error
			testassert.False(t, tc.success && err != nil || !tc.success && (!errors.As(err, &conflict) || conflict.Code != "board.transaction_conflict"), "recover returned %v", err)
			v, err := readVersion(root, id)
			testassert.NoErr(t, err)
			wantOwner := tc.versionOwner
			if tc.success {
				wantOwner = r.ID
			}
			testassert.False(t, v.OperationID != wantOwner || (v.Revision == 1) != (wantOwner != ""), "unexpected version after recovery: %+v", v)
			b, err := os.ReadFile(filepath.Join(root, target))
			testassert.False(t, err != nil || string(b) != tc.observed, "recovery changed destination: %q, %v", b, err)
			testassert.ErrIs(t, testassert.ErrOf(os.Stat(filepath.Join(root, source))), os.ErrNotExist, "source after replay")
		})
	}
}

// BenchmarkJournalHistory compares identical cards with no history, the legacy
// mixed journal, and partitioned history (825 records, approximately 86 MB).
func BenchmarkJournalHistory(b *testing.B) {
	for _, layout := range []string{"empty", "legacy", "partitioned"} {
		b.Run(layout, func(b *testing.B) {
			root := b.TempDir()
			id := "20260908-benchmark-task"
			for _, state := range States {
				testassert.NoErr(b, os.Mkdir(filepath.Join(root, state), 0700))
			}
			testassert.NoErr(b, ensureControl(root))
			path := filepath.Join(root, "backlog", id)
			testassert.NoErr(b, os.Mkdir(path, 0700))
			text := "# Benchmark\n- TYPE: Chore\n- SIZE: small\n"
			testassert.NoErr(b, os.WriteFile(filepath.Join(path, "spec.md"), []byte(text), 0600))
			if layout != "empty" {
				partition := ""
				if layout == "partitioned" {
					partition = "committed"
				}
				payload := strings.Repeat("x", 104000)
				for i := 0; i < 825; i++ {
					r := OperationRecord{Schema: 1, ID: fmt.Sprintf("history-%04d", i), Phase: "committed", Revisions: map[string]uint64{id: uint64(i + 1)}, Files: []FileChange{{Path: "backlog/" + id + "/spec.md", After: payload}}}
					testassert.NoErr(b, writeJSON(root, control(root, "operations", partition, r.ID+".json"), r, false))
				}
			}
			b.Run("show", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					testassert.NoErr(b, testassert.ErrOf(ReadSnapshot(root, id)))
				}
			})
			b.Run("list", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					testassert.NoErr(b, testassert.ErrOf(Scan(root)))
				}
			})
		})
	}
}
