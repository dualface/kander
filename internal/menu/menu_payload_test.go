package menu

// defaultPayload is a minimal valid scope configuration document with the
// given top-level keys laid over it. It depends on no platform, so tests of
// every platform can use it.
func defaultPayload(overrides map[string]any) map[string]any {
	payload := map[string]any{
		"schema_version":   1,
		"welcome_complete": true,
		"kanban_agent":     "codex",
		"launcher":         "tmux",
		"reviewers": map[string]any{
			"PM": "codex", "CSA": "codex", "Hacker": "codex", "QA": "codex",
		},
	}
	for k, v := range overrides {
		payload[k] = v
	}
	return payload
}
