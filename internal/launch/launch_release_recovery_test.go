package launch

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
)

type releaseProbe struct {
	remote.ProjectService
	keys                     []string
	updates                  []api.ExecutionUpdate
	block, lose, readFailure bool
}

func (p *releaseProbe) Execution(ctx context.Context, key, id string, u api.ExecutionUpdate, c client.Claim) (api.Task, error) {
	p.keys = append(p.keys, key)
	p.updates = append(p.updates, u)
	if p.block {
		return api.Task{}, errSettlementCut
	}
	task, err := p.ProjectService.Execution(ctx, key, id, u, c)
	if err == nil && p.lose {
		return api.Task{}, errSettlementCut
	}
	return task, err
}

func (p *releaseProbe) ExecutionState(ctx context.Context, id string, c client.Claim) (api.ExecutionState, error) {
	if p.readFailure {
		return api.ExecutionState{}, errSettlementCut
	}
	return p.ProjectService.ExecutionState(ctx, id, c)
}

func TestLaunchReleaseRecovery(t *testing.T) {
	for _, cut := range []string{"edit", "repeated", "sync", "refresh-sync", "successor", "sent", "confirmed"} {
		t.Run(cut, func(t *testing.T) {
			rig := newBreakpointRig(t)
			task, order := rig.acceptOrder(t, "bp-refresh")
			id := task.TaskID
			prev := rig.target
			first, err := prev.Project.Claim(t.Context(), client.NewKey(), id, api.ClaimRequest{ClientID: prev.Client.ClientID(), ExecutionID: "first", Owner: "codex", PolicyRevision: prev.PolicyRevision(), BranchMode: prev.BranchMode(), StartOrderID: order.ID, Start: &api.StartInput{Session: "codex pending"}})
			if err != nil {
				t.Fatal(err)
			}
			rig.advance(180 * time.Second)
			s := rig.requester
			j, _, err := s.BeginAction("task-launch", id)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if j != nil {
					_ = j.Close()
				}
			}()
			req := api.ClaimRequest{ClientID: s.Client.ClientID(), ExecutionID: j.Value.ExecutionID, Owner: "claude", PolicyRevision: s.PolicyRevision(), BranchMode: s.BranchMode(), ExpectedGeneration: first.Claim.Generation, ExpectedRevision: first.Task.Revision, Decision: "user authorized takeover", Start: &api.StartInput{Session: "claude pending"}}
			if err := freezeRemoteLaunch(j, id, req, nil, true, ""); err != nil {
				t.Fatal(err)
			}
			grant, err := replayLaunchGrant(t.Context(), s, j)
			if err != nil {
				t.Fatal(err)
			}
			c := remote.Credential{ServerURL: s.ServerURL, ClientID: req.ClientID, ProjectID: s.Info.ID, TaskID: id, ExecutionID: req.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
			probe := &releaseProbe{ProjectService: s.Project, block: cut != "sync"}
			s.Project = probe
			reopen := func() {
				t.Helper()
				if err := j.Close(); err != nil {
					t.Fatal(err)
				}
				var fresh bool
				j, fresh, err = s.BeginAction("task-launch", id)
				if err != nil || fresh || len(j.Value.Result) == 0 {
					t.Fatalf("missing intent fresh=%t err=%v", fresh, err)
				}
			}
			retry := func() error { reopen(); return recoverRemoteLaunch(t.Context(), s, j) }
			if cut == "sync" {
				restore := remote.UseActionSyncForTest(func(root, path string) error { return errSettlementCut })
				t.Cleanup(restore)
				for i := 0; i < 3; i++ {
					if i > 0 {
						reopen()
					}
					if err := recoverRemoteLaunch(t.Context(), s, j); !errors.Is(err, errSettlementCut) || len(probe.keys) != 0 {
						t.Fatalf("sent despite failed flush %d: calls=%d err=%v", i, len(probe.keys), err)
					}
				}
				restore()
				err := retry()
				if len(probe.keys) != 1 || j.Value.Phase != "failed" {
					t.Fatalf("flush recovery failed: %v", err)
				}
				return
			}
			if cut == "sent" {
				j.Value.Phase, j.Value.AgentCommand = "launching", remote.AgentCommandSent
				if err := s.SaveCredential(c); err != nil {
					t.Fatal(err)
				}
				err = abandonUnlaunchedGeneration(t.Context(), s, c, true, j, "")
			} else {
				err = recoverRemoteLaunch(t.Context(), s, j)
			}
			if !errors.Is(err, errSettlementCut) || len(probe.keys) != 1 {
				t.Fatalf("before submit: %v", err)
			}
			probe.block = false
			current, err := s.Project.Show(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			text := strings.Replace(current.Text, "## DISCUSSION\n", "## DISCUSSION\n\nUser clarification after takeover.\n", 1)
			edited, err := s.Project.PutDocument(t.Context(), client.NewKey(), id, api.Document{Path: "spec.md", Text: text, ExpectedRevision: current.Revision}, c.Claim())
			if err != nil || edited.Revision == current.Revision || !strings.Contains(edited.Text, "User clarification") {
				t.Fatalf("edit: %v", err)
			}
			switch cut {
			case "successor":
				rig.advance(180 * time.Second)
				successor, err := prev.Project.Takeover(t.Context(), client.NewKey(), id, api.ClaimRequest{ClientID: prev.Client.ClientID(), ExecutionID: "successor", Owner: "codex", ExpectedGeneration: c.Generation, ExpectedRevision: edited.Revision, Decision: "new user action", BranchMode: prev.BranchMode()})
				if err != nil {
					t.Fatal(err)
				}
				err = retry()
				after, readErr := prev.Project.Show(t.Context(), id)
				if err == nil || readErr != nil || len(probe.keys) != 2 || j.Value.Phase == "failed" || len(j.Value.Result) == 0 || !reflect.DeepEqual(after.Claim, successor.Task.Claim) {
					t.Fatalf("successor touched: %v %v claim=%+v", err, readErr, after.Claim)
				}
				return
			case "confirmed", "sent":
				if cut == "confirmed" {
					if _, err := probe.ProjectService.Execution(t.Context(), client.NewKey(), id, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *c.Claim()); err != nil {
						t.Fatal(err)
					}
				}
				requireUnresolved(t, retry())
				if j.Value.Phase != "unresolved" || len(j.Value.Result) != 0 || len(probe.keys) != 2 {
					t.Fatalf("bad fence %s calls=%d", j.Value.Phase, len(probe.keys))
				}
				if err := j.Close(); err != nil {
					t.Fatal(err)
				}
				disk, found, err := s.PeekAction("task-launch", id)
				if err != nil || !found || disk.Phase != "unresolved" || len(disk.Result) != 0 {
					t.Fatalf("missing durable fence: %v", err)
				}
				if _, found, err := s.Credential(id); err != nil || !found {
					t.Fatalf("lost unresolved credential: %v", err)
				}
				return
			case "refresh-sync":
				flushes := 0
				restore := remote.UseActionSyncForTest(func(root, path string) error {
					flushes++
					if flushes == 2 {
						return errSettlementCut
					}
					return nil
				})
				t.Cleanup(restore)
				if err := retry(); !errors.Is(err, errSettlementCut) || len(probe.keys) != 2 || flushes != 2 {
					t.Fatalf("sent refreshed intent before sync: calls=%d flushes=%d err=%v", len(probe.keys), flushes, err)
				}
				restore()
			case "repeated":
				probe.readFailure = true
				if err := retry(); !errors.Is(err, errSettlementCut) || len(probe.keys) != 2 || len(j.Value.Result) == 0 {
					t.Fatalf("lost intent on read failure: %v", err)
				}
				probe.readFailure = false
				probe.lose = true
				if err := retry(); !errors.Is(err, errSettlementCut) || len(probe.keys) != 4 || len(j.Value.Result) == 0 {
					t.Fatalf("lost refreshed intent: %v", err)
				}
				probe.lose = false
			}
			err = retry()
			if j.Value.Phase != "failed" || len(j.Value.Result) != 0 {
				t.Fatalf("recovery failed %s %v", j.Value.Phase, err)
			}
			n := len(probe.keys)
			if cut != "repeated" && n != 3 {
				t.Fatalf("unexpected calls: %v", probe.keys)
			}
			if n < 3 || probe.keys[0] != probe.keys[1] || probe.keys[0] == probe.keys[n-1] || probe.updates[n-1].ExpectedRevision != edited.Revision || probe.updates[0].ObservationTicket == probe.updates[n-1].ObservationTicket {
				t.Fatalf("unexpected retry sequence %v", probe.keys)
			}
			if cut == "repeated" && (n != 5 || probe.keys[2] != probe.keys[0] || probe.keys[3] != probe.keys[4] || !reflect.DeepEqual(probe.updates[3], probe.updates[4])) {
				t.Fatal("unstable replay after refresh")
			}
			if _, found, err := s.Credential(id); err != nil || found {
				t.Fatalf("released credential remains: %v", err)
			}
			after, err := s.Project.Show(t.Context(), id)
			if err != nil || after.Claim == nil || after.Text != edited.Text || after.Revision != edited.Revision || after.Claim.Status != api.ClaimLost || after.Claim.Generation != c.Generation {
				t.Fatalf("lost changes or claim not released: %v %+v", err, after.Claim)
			}
		})
	}
}
