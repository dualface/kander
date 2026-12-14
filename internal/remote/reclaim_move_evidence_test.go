package remote_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type replayedMoveFixture struct {
	*integrationFixture
	worktree     remote.ExecutionWorktree
	evidenceRefs []string
}

func probeWithStatus(status string) remote.ExecutorProbe {
	return func(_ context.Context, executions []remote.RetainedExecution) []string {
		out := make([]string, len(executions))
		for i := range out {
			out[i] = status
		}
		return out
	}
}

func registerMoveProbe(t *testing.T, status string) {
	t.Helper()
	previous := remote.RegisteredExecutorProbe()
	remote.RegisterExecutorProbe(probeWithStatus(status))
	t.Cleanup(func() { remote.RegisterExecutorProbe(previous) })
}

// newReplayedMoveFixture builds a real Git + server fixture whose task worktree
// has a clean delivery integrated into origin/v2 by patch replay (so the task
// branch tip is NOT an ancestor of origin/v2 and only the delivery record plus
// its evidence ref prove integration).
func newReplayedMoveFixture(t *testing.T) *replayedMoveFixture {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(remote.EnvExecutionID, "")

	f := newIntegrationGitFixture(t)
	f.mergeIdentity()

	// Create and claim a standalone card with INTEGRATION_TARGET: v2 so
	// ReclaimTaskWorktrees checks origin/v2 (the fixture's target branch).
	task, err := f.a.Project.NewTask(t.Context(), "", api.NewTask{
		Type: "feature", Slug: "replayed-reclaim", Title: "Reclaim replayed worktree", Language: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.ReplaceAll(text, "- [ ]", "- [x]")
	branch := api.ExecutionBranch(f.a.Info.ID, task.TaskID, 1)
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: "+branch+"\n- INTEGRATION_TARGET: v2", 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	task, err = f.a.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	if err != nil {
		t.Fatal(err)
	}
	task, err = f.a.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := f.a.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "task-replayed-owner", Owner: "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.task = grant.Task
	f.credential = remote.Credential{
		ServerURL: f.a.ServerURL, ClientID: "host-a", ProjectID: f.a.Info.ID,
		TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token,
	}
	if err := f.a.SaveCredential(f.credential); err != nil {
		t.Fatal(err)
	}
	recordNoResiduals(t, f.a, task.TaskID, f.credential)

	// Write the client ID matching host-a so commands opening the client home
	// share the claim owner identity and ForgetReleasedCredential removes it.
	if err := os.WriteFile(filepath.Join(f.a.Home, "client-id"), []byte(f.a.Client.ClientID()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	wt, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	if err != nil {
		t.Fatal(err)
	}
	mid := commitFile(t, wt.Path, "work.txt", "reviewed delivery\n", "Deliver reviewed work")
	tip := commitFile(t, wt.Path, "extra.txt", "extra work\n", "Add extra work")
	f.commit = tip

	f.credential.Worktree = wt.Path
	f.credential.Branch = wt.Branch
	f.credential.Window = "herdr:pane-1"
	f.credential.Session = "codex s-1"
	if err := f.a.SaveCredential(f.credential); err != nil {
		t.Fatal(err)
	}

	if _, err := f.a.PublishCommit(t.Context(), wt.Path, task.TaskID, f.commit, f.credential); err != nil {
		t.Fatal(err)
	}
	task, err = f.a.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "review", DeliveryCommit: f.commit}, f.credential.Claim())
	if err != nil {
		t.Fatal(err)
	}
	f.closeReviewPlan(task)

	if _, err := f.b.FetchDelivery(t.Context(), f.second, f.task.TaskID, f.commit); err != nil {
		t.Fatal(err)
	}
	deliveryGit(t, f.second, "fetch", "-q", "origin")
	f.pickOnTarget(mid, f.commit)

	// Confirm the replayed commits on origin/v2 do not contain the original tip.
	deliveryGit(t, f.first, "fetch", "-q", "origin")
	check := exec.CommandContext(t.Context(), "git", "-C", f.first, "merge-base", "--is-ancestor", f.commit, "origin/v2")
	if err := check.Run(); err == nil {
		t.Fatal("fixture setup error: original tip is unexpectedly an ancestor of origin/v2")
	}

	result, err := f.a.Integrate(t.Context(), f.first, f.options("replayed-move-done"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Request.Containment != api.IntegrationReplayed {
		t.Fatalf("integration containment = %q, want %q", result.Request.Containment, api.IntegrationReplayed)
	}

	current, err := f.a.Project.Show(t.Context(), f.task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Project.PutDocument(t.Context(), "", f.task.TaskID, api.Document{
		Path:             "report.md",
		Text:             "Completed via replayed integration.",
		ExpectedRevision: current.Revision,
	}, f.credential.Claim()); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(remote.EnvClientHome, f.a.Home)
	t.Setenv(config.EnvConfig, cfgPath)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = f.a.ServerURL
	cfg.Project.Name = f.a.Info.Name
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	owned := []string{
		api.DeliveryRef(f.a.Info.ID, f.task.TaskID, f.credential.Generation, f.commit),
		result.SourceRef,
	}
	before := f.evidenceRefs()
	for _, ref := range owned {
		if !slices.Contains(before, ref) {
			t.Fatalf("fixture lacks evidence ref %s in %v", ref, before)
		}
	}

	return &replayedMoveFixture{
		integrationFixture: f,
		worktree:           wt,
		evidenceRefs:       owned,
	}
}

func (rf *replayedMoveFixture) branchExists(t *testing.T) bool {
	t.Helper()
	return deliveryGit(t, rf.first, "for-each-ref", "--format=%(refname)", "refs/heads/"+rf.worktree.Branch) != ""
}

func (rf *replayedMoveFixture) assertEvidenceRemoved(t *testing.T) {
	t.Helper()
	after := rf.integrationFixture.evidenceRefs()
	for _, ref := range rf.evidenceRefs {
		if slices.Contains(after, ref) {
			t.Fatalf("evidence ref %s survived move done (remaining=%v)", ref, after)
		}
	}
}

type moveJSONEnvelope struct {
	TaskID   string `json:"task_id"`
	State    string `json:"state"`
	Replayed bool   `json:"replayed"`
	Notices  []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"notices"`
}

func decodeMoveJSON(t *testing.T, out string) moveJSONEnvelope {
	t.Helper()
	var env moveJSONEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode move --json output %q: %v", out, err)
	}
	return env
}

func TestMoveDoneReclaimsReplayedWorktreeBeforeCleaningEvidence(t *testing.T) {
	rf := newReplayedMoveFixture(t)
	registerMoveProbe(t, "stopped")
	t.Chdir(rf.first)

	code, stdout, stderr := runService(remote.NewMoveCommand, "--json", rf.task.TaskID, "done", "--result", "completed")
	if code != 0 {
		t.Fatalf("move done failed: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	env := decodeMoveJSON(t, stdout)
	if env.TaskID != rf.task.TaskID || env.State != "done" || env.Replayed {
		t.Fatalf("unexpected json result: %+v", env)
	}
	for _, notice := range env.Notices {
		if notice.Code == "worktree_kept" || notice.Code == "worktree_reclaim_failed" || notice.Code == "worktree_reclaim_pending" || notice.Code == "evidence_cleanup" {
			t.Fatalf("unexpected cleanup notice %+v", notice)
		}
	}

	if _, err := os.Stat(rf.worktree.Path); !os.IsNotExist(err) {
		t.Fatalf("replayed worktree survived move done: %v", err)
	}
	if rf.branchExists(t) {
		t.Fatalf("local task branch %s survived move done", rf.worktree.Branch)
	}
	// After reclaimAfterDone deleted recorded (worktree.Path), CleanTaskEvidence
	// fell back to cwd (rf.first) through completionCheckout and removed all refs.
	rf.assertEvidenceRemoved(t)
}

func TestMoveDoneOutsideRepositoryKeepsWorktreeAndCleansEvidence(t *testing.T) {
	rf := newReplayedMoveFixture(t)
	registerMoveProbe(t, "stopped")
	t.Chdir(t.TempDir())

	code, stdout, stderr := runService(remote.NewMoveCommand, "--json", rf.task.TaskID, "done", "--result", "completed")
	if code != 0 {
		t.Fatalf("move done outside repo failed: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	env := decodeMoveJSON(t, stdout)
	if env.TaskID != rf.task.TaskID || env.State != "done" {
		t.Fatalf("unexpected json result: %+v", env)
	}
	for _, notice := range env.Notices {
		if notice.Code == "evidence_cleanup" || notice.Code == "worktree_kept" || notice.Code == "worktree_reclaim_failed" {
			t.Fatalf("unexpected notice %+v", notice)
		}
	}
	if _, err := os.Stat(rf.worktree.Path); err != nil {
		t.Fatalf("worktree should stay when move runs outside repository: %v", err)
	}
	if !rf.branchExists(t) {
		t.Fatalf("branch should stay when move runs outside repository")
	}
	// CleanTaskEvidence still located the repository through recorded (worktree.Path).
	rf.assertEvidenceRemoved(t)
}

func TestMoveDoneKeepsProtectedWorktreeAndStillCleansEvidence(t *testing.T) {
	cases := []struct {
		name          string
		probe         string
		prepare       func(t *testing.T, rf *replayedMoveFixture)
		wantNotice    string
		wantSubstring string
	}{
		{
			name:  "dirty worktree",
			probe: "stopped",
			prepare: func(t *testing.T, rf *replayedMoveFixture) {
				if err := os.WriteFile(filepath.Join(rf.worktree.Path, "untracked.txt"), []byte("draft\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantNotice:    "worktree_kept",
			wantSubstring: config.Text("gc.client_dirty"),
		},
		{
			name:          "running executor",
			probe:         "alive",
			prepare:       func(*testing.T, *replayedMoveFixture) {},
			wantNotice:    "worktree_reclaim_pending",
			wantSubstring: "",
		},
		{
			name:  "unintegrated local commit",
			probe: "stopped",
			prepare: func(t *testing.T, rf *replayedMoveFixture) {
				commitFile(t, rf.worktree.Path, "extra-local.txt", "not delivered\n", "Local extra commit")
			},
			wantNotice:    "worktree_kept",
			wantSubstring: "origin/v2",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rf := newReplayedMoveFixture(t)
			c.prepare(t, rf)
			registerMoveProbe(t, c.probe)
			t.Chdir(rf.first)

			code, stdout, stderr := runService(remote.NewMoveCommand, "--json", rf.task.TaskID, "done", "--result", "completed")
			if code != 0 {
				t.Fatalf("move done failed: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
			}
			env := decodeMoveJSON(t, stdout)
			if env.TaskID != rf.task.TaskID || env.State != "done" {
				t.Fatalf("unexpected json result: %+v", env)
			}
			var gotNotice bool
			for _, notice := range env.Notices {
				if notice.Code == c.wantNotice {
					if c.wantSubstring != "" && !strings.Contains(notice.Message, c.wantSubstring) {
						t.Fatalf("notice %q = %q, want substring %q", notice.Code, notice.Message, c.wantSubstring)
					}
					gotNotice = true
				}
				if notice.Code == "evidence_cleanup" {
					t.Fatalf("unexpected evidence_cleanup warning: %+v", notice)
				}
			}
			if !gotNotice {
				t.Fatalf("expected notice %q in %+v", c.wantNotice, env.Notices)
			}
			if _, err := os.Stat(rf.worktree.Path); err != nil {
				t.Fatalf("protected worktree was removed: %v", err)
			}
			if !rf.branchExists(t) {
				t.Fatalf("protected branch was removed")
			}
			rf.assertEvidenceRemoved(t)
		})
	}
}
