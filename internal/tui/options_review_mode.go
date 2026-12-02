package tui

import (
	"github.com/charmbracelet/huh"

	"github.com/dualface/kander/v2/internal/config"
)

func reviewModeFocusKey(scale string) string { return "review_mode:" + scale }

// addReviewModeField adds the review mode selector of one task scale below the reviewers of that
// scale on the review page.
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
		path := []string{"review_mode", scale}
		before := p.overridePresence(path...)
		session.SetReviewMode(scale, *value)
		p.markDirty()
		p.rebuildIfOverrideChanged(before, reviewModeFocusKey(scale), path...)
	}
}
