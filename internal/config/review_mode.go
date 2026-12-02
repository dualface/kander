package config

// Review modes per task scale. A separate review runs PMQA and Security as two reviewer
// invocations; a combined review runs both roles in one (`kander review ... PMQA+Security`).
// The mode guides the agent that runs the review; kander review itself never reads it.
const (
	ReviewModeSeparate = "separate"
	ReviewModeCombined = "combined"
)

// ReviewModes lists the accepted review_mode values.
var ReviewModes = []string{ReviewModeSeparate, ReviewModeCombined}

// DefaultReviewMode is separate for every task scale.
func DefaultReviewMode() map[string]string {
	mode := make(map[string]string, len(TaskScales))
	for _, scale := range TaskScales {
		mode[scale] = ReviewModeSeparate
	}
	return mode
}

// validateReviewMode reads the review_mode object. A missing scale is separate; a scale key
// this version does not know is ignored and reported by the ignored-key scan.
func validateReviewMode(raw any) (map[string]string, error) {
	obj, ok := asObject(raw)
	if !ok {
		return nil, configErrorf("config.review_mode_must_be_a_json_object")
	}
	mode := DefaultReviewMode()
	for _, scale := range TaskScales {
		value, exists := obj[scale]
		if !exists {
			continue
		}
		text, err := validateChoice(value, ReviewModes, "review_mode."+scale)
		if err != nil {
			return nil, err
		}
		mode[scale] = text
	}
	return mode, nil
}

// ReviewModeFor returns the review mode of a task scale; anything unset is separate.
func ReviewModeFor(cfg *Config, scale string) string {
	if cfg == nil || cfg.ReviewMode[scale] == "" {
		return ReviewModeSeparate
	}
	return cfg.ReviewMode[scale]
}

// FormatReviewModeSummary returns one line when both scales match, or one line per scale
// (large then small) when they differ.
func FormatReviewModeSummary(cfg *Config) []string {
	large, small := ReviewModeFor(cfg, "large"), ReviewModeFor(cfg, "small")
	if large == small {
		return []string{Text("config.review_mode") + ": " + large}
	}
	return []string{
		Text("config.review_mode") + " " + Text("config.large") + ": " + large,
		Text("config.review_mode") + " " + Text("config.small") + ": " + small,
	}
}
