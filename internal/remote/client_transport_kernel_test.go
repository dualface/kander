package remote

import (
	"context"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientrebind"
)

func TestClientTransportRefusesPrematureRebindRegistration(t *testing.T) {
	r := rebindProtocol{state: clientrebind.Initial(clientrebind.Params{})}
	register := clientrebind.Register{Requested: true}
	for _, event := range []clientrebind.Event{
		clientrebind.Inspect{Compatible: true, Repository: true, Bound: true},
		clientrebind.Prompt{Yes: true},
		clientrebind.CompareSwap{TargetValid: true, Confirmed: true, NotCancelled: true},
		clientrebind.Committed{Accepted: true},
	} {
		if r.advance(register) {
			t.Fatalf("registered before %T", event)
		}
		if !r.advance(event) {
			t.Fatalf("refused %T", event)
		}
	}
	if !r.advance(register) {
		t.Fatal("did not register after commit")
	}
}

func TestClientTransportEvidenceRequiresCanonicalAndConfirmedTask(t *testing.T) {
	const project = "project"
	const task = "20261212-example-task"
	scope := api.EvidenceCleanup{Ready: true, Terminated: []string{task}}
	ref := api.DeliveryRef(project, task, 1, strings.Repeat("a", 40))
	for _, gc := range []bool{false, true} {
		for _, confirmed := range []bool{false, true} {
			o, err := newEvidenceOwnership(project, scope, evidenceCleanupOptions{terminated: gc, confirmed: func(got string) bool {
				if !gc || got != task {
					t.Fatalf("unexpected GC observation for %q", got)
				}
				return confirmed
			}})
			if err != nil {
				t.Fatal(err)
			}
			if o.owns(ref) != (gc && confirmed) {
				t.Fatalf("wrong ownership for gc=%t confirmed=%t", gc, confirmed)
			}
			for _, bad := range []string{strings.Replace(ref, "/g1/", "/g01/", 1), ref + "/nested", ref + "0"} {
				if o.owns(bad) {
					t.Fatalf("eligible task authorized %s", bad)
				}
			}
		}
	}
}

type transportDeliveryService struct {
	ProjectService
	value api.DeliveryEvidence
}

func (s transportDeliveryService) Delivery(context.Context, string, string) (api.DeliveryEvidence, error) {
	return s.value, nil
}

func TestClientTransportMismatchedReceiptCannotFetch(t *testing.T) {
	const task = "20261212-example-task"
	commit := strings.Repeat("a", 40)
	project := api.Project{ID: "project", Remote: "https://example.invalid/test"}
	for _, differentTask := range []bool{false, true} {
		evidence := api.DeliveryEvidence{Remote: project.Remote, Generation: 1, TaskID: task, Commit: commit, Ref: api.DeliveryRef(project.ID, task, 1, commit)}
		if differentTask {
			evidence.TaskID = "20261212-other-task"
		} else {
			evidence.Commit = strings.Repeat("b", 40)
		}
		session := Session{Info: project, Project: transportDeliveryService{value: evidence}}
		if _, err := session.FetchDelivery(t.Context(), t.TempDir(), task, commit); err == nil || err.Error() != config.Text("remote.git_delivery_mismatch") {
			t.Fatalf("mismatched receipt reached transport: %v", err)
		}
	}
}
