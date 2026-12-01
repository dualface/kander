package server_test

import (
	"slices"
	"testing"

	"github.com/dualface/kander/v2/api"
)

// The cleanup scope is empty until a standalone card is terminal; a group answers
// for its members, and identities are validated before anything is read.
func TestEvidenceCleanupScopeWaitsForCompletion(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	task := todoTask(t, p, "cleanup-scope")
	if value, err := p.TaskEvidenceCleanup(t.Context(), task.TaskID); err != nil || value.Ready || len(value.Tasks) != 0 || len(value.Sources) != 0 {
		t.Fatalf("scope of a todo card: %+v %v", value, err)
	}
	member := todoTask(t, p, "cleanup-member", "20261125-cleanup-scope-group")
	if value, err := p.TaskEvidenceCleanup(t.Context(), member.TaskID); err != nil || value.Ready {
		t.Fatalf("scope of an unfinished group member: %+v %v", value, err)
	}
	if value, err := p.GroupEvidenceCleanup(t.Context(), "20261125-cleanup-scope-group"); err != nil || value.Ready {
		t.Fatalf("scope of an unfinished group: %+v %v", value, err)
	}
	if _, err := p.GroupEvidenceCleanup(t.Context(), "Not-A-Group"); !api.IsCode(err, api.CodeInvalidRequest) {
		t.Fatalf("invalid group identity: %v", err)
	}
	if _, err := p.TaskEvidenceCleanup(t.Context(), "20991231-missing-task"); err == nil {
		t.Fatal("a missing card answered")
	}
}

func TestEvidenceCleanupTerminatedScope(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	group := "20261201-terminated-cleanup-group"
	var terminated []string
	for _, state := range []string{"archived", "trash"} {
		for _, membership := range []string{"", group} {
			task := todoTask(t, p, "cleanup-"+state+map[bool]string{true: "-member"}[membership != ""], membership)
			result := "cancelled"
			if state == "trash" {
				result = "trashed"
			}
			if _, err := p.Move(t.Context(), "", task.TaskID, api.Move{State: state, Result: result, Reason: "fixture termination", Decision: "fixture decision"}, nil); err != nil {
				t.Fatal(err)
			}
			if membership == "" {
				scope, err := p.TaskEvidenceCleanup(t.Context(), task.TaskID)
				if err != nil || !scope.Ready || len(scope.Tasks) != 0 || len(scope.Terminated) != 1 || scope.Terminated[0] != task.TaskID {
					t.Fatalf("%+v %v", scope, err)
				}
			} else {
				terminated = append(terminated, task.TaskID)
			}
		}
	}
	slices.Sort(terminated)
	scope, err := p.GroupEvidenceCleanup(t.Context(), group)
	if err != nil || !scope.Ready || len(scope.Tasks) != 0 || !slices.Equal(scope.Terminated, terminated) {
		t.Fatalf("%+v %v", scope, err)
	}
	todoTask(t, p, "cleanup-active-member", group)
	if scope, err := p.GroupEvidenceCleanup(t.Context(), group); err != nil || scope.Ready {
		t.Fatalf("unsettled group %+v %v", scope, err)
	}
}
