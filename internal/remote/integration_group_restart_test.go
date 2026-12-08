package remote_test

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
)

type integrationCut struct {
	name, action, phase string
	committed, pushed   bool
	downtime            time.Duration
}

func TestGroupDeliverySurvivesServerRestart(t *testing.T) {
	for _, cut := range []integrationCut{
		{"intent-before-push", "pushing", "pushing", true, false, 0},
		{"push-before-confirm", "confirm", "pushing", false, true, 0},
		{"expired-uncommitted-confirm", "confirm", "pushing", false, true, time.Minute},
		{"lost-confirmation-response", "confirm", "integrated", true, true, time.Minute},
	} {
		t.Run(cut.name, func(t *testing.T) { testGroupRestart(t, cut) })
	}
}

func (f *integrationFixture) targetLog(ref string) []string {
	return strings.Fields(deliveryGit(f.t, f.bare, "reflog", "show", "--format=%H", ref))
}

func prepareReviewedGroup(t *testing.T, g *redeliverGroup) (api.Task, []string) {
	t.Helper()
	ctx, f := t.Context(), g.f
	archived, err := f.a.Project.Move(ctx, "", g.ids[2], api.Move{State: "archived", Result: "cancelled", Reason: "member withdrawn", Decision: "fixture decision"}, g.owners[2].Claim())
	if err != nil {
		t.Fatal(err)
	}
	if archived.State != "archived" || !strings.Contains(archived.Text, "- RESULT: cancelled") {
		t.Fatalf("withdrawn card: %+v", archived)
	}
	g.reviewContributors(t, 2)
	for i := range 2 {
		g.prepareCompletion(t, i)
	}
	deliveryGit(t, f.bare, "config", "core.logAllRefUpdates", "true")
	return archived, f.targetLog(g.options.TargetRef)
}

func interruptReviewedGroup(t *testing.T, g *redeliverGroup, cut integrationCut, observe func(string, api.IntegrationCommand)) (api.Task, api.Integration, []string) {
	t.Helper()
	ctx, f := t.Context(), g.f
	archived, initialLog := prepareReviewedGroup(t, g)
	pushedLog := append([]string{f.commit}, initialLog...)
	var enabled atomic.Bool
	enabled.Store(true)
	fault := interruptIntegrationAction(t, cut.action, cut.committed, &enabled, observe)
	var interrupted atomic.Bool
	f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if !fault(w, r, next) {
			return false
		}
		interrupted.Store(true)
		return true
	}
	_, err := f.a.Integrate(ctx, f.first, g.options)
	if err == nil || !interrupted.Load() {
		t.Fatalf("did not interrupt %s: %v", cut.action, err)
	}
	enabled.Store(false)

	before := currentIntegration(t, g)
	if before.Phase != cut.phase {
		t.Fatalf("at interruption: %+v", before)
	}
	wantHead, wantLog := f.base, initialLog
	if cut.pushed {
		wantHead, wantLog = f.commit, pushedLog
	}
	if head, log := f.targetHead(), f.targetLog(g.options.TargetRef); head != wantHead || !slices.Equal(log, wantLog) {
		t.Fatalf("at interruption head=%s reflog=%v", head, log)
	}
	checkRestartReceipts(t, g, before, cut.phase == "integrated")

	return archived, before, pushedLog
}

func testGroupRestart(t *testing.T, cut integrationCut) {
	t.Helper()
	ctx := t.Context()
	g := newClaimedDeliveryGroup(t, "20261208-restart-group")
	f := g.f
	archived, before, pushedLog := interruptReviewedGroup(t, g, cut, nil)
	// Keep the address and private journals. Reopen the board on disk and
	// build fresh client transports without retaining an in-memory result.
	f.restartServer(cut.downtime)
	for _, session := range []*remote.Session{f.a, f.b} {
		c, err := client.New(session.ServerURL, session.Client.ClientID())
		if err != nil {
			t.Fatal(err)
		}
		c.Retries = 0
		session.Client, session.Project = c, c.Project(session.Info.ID)
	}
	restored := currentIntegration(t, g)
	if restored.Phase != before.Phase || restored.Generation != before.Generation || restored.Request.ExecutionID != before.Request.ExecutionID {
		t.Fatalf("persisted interruption changed: %+v -> %+v", before, restored)
	}
	checkRestartReceipts(t, g, restored, cut.phase == "integrated")
	if cut.pushed && restored.Phase == "pushing" {
		checkPrematureCompletion(t, g)
	}
	if cut.downtime > 0 && !cut.committed {
		_, err := f.a.Integrate(ctx, f.first, g.options)
		if !api.IsCode(err, api.CodeEvidenceIncomplete) || !strings.Contains(err.Error(), "observation is stale") {
			t.Fatalf("expired confirmation observation: %v", err)
		}
	}
	final, err := f.a.Integrate(ctx, f.first, g.options)
	if err != nil || final.Phase != "integrated" || final.Request.ExecutionID != before.Request.ExecutionID || final.Generation != before.Generation || final.ObservedTarget != f.commit {
		t.Fatalf("recovery: %+v, %v", final, err)
	}
	checkRestartReceipts(t, g, final, true)
	if len(final.Request.Members) != 3 {
		t.Fatalf("confirmed roster: %+v", final.Request.Members)
	}
	checkCompletionReplay(t, g, final, archived)
	if head, log := f.targetHead(), f.targetLog(g.options.TargetRef); head != f.commit || !slices.Equal(log, pushedLog) {
		t.Fatalf("expected one target advance: head=%s log=%v", head, log)
	}
}

