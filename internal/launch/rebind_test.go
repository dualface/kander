package launch

import (
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/remote"
)

// Each binding change is followed by a real start and delivery. Complete the
// first card through integration so it cannot block the return to local mode.
func TestReboundProjectStartsAndDeliversInBothModes(t *testing.T) {
	f, _ := localLaunchFixture(t)
	bare := filepath.Join(t.TempDir(), "origin.git")
	lifecycleGit(t, f.cwd, "clone", "--bare", f.cwd, bare)
	lifecycleGit(t, f.cwd, "remote", "add", "origin", bare)
	lifecycleGit(t, f.cwd, "branch", "main", f.commits["v2"])
	lifecycleGit(t, f.cwd, "push", "origin", "main", "develop", "v2")
	for _, mode := range []string{"origin", "local"} {
		args := []string{"--rebind", "--yes", "--json"}
		if mode == "local" {
			args = append(args, "--local")
		}
		code, out, errOut := commandtest.Capture(func() int { return commandtest.Run(remote.NewInitCommand(), args...) })
		if code != 0 {
			t.Fatalf("rebind %s: %d %s %s", mode, code, out, errOut)
		}
		session, err := remote.Open(t.Context(), f.cfg, f.cwd)
		if err != nil {
			t.Fatal(err)
		}
		f.session = session
		if api.IsLocalRemote(session.Info.Remote) != (mode == "local") {
			t.Fatalf("binding %s: %s", mode, session.Info.Remote)
		}
		card := f.todo(t, "rebound-"+mode, "- INTEGRATION_TARGET: v2")
		base := f.commits["v2"]
		f.start(t, card.TaskID, base)
		dir := f.worktree(t, card.TaskID)
		lifecycleGit(t, dir, "commit", "--allow-empty", "-m", "Deliver after rebinding")
		head := lifecycleGit(t, dir, "rev-parse", "HEAD")
		credential, found, err := session.Credential(card.TaskID)
		if err != nil || !found {
			t.Fatalf("credential %t %v", found, err)
		}
		localLaunchClosePlan(t, session, card, base, head, credential)
		if _, err := session.MoveTask(t.Context(), card.TaskID, api.Move{State: "review", DeliveryCommit: head}); err != nil {
			t.Fatal(err)
		}
		session.WorkerStarter = func(string) error { return nil }
		if _, err := session.Integrate(t.Context(), dir, remote.IntegrationOptions{OperationID: "rebound-" + mode, Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: head, TaskID: card.TaskID, Decision: "rebind lifecycle test"}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := session.MoveTaskCleaningEvidence(t.Context(), card.TaskID, api.Move{State: "done", Result: "completed"}); err != nil {
			t.Fatal(err)
		}
		if mode == "origin" {
			lifecycleGit(t, f.cwd, "fetch", "origin", "v2:v2")
		}
		f.commits["v2"] = head
	}
}
