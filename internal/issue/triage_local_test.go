package issue

import (
	"context"
	"strings"
)

func StartTriage(ctx context.Context, provider IssueProvider, root string, repository Repository, number int, options TriageOptions) (TriageOutcome, error) {
	cardID := strings.TrimSpace(options.CardID)
	if err := gateLauncher(options.Launcher); err != nil {
		return TriageOutcome{}, err
	}
	if err := validateTriageCard(root, repository, number, cardID); err != nil {
		return TriageOutcome{}, err
	}
	evidence, err := PrepareTriage(ctx, provider, root, repository, number)
	if err != nil {
		return TriageOutcome{}, err
	}
	starter := triageStarter
	if starter == nil {
		return TriageOutcome{}, NewError(ErrorCLIUnavailable, "triage", "no takeover launcher is registered")
	}
	return starter(TriageLaunch{
		Root:         root,
		Repository:   repository,
		Number:       number,
		CardID:       cardID,
		JSONPath:     evidence.JSONPath,
		MarkdownPath: evidence.MarkdownPath,
		Agent:        strings.TrimSpace(options.Agent),
		Launcher:     strings.TrimSpace(options.Launcher),
	})
}

func validateTriageCard(root string, repository Repository, number int, cardID string) error {
	if cardID == "" {
		return nil
	}
	key, err := repository.IssueSourceKey(number)
	if err != nil {
		return err
	}
	index, err := LoadIndex(root)
	if err != nil {
		return err
	}
	local, ok := index[key]
	if !ok || local.TaskID != cardID {
		return NewError(ErrorInvalidQuery, "card", Sanitize(cardID))
	}
	return nil
}