func checkPrematureCompletion(t *testing.T, g *redeliverGroup) {
	t.Helper()
	ctx := t.Context()
	for i := range 2 {
		project, id := g.session(i).Project, g.ids[i]
		before, err := project.Show(ctx, id)
		if err != nil || before.State != "review" {
			t.Fatalf("expected reviewed member: %+v %v", before, err)
		}
		_, err = project.Move(ctx, "", id, api.Move{State: "done", Result: "completed"}, g.owners[i].Claim())
		if !api.IsCode(err, api.CodeNotFound) || !strings.Contains(err.Error(), "no published final integration") {
			t.Fatalf("expected refusal for missing confirmation of %s: %v", id, err)
		}
		after, err := project.Show(ctx, id)
		if err != nil || after.State != before.State || after.Revision != before.Revision || after.Text != before.Text {
			t.Fatalf("premature completion changed %s: %+v %v", id, after, err)
		}
	}
}

func checkRestartReceipts(t *testing.T, g *redeliverGroup, record api.Integration, confirmed bool) {
	t.Helper()
	for i, id := range g.ids {
		receipt, err := g.f.b.Project.TaskIntegration(t.Context(), id)
		if !confirmed || i == 2 {
			if !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("unexpected receipt for %s: %+v %v", id, receipt, err)
			}
			continue
		}
		if err != nil || receipt.Request.ExecutionID != record.Request.ExecutionID || receipt.Generation != record.Generation || receipt.ObservedTarget != g.f.commit {
			t.Fatalf("receipt for %s: %+v %v", id, receipt, err)
		}
	}
}

func currentIntegration(t *testing.T, g *redeliverGroup) api.Integration {
	t.Helper()
	v, err := g.f.b.Project.Integration(t.Context(), api.IntegrationID(g.options.TargetRef))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func checkCompletionReplay(t *testing.T, g *redeliverGroup, final api.Integration, archived api.Task) {
	t.Helper()
	f, ctx := g.f, t.Context()
	// Capture the keys of the actual MoveTask requests. Replaying each service
	// mutation after the holder is released must return its original receipt.
	keys := make(chan string, 2)
	f.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/move") {
			select {
			case keys <- r.Header.Get(api.HeaderIdempotencyKey):
			default:
				t.Error("more completion requests than members")
			}
		}
		return false
	}
	var done [2]api.Task
	var moveKeys [2]string
	for i := range done {
		done[i] = g.moveDone(t, i)
		select {
		case moveKeys[i] = <-keys:
		default:
			t.Fatal("completion request missing")
		}
		if moveKeys[i] == "" {
			t.Fatal("completion key missing")
		}
		if done[i].OperationID == "" || !strings.Contains(done[i].Text, "- RESULT: completed") || done[i].MoveReceipt == nil {
			t.Fatalf("incomplete move result: %+v", done[i])
		}
	}
	f.intercept = nil
	replayed, err := f.a.Integrate(ctx, f.first, g.options)
	if err != nil || !reflect.DeepEqual(replayed, final) {
		t.Fatalf("replayed integration: %+v %v", replayed, err)
	}
	checkRestartReceipts(t, g, replayed, true)
	for i, card := range done {
		got, err := g.session(i).Project.Move(ctx, moveKeys[i], card.TaskID, api.Move{State: "done", Result: "completed"}, g.owners[i].Claim())
		if err != nil || got.TaskID != card.TaskID || got.State != card.State || got.Text != card.Text ||
			got.Revision != card.Revision || got.OperationID != card.OperationID || !reflect.DeepEqual(got.MoveReceipt, card.MoveReceipt) {
			t.Fatalf("replayed completion: %+v %v", got, err)
		}
	}
	for _, card := range []api.Task{done[0], done[1], archived} {
		got, err := f.b.Project.Show(ctx, card.TaskID)
		if err != nil || got.State != card.State || got.Text != card.Text || got.Revision != card.Revision {
			t.Fatalf("replay changed %s: %+v %v", card.TaskID, got, err)
		}
	}
}
