package remote

import (
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/process"
)

func TestAutoDismissOnlyForOwnNewCompletion(t *testing.T) {
	t.Setenv(EnvExecutionID, "exec")
	t.Setenv(EnvCoordinatorExecutionID, "")
	t.Setenv(process.EnvAutoDismiss, "exec")
	task := api.Task{TaskID: "task", State: "done", Text: "- WINDOW: herdr-core:t1\n", Claim: &api.ClaimView{ExecutionID: "exec", ClientID: "owner", Generation: 1, Status: api.ClaimReleased}}
	if !shouldAutoDismiss(task, "owner") || shouldAutoDismiss(task, "foreign") {
		t.Fatal("wrong completion owner")
	}
	for name, change := range map[string]func(*api.Task){
		"replay":   func(c *api.Task) { c.MoveReceipt = &api.MoveReceipt{Replayed: true} },
		"working":  func(c *api.Task) { c.State = "working" },
		"archived": func(c *api.Task) { c.State = "archived" },
		"manual":   func(c *api.Task) { c.Text = "- WINDOW:\n" },
		"shared":   func(c *api.Task) { c.SharedWorktreeID = "shared" },
		"no claim": func(c *api.Task) { c.Claim = nil },
	} {
		t.Run(name, func(sub *testing.T) {
			changed := task
			change(&changed)
			if shouldAutoDismiss(changed, "owner") {
				sub.Fatal("unexpected automatic dismissal")
			}
		})
	}
	for _, value := range []string{"", "other"} {
		t.Setenv(process.EnvAutoDismiss, value)
		if shouldAutoDismiss(task, "owner") {
			t.Fatalf("accepted launch setting %q", value)
		}
	}
}
