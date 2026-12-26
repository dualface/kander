package server_test

import (
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func refusal(t *testing.T, err error, code string, status int, boardCode string, parts ...string) {
	t.Helper()
	var e *api.Error
	testassert.True(t, errors.As(err, &e), "want an API error, got %v", err)
	testassert.False(t, e.Code != code || e.Status != status || e.BoardCode != boardCode, "want %s/%d/%q, got %s/%d/%q: %s", code, status, boardCode, e.Code, e.Status, e.BoardCode, e.Message)

	for _, part := range parts {
		testassert.Contains(t, e.Message, part, "%q missing from %q", part, e.Message)
	}
}

func TestRequestConflictsNameTheirValues(t *testing.T) {
	english(t)

	t.Run("an answer to another revision of the request", func(t *testing.T) {
		k := newKernelFixture(t, "refusal-values-answer")
		request := k.create(t, "plain", api.NewCollabRequest{Kind: api.RequestNote, Message: "fix", TargetGeneration: k.grant.Claim.Generation})
		_, err := k.answer("answer", request.ID, api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: 9})
		refusal(t, err, api.CodeRevisionConflict, http.StatusConflict, "", "request revision changed", "expected_revision 9", "the request is at revision "+num(request.Revision), "kander request show "+k.task+" "+request.ID)
	})
}

func TestBoardRefusalFamiliesKeepTheirAPICodes(t *testing.T) {
	english(t)
	t.Run("review_evidence_invalid", func(t *testing.T) {
		f := newFixture(t)
		a := f.project("host-a")
		_, err := a.ReviewAction(t.Context(), "extend", "extend-plan", board.ReviewPlanExtension{PlanID: "missing-plan", ExpectedRevision: 1, Seal: true, Author: "coordinator", Basis: "seal"}, nil)
		refusal(t, err, api.CodeBoardRejected, http.StatusUnprocessableEntity, "board.review_evidence_invalid", "missing plan")
	})
}

func num(v uint64) string { return strconv.FormatUint(v, 10) }

func english(t *testing.T) {
	t.Helper()
	previous := config.CLILanguage()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	t.Cleanup(func() {
		if previous == "" {
			config.ApplyLanguageArgument([]string{"kander"})
			return
		}
		config.ApplyLanguageArgument([]string{"kander", "--lang", previous})
	})
}
