//go:build unix

package review

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestReviewPublishedLocalDeliveryWithoutOrigin(t *testing.T) {
	h, session, task, requirements := remoteReviewHarness(t, nil, true)
	if !api.IsLocalRemote(session.Info.Remote) {
		t.Fatal(session.Info.Remote)
	}
	credential, found, err := session.Credential(task.TaskID)
	if err != nil || !found {
		t.Fatalf("credential %t %v", found, err)
	}
	credential.Worktree = h.repo
	if err := session.SaveCredential(credential); err != nil {
		t.Fatal(err)
	}
	current, err := session.Project.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(current.Text, "- TASK_BRANCH:", "- TASK_BRANCH: local-review-task", 1)
	if _, err := session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: current.Revision}, credential.Claim()); err != nil {
		t.Fatal(err)
	}
	if _, err := session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: h.head}); err != nil {
		t.Fatal(err)
	}
	report := "Local delivery review\n" + emptyStructuredReview
	t.Setenv("FAKE_CODEX_REPORT", report)
	code, out, stderr := captureRun(t, []string{"codex", "--task", task.TaskID, "--run-id", "local-run", "--batch-id", "local-batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA", "Review local delivery"})
	if code != 0 || out != report+"\n" {
		t.Fatalf("review: %d %q %s", code, out, stderr)
	}
}
