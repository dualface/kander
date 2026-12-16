package server_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestWorkflowRouteRefinement(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	t.Run("RegistrationAndRequestConfirmation", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		c, err := client.New(f.http.URL, "host-b")
		testassert.NoErr(t, err)

		before, err := p.Info(ctx)
		testassert.False(t, err != nil || before.Remote != "git@example.invalid:demo.git", "binding %q: %v", before.Remote, err)

		_, err = c.Register(ctx, before.Name, "git@example.invalid:other.git")
		expectCode(t, err, api.CodeProjectMismatch)
		after, err := c.ProjectByName(ctx, before.Name)
		testassert.False(t, err != nil || !reflect.DeepEqual(before, after), "rejected registration changed binding: %+v %v", after, err)

		request, err := p.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "rw-confirm", Title: "Verify confirmation", Description: "Original request"})
		testassert.False(t, err != nil || request.State != "backlog", "request: %s %v", request.State, err)

		text := strings.ReplaceAll(request.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		card, err := p.PutDocument(ctx, "", request.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: request.Revision}, nil)
		testassert.NoErr(t, err)

		confirm := func(rev uint64) (api.Task, error) {
			return p.Confirm(ctx, "", card.TaskID, api.Confirm{ExpectedRevision: rev, ConfirmedBy: "Alice"})
		}
		testassert.Err(t, testassert.ErrOf(confirm(request.Revision)), "accepted stale request revision")

		got, err := confirm(card.Revision)
		testassert.False(t, err != nil || got.State != "todo" || got.Revision <= card.Revision || got.Claim != nil, "confirm: %s rev %d %v", got.State, got.Revision, err)

		current, err := p.Show(ctx, card.TaskID)
		testassert.False(t, err != nil || current.Revision != got.Revision || current.State != "todo", "read confirmation: %s %v", current.State, err)
	})
	t.Run("AttestationAndPassiveExpiry", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		task := withTaskBranch(t, p, todoTask(t, p, "rw-delivery"))
		g, err := claim(t, p, task.TaskID, "host-a")
		testassert.NoErr(t, err)

		proof := client.Claim{Token: g.Token, Generation: g.Claim.Generation}
		d := deliveryProbe{t: t, f: f, p: p, task: task.TaskID}
		commit := strings.Repeat("a", 40)
		evidence := d.evidence(g, commit, g.Task.Revision)
		testassert.NoErr(t, testassert.ErrOf(p.PublishDelivery(ctx, "", evidence, proof)))

		stored, err := p.Delivery(ctx, task.TaskID, commit)
		testassert.False(t, err != nil || stored.CardRevision != g.Task.Revision || stored.ExecutionID != g.Claim.ExecutionID, "delivery: %+v %v", stored, err)

		evidence.CardRevision++
		testassert.Err(t, testassert.ErrOf(p.PublishDelivery(ctx, "", evidence, proof)), "accepted a future revision")

		check := func(status string) {
			t.Helper()
			got, err := p.Show(ctx, task.TaskID)
			testassert.False(t, err != nil || got.State != g.Task.State || got.Revision != g.Task.Revision || got.Claim == nil || got.Claim.Status != status || !got.Claim.ExpiresAt.Equal(g.Claim.ExpiresAt) || got.Claim.Generation != g.Claim.Generation, "want %s without card or deadline change, got %s rev %d claim %+v, %v", status, got.State, got.Revision, got.Claim, err)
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
		testassert.False(t, err != nil || rolled.State != "todo" || rolled.Claim == nil || rolled.Claim.Generation != g.Claim.Generation || rolled.Claim.Status == "active", "rollback: %s %+v %v", rolled.State, rolled.Claim, err)
		testassert.Err(t, testassert.ErrOf(f.remove(t, "refuse-started", f.request(id), f.proof)), "removed a previously started card")

		r := f.request(untouched)
		next, err := f.remove(t, "remove-new", r, f.proof)
		testassert.False(t, err != nil || len(next.Members) != len(f.members)-1 || len(next.Removals) != 1 || next.Removals[0].TaskID != untouched, "remove: %v %v", next.Removals, err)

		for task, want := range map[string]string{id: r.GroupID, untouched: ""} {
			got, err := f.host.Show(ctx, task)
			testassert.False(t, err != nil || got.State != "todo" || board.TaskGroupFrom(got.Text) != want || (got.Claim == nil) != (task == untouched), "group or history mismatch for %s: %v", task, err)
		}
	})
}
