package server

import (
	"encoding/json"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/issue"
)

func TestIssueImportPublicationUsesServiceGroupAndRecovers(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, p, id := recoveryProject(t, s, h)
	_, holder := recoveryClaim(t, p, id)
	at := s.now()
	snapshot, err := issue.BuildImportSnapshot(issue.IssueSnapshot{
		Repository: issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"},
		Number:     42,
		Title:      "Recover import",
		State:      "open",
		CreatedAt:  at,
		UpdatedAt:  at,
		FetchedAt:  at,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := issue.MarshalImportSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}

	blocked := true // The retry gate orders this flag with the recovery hook.
	s.indexFault = func(_ *project, phase string) error {
		if phase == "recover" && blocked {
			return errInterruptedPublication
		}
		return nil
	}
	gate := holdRecoveryRetries(s)
	failPublicationOnce(s, "prepared")
	request := api.IssueImport{Snapshot: raw, Language: "en"}
	const key = "recover-issue-import"
	if _, err := p.ImportIssue(t.Context(), key, request); !api.IsCode(err, api.CodeInternal) {
		t.Fatalf("interrupted issue import: %v", err)
	}
	gate.expectAttempt(t, 1)
	op := onlyPreparedID(t, proj)
	// Renewal locks only the service group, not the issue's new task.
	_, err = p.Renew(t.Context(), id, holder)
	requirePending(t, err, op)

	blocked = false
	gate.next(t)
	waitForRecoveryList(t, p)
	imported, err := p.ImportIssue(t.Context(), key, request)
	if err != nil {
		t.Fatal(err)
	}
	var result issue.ImportResult
	if err := json.Unmarshal(imported, &result); err != nil {
		t.Fatal(err)
	}
	shown, err := p.Show(t.Context(), result.TaskID)
	if err != nil || !result.Existing || shown.OperationID != op {
		t.Fatalf("retry did not find the recovered import: %+v %+v %v", result, shown, err)
	}
}
