package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHandoffReviewedLabels(t *testing.T) {
	commit := strings.Repeat("a", 40)
	h := board.HandoffReview{Tail: "tail", Cards: []board.HandoffCard{{TaskID: "tail", Digest: "digest", Contract: map[string]string{board.SectionAcceptanceCriteria: "- [ ] Livrer"}}}}
	result := board.HandoffResults{Commit: commit, Cards: []board.HandoffAssessment{{TaskID: "tail", Digest: "digest", Criteria: []board.HandoffCriterion{{Passed: true, Evidence: "fait"}}, Verification: "test", Risks: "aucun"}}}
	original := result.Digest()
	result.ReportLabels = map[string]string{"dismiss": "Sessions précédentes", "cleanup": "Nettoyage", "total": "Durée", "worktree": "Répertoire", "branch": "Branche", "evidence": "Références Git", "removed": "Supprimé", "complete": "Terminé", "exited": "Déjà arrêté"}
	data, err := json.Marshal(result)
	testassert.NoErr(t, err)
	checked, err := h.CheckResults(data, commit, true)
	testassert.NoErr(t, err)
	testassert.True(t, checked.Digest() != original)
	start := time.Unix(1, 0)
	body := board.HandoffReport{StartedAt: start, Body: "Résumé", Language: "fr-CA", Delivery: "Livré", Labels: checked.ReportLabels}
	out := api.HandoffFinish{State: "complete", Worktree: "removed", Branch: "removed", Evidence: "removed", UpdatedAt: start.Add(time.Minute), Dismissals: []api.HandoffDismissal{{TaskID: "head", Result: "exited"}}}
	testassert.NoErr(t, renderFinish(body, "tail", &out))
	for _, text := range []string{"Résumé", "Déjà arrêté", "Nettoyage · Terminé", "Durée · 1m0s"} {
		testassert.Contains(t, out.Report, text)
	}
	testassert.Contains(t, out.Summary, "Sessions précédentes 1/1")
	result.ReportLabels["total"] = "two\nlines"
	data, err = json.Marshal(result)
	testassert.NoErr(t, err)
	_, err = h.CheckResults(data, commit, true)
	testassert.Err(t, err)
}
