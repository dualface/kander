package terminal

import (
	"errors"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func backgroundDefinition(t *testing.T, name, binary, platform string, background bool, priority int, insideSession bool, envReqs []map[string]any) []byte {
	t.Helper()
	return mutateFixture(t, func(root map[string]any) {
		root["name"], root["binary"] = name, binary
		launchers := object(root, "launchers")
		spec := launchers["faketerm"].(map[string]any)
		delete(launchers, "faketerm")
		spec["background"] = background
		spec["auto_priority"] = priority
		req := spec["requires"].(map[string]any)
		req["platform"] = platform
		req["inside_session"] = insideSession
		req["env"] = envReqs
		launchers[name] = spec
	})
}

func TestResolveBackgroundSelection(t *testing.T) {
	resetLanguage(t)

	type candidate struct {
		name          string
		binary        string
		platform      string
		background    bool
		priority      int
		insideSession bool
		envReqs       []map[string]any
	}

	cases := []struct {
		name       string
		candidates []candidate
		windows    bool
		env        map[string]string
		bins       map[string]bool
		wantName   string
		wantOK     bool
	}{
		{
			name:   "no candidates",
			wantOK: false,
		},
		{
			name: "highest auto_priority wins",
			candidates: []candidate{
				{name: "alpha", binary: "alpha", platform: "posix", background: true, priority: 10, insideSession: true, envReqs: []map[string]any{{"name": "ALPHA_ID", "auto_only": true}}},
				{name: "zeta", binary: "zeta", platform: "posix", background: true, priority: 50, insideSession: true, envReqs: []map[string]any{{"name": "ZETA_ID", "auto_only": true}}},
				{name: "mid", binary: "mid", platform: "posix", background: true, priority: 0, insideSession: false},
			},
			bins:     map[string]bool{"alpha": true, "zeta": true, "mid": true},
			wantName: "zeta",
			wantOK:   true,
		},
		{
			name: "equal priority picks lexicographically smallest name",
			candidates: []candidate{
				{name: "z-bg", binary: "z-bg", platform: "posix", background: true, priority: 0, insideSession: false},
				{name: "a-bg", binary: "a-bg", platform: "posix", background: true, priority: 0, insideSession: false},
				{name: "m-bg", binary: "m-bg", platform: "posix", background: true, priority: 0, insideSession: false},
			},
			bins:     map[string]bool{"z-bg": true, "a-bg": true, "m-bg": true},
			wantName: "a-bg",
			wantOK:   true,
		},
		{
			name: "equal positive priority picks lexicographically smallest name",
			candidates: []candidate{
				{name: "beta", binary: "beta", platform: "any", background: true, priority: 100, insideSession: true, envReqs: []map[string]any{{"name": "BETA_ID", "auto_only": true}}},
				{name: "alpha", binary: "alpha", platform: "any", background: true, priority: 100, insideSession: true, envReqs: []map[string]any{{"name": "ALPHA_ID", "auto_only": true}}},
			},
			bins:     map[string]bool{"beta": true, "alpha": true},
			wantName: "alpha",
			wantOK:   true,
		},
		{
			name: "skips non-background, missing binary, unmet non-auto env, and wrong platform",
			candidates: []candidate{
				{name: "nobg", binary: "nobg", platform: "any", background: true, priority: 300, insideSession: true},
				{name: "plain", binary: "plain", platform: "any", background: false, priority: 400, insideSession: true},
				{name: "needenv", binary: "needenv", platform: "any", background: true, priority: 250, insideSession: true, envReqs: []map[string]any{{"name": "REQ_VAR"}}},
				{name: "posixonly", binary: "posixonly", platform: "posix", background: true, priority: 200, insideSession: false},
				{name: "ready", binary: "ready", platform: "any", background: true, priority: 50, insideSession: true, envReqs: []map[string]any{{"name": "AUTO_ONLY_VAR", "auto_only": true}}},
			},
			windows:  true,
			bins:     map[string]bool{"plain": true, "needenv": true, "posixonly": true, "ready": true},
			wantName: "ready",
			wantOK:   true,
		},
		{
			name: "windows skips posix-only background launcher",
			candidates: []candidate{
				{name: "posixbg", binary: "posixbg", platform: "posix", background: true, priority: 0, insideSession: false},
			},
			windows: true,
			bins:    map[string]bool{"posixbg": true},
			wantOK:  false,
		},
		{
			name: "non-auto env satisfied makes candidate eligible",
			candidates: []candidate{
				{name: "needenv", binary: "needenv", platform: "posix", background: true, priority: 250, insideSession: true, envReqs: []map[string]any{{"name": "REQ_VAR"}}},
				{name: "fallback", binary: "fallback", platform: "posix", background: true, priority: 0, insideSession: false},
			},
			env:      map[string]string{"REQ_VAR": "1"},
			bins:     map[string]bool{"needenv": true, "fallback": true},
			wantName: "needenv",
			wantOK:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			global := isolateDefinitions(t)
			for _, c := range tc.candidates {
				writeDefinition(t, global, c.name, backgroundDefinition(t, c.name, c.binary, c.platform, c.background, c.priority, c.insideSession, c.envReqs))
			}
			ReloadDefinitions()
			getenv := func(name string) string { return tc.env[name] }
			look := func(name string) (string, error) {
				if tc.bins[name] {
					return "/bin/" + name, nil
				}
				return "", errors.New("not found")
			}
			got, ok := ResolveBackground(tc.windows, getenv, look)
			testassert.Eq(t, ok, tc.wantOK, "ok")
			if tc.wantOK {
				testassert.Eq(t, got.Name(), tc.wantName, "launcher")
			}
		})
	}
}
