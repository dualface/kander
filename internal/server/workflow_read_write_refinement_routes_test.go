package server_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// Exercise route pairs which can produce superficially similar task views.
// A rejected write must leave the authoritative projection unchanged.
func TestWorkflowRouteRefinement(t *testing.T) {
	ctx := t.Context()
	t.Run("RegistrationAndRequestConfirmation", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		c, err := client.New(f.http.URL, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		before, err := p.Info(ctx)
		if err != nil || before.Remote != "git@example.invalid:demo.git" {
			t.Fatalf("binding %q: %v", before.Remote, err)
		}
		_, err = c.Register(ctx, before.Name, "git@example.invalid:other.git")
		expectCode(t, err, api.CodeProjectMismatch)
		after, err := c.ProjectByName(ctx, before.Name)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("rejected registration changed binding: %+v %v", after, err)
		}
		request, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "rw-confirm", Title: "Verify confirmation", Description: "Original request"})
		if err != nil || request.State != "backlog" {
			t.Fatalf("request: %s %v", request.State, err)
		}
		text := strings.ReplaceAll(request.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		card, err := p.PutDocument(ctx, "", request.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: request.Revision}, nil)
		if err != nil {
			t.Fatal(err)
		}
		confirm := func(rev uint64) (api.Task, error) {
			return p.Confirm(ctx, "", card.TaskID, api.Confirm{ExpectedRevision: rev, ConfirmedBy: "Alice"})
		}
		if _, err := confirm(request.Revision); err == nil {
			t.Fatal("accepted stale request revision")
		}
		got, err := confirm(card.Revision)
		if err != nil || got.State != "todo" || got.Revision <= card.Revision || got.Claim != nil {
			t.Fatalf("confirm: %s rev %d %v", got.State, got.Revision, err)
		}
		current, err := p.Show(ctx, card.TaskID)
		if err != nil || current.Revision != got.Revision || current.State != "todo" {
			t.Fatalf("read confirmation: %s %v", current.State, err)
		}
	})
	t.Run("AttestationAndPassiveExpiry", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		task := withTaskBranch(t, p, todoTask(t, p, "rw-delivery"))
		g, err := claim(t, p, task.TaskID, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		proof := client.Claim{Token: g.Token, Generation: g.Claim.Generation}
		d := deliveryProbe{t: t, f: f, p: p, task: task.TaskID}
		commit := strings.Repeat("a", 40)
		evidence := d.evidence(g, commit, g.Task.Revision)
		if _, err := p.PublishDelivery(ctx, "", evidence, proof); err != nil {
			t.Fatal(err)
		}
		stored, err := p.Delivery(ctx, task.TaskID, commit)
		if err != nil || stored.CardRevision != g.Task.Revision || stored.ExecutionID != g.Claim.ExecutionID {
			t.Fatalf("delivery: %+v %v", stored, err)
		}
		evidence.CardRevision++
		if _, err := p.PublishDelivery(ctx, "", evidence, proof); err == nil {
			t.Fatal("accepted a future revision")
		}
		check := func(status string) {
			t.Helper()
			got, err := p.Show(ctx, task.TaskID)
			if err != nil || got.State != g.Task.State || got.Revision != g.Task.Revision || got.Claim == nil || got.Claim.Status != status || !got.Claim.ExpiresAt.Equal(g.Claim.ExpiresAt) || got.Claim.Generation != g.Claim.Generation {
				t.Fatalf("want %s without card or deadline change, got %s rev %d claim %+v, %v", status, got.State, got.Revision, got.Claim, err)
			}
		}
		f.clock.advance(g.Claim.ExpiresAt.Sub(f.clock.now()) - time.Nanosecond)
		check("active")
		f.clock.advance(time.Nanosecond)
		check("lapsed")
	})
	t.Run("RollbackRetainsMembershipAndHistory", func(t *testing.T) {
		f := newRemovalFixture(t)
		id, untouched := f.members[0], f.members[1]
		g, proof := startClaim(t, f.host, id)
		rolled, err := f.host.Execution(ctx, "", id, api.ExecutionUpdate{Action: api.ExecutionRollback}, proof)
		if err != nil || rolled.State != "todo" || rolled.Claim == nil || rolled.Claim.Generation != g.Claim.Generation || rolled.Claim.Status == "active" {
			t.Fatalf("rollback: %s %+v %v", rolled.State, rolled.Claim, err)
		}
		if _, err := f.remove(t, "refuse-started", f.request(id), f.proof); err == nil {
			t.Fatal("removed a previously started card")
		}
		r := f.request(untouched)
		next, err := f.remove(t, "remove-new", r, f.proof)
		if err != nil || len(next.Members) != len(f.members)-1 || len(next.Removals) != 1 || next.Removals[0].TaskID != untouched {
			t.Fatalf("remove: %v %v", next.Removals, err)
		}
		for task, want := range map[string]string{id: r.GroupID, untouched: ""} {
			got, err := f.host.Show(ctx, task)
			if err != nil || got.State != "todo" || board.TaskGroupFrom(got.Text) != want || (got.Claim == nil) != (task == untouched) {
				t.Fatalf("group or history mismatch for %s: %v", task, err)
			}
		}
	})
}
