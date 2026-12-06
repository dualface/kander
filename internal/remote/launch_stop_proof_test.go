package remote_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
)

// proofFixture is a session with one task-launch receipt of an execution that records no
// address. The receipt is written the way a launch writes it, and its lock is released.
type proofFixture struct {
	session    *remote.Session
	credential remote.Credential
	path       string
}

func newProofFixture(t *testing.T, edit func(*remote.LocalAction)) proofFixture {
	t.Helper()
	session := &remote.Session{Info: api.Project{ID: "proof-project"}, ServerURL: "http://proof.invalid", Home: t.TempDir()}
	credential := remote.Credential{TaskID: "20261203-proof-task", ExecutionID: remote.NewExecutionID()}
	return proofFixture{session: session, credential: credential, path: writeLaunchReceipt(t, session, credential, "start", edit)}
}

// writeLaunchReceipt stores the receipt of one launch of credential's execution and releases its
// lock. logical makes the receipt name distinct.
func writeLaunchReceipt(t *testing.T, session *remote.Session, credential remote.Credential, logical string, edit func(*remote.LocalAction)) string {
	t.Helper()
	journal, _, err := session.BeginActionGated("task-launch", logical, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	journal.Value.ExecutionID, journal.Value.TaskID = credential.ExecutionID, credential.TaskID
	journal.Value.Phase, journal.Value.AgentCommand = "launching", remote.AgentCommandPending
	if edit != nil {
		edit(&journal.Value)
	}
	if err := journal.Save(); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	return journal.Path
}

func (f proofFixture) prove(t *testing.T, stopped bool, reason string) {
	t.Helper()
	proof, err := f.session.TaskLaunchStopProof(t.Context(), f.credential)
	if err != nil {
		t.Fatal(err)
	}
	if proof.Stopped != stopped || proof.Reason != reason {
		t.Fatalf("proof = %+v, want stopped=%t reason=%s", proof, stopped, reason)
	}
	text := config.Text(proof.Reason)
	if text == proof.Reason || strings.Contains(text, f.session.Home) || strings.Contains(text, filepath.Base(f.path)) {
		t.Fatalf("the reason is not a fixed sentence: %q", text)
	}
}

func TestTaskLaunchStopProofReadsAFreeUnsentReceiptAsStopped(t *testing.T) {
	f := newProofFixture(t, nil)
	f.prove(t, true, remote.LaunchProofStopped)
	// The proof released the lock: a new holder takes it without waiting.
	file, err := fs.OpenExistingLockFile(f.session.Home, f.path+".lock")
	if err != nil || file == nil {
		t.Fatalf("lock file: %v", err)
	}
	defer file.Close()
	lock, held, err := fs.TryLockExclusive(file)
	if err != nil || !held {
		t.Fatalf("the proof kept the lock: held=%t err=%v", held, err)
	}
	_ = lock.Unlock()
}

func TestTaskLaunchStopProofReadsAClaimPendingReceiptAsStopped(t *testing.T) {
	f := newProofFixture(t, func(action *remote.LocalAction) { action.Phase = "claim-pending" })
	f.prove(t, true, remote.LaunchProofStopped)
}

func TestTaskLaunchStopProofRefusesAHeldLock(t *testing.T) {
	f := newProofFixture(t, nil)
	file, err := fs.OpenLockFile(f.session.Home, f.path+".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Unlock()
	f.prove(t, false, remote.LaunchProofStarterRunning)
}

func TestTaskLaunchStopProofRefusesWhatTheReceiptDoesNotProve(t *testing.T) {
	for _, tc := range []struct {
		name   string
		edit   func(*remote.LocalAction)
		reason string
	}{
		{"sent while launching", func(a *remote.LocalAction) { a.AgentCommand = remote.AgentCommandSent }, remote.LaunchProofCommandSent},
		{"sent after the prompt", func(a *remote.LocalAction) {
			a.Phase, a.AgentCommand = "prompt-attempted", remote.AgentCommandSent
		}, remote.LaunchProofCommandSent},
		{"written by an older version", func(a *remote.LocalAction) { a.AgentCommand = "" }, remote.LaunchProofCommandUnrecorded},
		{"window recorded", func(a *remote.LocalAction) { a.Window = "tmux:%1" }, remote.LaunchProofWindowRecorded},
		{"other task", func(a *remote.LocalAction) { a.TaskID = "20261203-other-task" }, remote.LaunchProofOtherTask},
		{"empty task id", func(a *remote.LocalAction) { a.TaskID = "" }, remote.LaunchProofAmbiguous},
		{"unknown schema", func(a *remote.LocalAction) { a.Schema = 2 }, remote.LaunchProofAmbiguous},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newProofFixture(t, tc.edit).prove(t, false, tc.reason)
		})
	}
}

