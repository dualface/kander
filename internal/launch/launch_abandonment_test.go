package launch

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
)

type settlementProbe struct {
	remote.ProjectService
	keys    []string
	updates []api.ExecutionUpdate
	cut     string
}

var errSettlementCut = errors.New("injected settlement cut")

func (p *settlementProbe) Execution(ctx context.Context, key, id string, u api.ExecutionUpdate, c client.Claim) (api.Task, error) {
	p.keys = append(p.keys, key)
	p.updates = append(p.updates, u)
	if p.cut == "before-release" && len(p.keys) == 1 {
		return api.Task{}, errSettlementCut
	}
	task, err := p.ProjectService.Execution(ctx, key, id, u, c)
	if err == nil && len(p.keys) == 1 {
		switch p.cut {
		case "response", "tamper", "live", "successor":
			return api.Task{}, errSettlementCut
		case "generation":
			task.Claim.Generation++
		case "active":
			task.Claim.Status = api.ClaimActive
		}
	}
	return task, err
}

func TestLaunchAbandonmentRecovery(t *testing.T) {
	for _, cut := range []string{"response", "save", "tamper", "generation", "active", "release", "before-release", "live", "successor"} {
		t.Run(cut, func(t *testing.T) {
			rig := newBreakpointRig(t)
			task, order := rig.acceptOrder(t, "bp-settlement")
			s := rig.target
			req := api.ClaimRequest{ClientID: s.Client.ClientID(), ExecutionID: "first", Owner: "codex", PolicyRevision: s.PolicyRevision(), BranchMode: s.BranchMode(), StartOrderID: order.ID, Start: &api.StartInput{Session: "codex pending"}}
			takeover := cut == "release" || cut == "before-release"
			if takeover {
				first, err := s.Project.Claim(t.Context(), client.NewKey(), task.TaskID, req)
				if err != nil {
					t.Fatal(err)
				}
				rig.advance(180 * time.Second)
				rig.heartbeatTarget(t)
				s = rig.requester
				req = api.ClaimRequest{ClientID: s.Client.ClientID(), Owner: "claude", PolicyRevision: s.PolicyRevision(), BranchMode: s.BranchMode(), ExpectedGeneration: first.Claim.Generation, ExpectedRevision: first.Task.Revision, Decision: "user authorized takeover"}
			}
			j, _, err := s.BeginAction("task-launch", task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			defer j.Close()
			req.ExecutionID = j.Value.ExecutionID
			if err := freezeRemoteLaunch(j, task.TaskID, req, nil, takeover, ""); err != nil {
				t.Fatal(err)
			}
			grant, err := replayLaunchGrant(t.Context(), s, j)
			if err != nil {
				t.Fatal(err)
			}
			probe := &settlementProbe{ProjectService: s.Project, cut: cut}
			s.Project = probe
			if cut == "release" {
				probe.cut = "response"
			}
			if cut == "save" {
				orig := saveAbandonmentReceipt
				t.Cleanup(func() { saveAbandonmentReceipt = orig })
				saveAbandonmentReceipt = func(*remote.ActionJournal) error { saveAbandonmentReceipt = orig; return errSettlementCut }
			}
			if cut == "live" {
				j.Value.Phase, j.Value.AgentCommand = "launching", remote.AgentCommandSent
				c := remote.Credential{ServerURL: s.ServerURL, ClientID: req.ClientID, ProjectID: s.Info.ID, TaskID: task.TaskID, ExecutionID: req.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
				if err := s.SaveCredential(c); err != nil {
					t.Fatal(err)
				}
				err = abandonUnlaunchedGeneration(t.Context(), s, c, false, j, "delivery failed and closed")
			} else {
				err = recoverRemoteLaunch(t.Context(), s, j)
			}
			if err == nil || len(j.Value.Result) == 0 || j.Value.Phase == "failed" || len(probe.keys) != 1 {
				t.Fatalf("cut not reached: phase=%s calls=%d err=%v", j.Value.Phase, len(probe.keys), err)
			}
			if cut != "generation" && cut != "active" && !errors.Is(err, errSettlementCut) {
				t.Fatal(err)
			}
			before, err := s.Project.Show(t.Context(), task.TaskID)
			if err != nil || before.Claim == nil || api.ClaimStands(before.Claim.Status) != (cut == "before-release") {
				t.Fatalf("unsettled service claim %v %v", before.Claim, err)
			}
			if _, found, err := s.Credential(task.TaskID); err != nil || found != (cut != "save") {
				t.Fatalf("credential after cut %v %v", found, err)
			}
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
			rig.advance(180 * time.Second)
			if cut == "successor" {
				next := req
				next.ExecutionID, next.StartOrderID, next.ExpectedRevision = "new-execution", "", before.Revision
				grant, err := s.Project.Claim(t.Context(), client.NewKey(), task.TaskID, next)
				if err != nil {
					t.Fatal(err)
				}
				before = grant.Task
				c := remote.Credential{ServerURL: s.ServerURL, ClientID: next.ClientID, ProjectID: s.Info.ID, TaskID: task.TaskID, ExecutionID: next.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
				if err := s.SaveCredential(c); err != nil {
					t.Fatal(err)
				}
			}
			retry, fresh, err := s.BeginAction("task-launch", task.TaskID)
			if err != nil || fresh {
				t.Fatalf("reopen: %v %v", fresh, err)
			}
			defer retry.Close()
			if cut == "tamper" {
				original := retry.Value
				for _, corrupt := range []func(*remote.LocalAction){
					func(a *remote.LocalAction) { a.AgentCommand = remote.AgentCommandSent },
					func(a *remote.LocalAction) { a.ClaimInput = nil },
					func(a *remote.LocalAction) { a.ClaimKey = client.NewKey() },
					func(a *remote.LocalAction) { a.Takeover = true },
					func(a *remote.LocalAction) { a.Result = []byte(`{"TaskID":"x","Agent":"codex","Launcher":"tmux"}`) },
				} {
					retry.Value = original
					corrupt(&retry.Value)
					if err := recoverAbandonment(t.Context(), s, retry); err == nil || len(probe.keys) != 1 || retry.Value.Phase == "failed" {
						t.Fatalf("accepted changed intent: %v", err)
					}
				}
				return
			}
			err = recoverRemoteLaunch(t.Context(), s, retry)
			if retry.Value.Phase != "failed" || len(retry.Value.Result) != 0 || retry.Value.ExecutionID != req.ExecutionID || retry.Value.ClaimKey != j.Value.ClaimKey {
				t.Fatalf("incomplete replay: phase=%s err=%v", retry.Value.Phase, err)
			}
			if cut == "before-release" {
				if len(probe.keys) != 3 || probe.keys[0] != probe.keys[1] || probe.keys[1] == probe.keys[2] || probe.updates[1].ObservationTicket == probe.updates[2].ObservationTicket {
					t.Fatal("expected exact retry then renewed release ticket")
				}
			} else if len(probe.keys) != 2 || probe.keys[0] == "" || probe.keys[0] != probe.keys[1] || !reflect.DeepEqual(probe.updates[0], probe.updates[1]) {
				t.Fatal("unstable replay")
			}
			after, err := s.Project.Show(t.Context(), task.TaskID)
			if err != nil || after.Revision != before.Revision || api.ClaimStands(after.Claim.Status) != (cut == "successor") || after.Claim.Generation != before.Claim.Generation {
				t.Fatalf("duplicate settlement %v %v", after.Claim, err)
			}
			if latest, found, err := s.Credential(task.TaskID); err != nil || found != (cut == "successor") || found && latest.ExecutionID != "new-execution" {
				t.Fatalf("credential retained %v %v", found, err)
			}
		})
	}
}
