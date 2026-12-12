package tui

import (
	"strings"

	"github.com/charmbracelet/huh"

	"github.com/dualface/kander/v2/internal/config"
)

func reviewModeFocusKey(scale string) string { return "review_mode:" + scale }

func reviewOptionsRoles(cfg *config.Config, scale string) []string {
	if config.ReviewModeFor(cfg, scale) == config.ReviewModeCombined {
		return []string{config.CombinedReviewRole}
	}
	return config.ReviewRoles
}

func reviewAgentPreview(cfg *config.Config) string {
	values := map[string]string{}
	for _, scale := range config.TaskScales {
		roles := reviewOptionsRoles(cfg, scale)
		agents := make([]string, 0, len(roles))
		for _, role := range roles {
			agents = append(agents, role+" "+config.ReviewerFor(cfg, scale, role))
		}
		values[scale] = strings.Join(agents, " · ")
	}
	return scaleValuePreview(values["large"], values["small"])
}

func reviewerOverlayPath(scale, role string) []string {
	if role == config.CombinedReviewRole {
		return []string{"combined_review", scale, "agent"}
	}
	return []string{"reviewers", scale, role}
}

// addReviewModeField places the mode before the review settings it controls.
func (b *formBinding) addReviewModeField(p *optionsPanel, scale string) {
	value := config.ReviewModeFor(p.session.Config, scale)
	key := reviewModeFocusKey(scale)
	b.reviewModes[key] = &value
	b.fieldIndex[key] = b.focusable
	b.addField(huh.NewSelect[string]().
		Title(p.inheritTitle(t("tui.review_mode"), value, "review_mode", scale)).
		Description(tip(t("tui.review_mode_tip"))).
		Options(reviewModeOptions()...).
		Value(b.reviewModes[key]).
		Inline(true))
}

// reviewModeOptions is the UI wording of the review modes; the config values remain
// separate/combined.
func reviewModeOptions() []huh.Option[string] {
	out := make([]huh.Option[string], 0, len(config.ReviewModes))
	for _, mode := range config.ReviewModes {
		out = append(out, huh.NewOption(t("tui.review_mode_"+mode), mode))
	}
	return out
}

func (b *formBinding) applyReviewModes(p *optionsPanel) {
	session := p.session
	for _, scale := range config.TaskScales {
		value := b.reviewModes[reviewModeFocusKey(scale)]
		if value == nil || config.ReviewModeFor(session.Config, scale) == *value {
			continue
		}
		session.SetReviewMode(scale, *value)
		p.markDirty()
		p.rebuildAt(reviewModeFocusKey(scale))
	}
}