func TestTaskLaunchStopProofNeedsExactlyOneReceipt(t *testing.T) {
	f := newProofFixture(t, nil)
	writeLaunchReceipt(t, f.session, f.credential, "second", nil)
	f.prove(t, false, remote.LaunchProofAmbiguous)

	other := newProofFixture(t, nil)
	other.credential.ExecutionID = remote.NewExecutionID()
	other.prove(t, false, remote.LaunchProofNoReceipt)
}

func TestTaskLaunchStopProofNeverCreatesAMissingLockOrDirectory(t *testing.T) {
	f := newProofFixture(t, nil)
	if err := os.Remove(f.path + ".lock"); err != nil {
		t.Fatal(err)
	}
	f.prove(t, false, remote.LaunchProofLockMissing)
	if _, err := os.Lstat(f.path + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("the proof created the lock file: %v", err)
	}

	empty := &remote.Session{Info: api.Project{ID: "empty-project"}, ServerURL: "http://proof.invalid", Home: t.TempDir()}
	proof, err := empty.TaskLaunchStopProof(t.Context(), f.credential)
	if err != nil || proof.Stopped || proof.Reason != remote.LaunchProofNoReceipt {
		t.Fatalf("proof = %+v, %v", proof, err)
	}
	if _, err := os.Lstat(filepath.Join(empty.Home, "projects")); !os.IsNotExist(err) {
		t.Fatalf("the proof created the project directory: %v", err)
	}
}

func TestTaskLaunchStopProofScopesReceiptsByTaskWithoutLockingOtherTask(t *testing.T) {
	t.Run("locked other-task receipt returns LaunchProofOtherTask", func(t *testing.T) {
		f := newProofFixture(t, func(a *remote.LocalAction) { a.TaskID = "20261203-other-task" })
		file, err := fs.OpenLockFile(f.session.Home, f.path+".lock")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		lock, err := fs.LockExclusive(file)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Unlock()
		// Even while the other task's starter holds its lock, proof must not try to lock it.
		f.prove(t, false, remote.LaunchProofOtherTask)
	})

	t.Run("other-task receipt plus corrupt json stays ambiguous", func(t *testing.T) {
		f := newProofFixture(t, func(a *remote.LocalAction) { a.TaskID = "20261203-other-task" })
		if err := os.WriteFile(filepath.Join(filepath.Dir(f.path), "damaged.json"), []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		f.prove(t, false, remote.LaunchProofAmbiguous)
	})

	t.Run("this-task receipt coexisting with locked other-task receipt still reads this task", func(t *testing.T) {
		f := newProofFixture(t, nil)
		otherPath := writeLaunchReceipt(t, f.session, f.credential, "other-task-launch", func(a *remote.LocalAction) {
			a.TaskID = "20261203-other-task"
			a.AgentCommand = remote.AgentCommandSent
		})
		file, err := fs.OpenLockFile(f.session.Home, otherPath+".lock")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		lock, err := fs.LockExclusive(file)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Unlock()
		f.prove(t, true, remote.LaunchProofStopped)
	})
}
