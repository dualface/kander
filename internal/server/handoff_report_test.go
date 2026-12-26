package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHandoffReviewedLabels(t *testing.T) {
	commit := strings.Repeat("a", 40)
	h := board.HandoffReview{ReportLanguage: "fr-CA", Tail: "tail", Cards: []board.HandoffCard{{TaskID: "tail", Digest: "digest", Contract: map[string]string{board.SectionAcceptanceCriteria: "- [ ] Livrer"}}}}
	result := board.HandoffResults{Commit: commit, Cards: []board.HandoffAssessment{{TaskID: "tail", Digest: "digest", Criteria: []board.HandoffCriterion{{Passed: true, Evidence: "fait"}}, Verification: "test", Risks: "aucun"}}}
	original := result.Digest()
	legacy := h
	legacy.ReportLanguage = ""
	testassert.Eq(t, string(h.Context()), string(legacy.Context()))
	legacyData, err := json.Marshal(result)
	testassert.NoErr(t, err)
	_, err = legacy.CheckResults(legacyData, commit, true)
	testassert.NoErr(t, err)
	_, err = h.CheckResults(legacyData, commit, false)
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "report, target")
	result.Cards[0].Criteria[0].Passed = false
	draft, err := json.Marshal(result)
	testassert.NoErr(t, err)
	_, err = h.CheckResults(draft, commit, false)
	testassert.NoErr(t, err)
	result.Cards[0].Criteria[0].Passed = true
	result.ReportLabels = map[string]string{"report": "Rapport", "target": "Cible", "delivery": "Livraison", "unchanged": "Aucune livraison", "implementation": "Réalisation", "stage": "Étape", "acceptance": "Acceptation", "risks": "Risques", "tests": "Tests", "reviews": "Revues", "residuals": "Reste", "recover": "Reprendre", "unknown": "Inconnu", "pending": "En attente", "cleaning": "En cours", "no_session": "Aucune session", "dismissed": "Déjà fermée", "failed": "Échec", "unconfirmed": "À confirmer", "dismiss": "Sessions précédentes", "total": "Durée", "worktree": "Répertoire", "branch": "Branche", "evidence": "Références Git", "removed": "Supprimé", "complete": "Terminé", "exited": "Déjà arrêté"}
	data, err := json.Marshal(result)
	testassert.NoErr(t, err)
	for _, final := range []bool{false, true} {
		_, err = h.CheckResults(data, commit, final)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "cleanup, retained")
	}
	result.ReportLabels["cleanup"] = "Nettoyage"
	result.ReportLabels["retained"] = "Conservé"
	data, err = json.Marshal(result)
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
	out.State, out.Worktree, out.Branch, out.Evidence = "retained", "retained", "retained", "retained"
	out.Dismissals[0].Result = "unconfirmed"
	testassert.NoErr(t, renderFinish(body, "tail", &out))
	testassert.Contains(t, out.Summary, "Nettoyage Conservé")
	testassert.Contains(t, out.Report, "À confirmer")
	testassert.Contains(t, out.Report, "Reprendre")
	result.ReportLabels["total"] = "two\nlines"
	data, err = json.Marshal(result)
	testassert.NoErr(t, err)
	_, err = h.CheckResults(data, commit, true)
	testassert.Err(t, err)
}

func TestHandoffReportLabelsTraditionalChinese(t *testing.T) {
	start := time.Unix(1, 0)
	for _, lang := range []string{"tw", "zh-TW", "zh_HK", "zh-Hant-TW", "繁體中文", "繁体中文"} {
		body := board.HandoffReport{StartedAt: start, Body: "摘要", Language: lang, Delivery: "交付"}
		labels, err := reportLabels(body)
		testassert.NoErr(t, err, "lang=%s", lang)
		for _, key := range []string{"report", "target", "delivery", "cleanup", "dismiss", "complete", "removed", "total"} {
			want := i18n.Text("tw", "handoff."+key)
			testassert.Eq(t, labels(key), want, "lang=%s key=%s", lang, key)
			testassert.NotEq(t, want, "handoff."+key, "missing translation for handoff.%s", key)
		}
		out := api.HandoffFinish{
			State: "complete", Worktree: "removed", Branch: "removed", Evidence: "removed",
			UpdatedAt:  start.Add(time.Minute),
			Dismissals: []api.HandoffDismissal{{TaskID: "head", Result: "dismissed"}},
		}
		testassert.NoErr(t, renderFinish(body, "tail", &out), "lang=%s", lang)
		testassert.Contains(t, out.Report, i18n.Text("tw", "handoff.cleanup")+" · "+i18n.Text("tw", "handoff.complete"))
		testassert.Contains(t, out.Summary, i18n.Text("tw", "handoff.dismiss")+" 1/1")
	}
}

func TestHandoffReportLabelsKorean(t *testing.T) {
	start := time.Unix(1, 0)
	for _, lang := range []string{"ko", "ko-KR", "ko_KR", "한국어"} {
		body := board.HandoffReport{StartedAt: start, Body: "요약", Language: lang, Delivery: "전달"}
		labels, err := reportLabels(body)
		testassert.NoErr(t, err, "lang=%s", lang)
		for _, key := range []string{"report", "target", "delivery", "cleanup", "dismiss", "complete", "removed", "total"} {
			want := i18n.Text("ko", "handoff."+key)
			testassert.Eq(t, labels(key), want, "lang=%s key=%s", lang, key)
			testassert.NotEq(t, want, "handoff."+key, "missing translation for handoff.%s", key)
		}
		out := api.HandoffFinish{
			State: "complete", Worktree: "removed", Branch: "removed", Evidence: "removed",
			UpdatedAt:  start.Add(time.Minute),
			Dismissals: []api.HandoffDismissal{{TaskID: "head", Result: "dismissed"}},
		}
		testassert.NoErr(t, renderFinish(body, "tail", &out), "lang=%s", lang)
		testassert.Contains(t, out.Report, i18n.Text("ko", "handoff.cleanup")+" · "+i18n.Text("ko", "handoff.complete"))
		testassert.Contains(t, out.Summary, i18n.Text("ko", "handoff.dismiss")+" 1/1")
	}
}
