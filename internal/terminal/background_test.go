package terminal

import (
	"context"
	"errors"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func backgroundDefinition(t *testing.T, name, binary, platform string, background bool, priority int, insideSession bool, envReqs []map[string]any, readyHook string) []byte {
	t.Helper()
	return mutateFixture(t, func(root map[string]any) {
		root["name"], root["binary"] = name, binary
		if readyHook != "" {
			root["hooks"] = map[string]any{HookPointBackgroundReady: readyHook}
		}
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
				writeDefinition(t, global, c.name, backgroundDefinition(t, c.name, c.binary, c.platform, c.background, c.priority, c.insideSession, c.envReqs, ""))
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

func TestBackgroundReadyHookValidationAndResolution(t *testing.T) {
	resetLanguage(t)

	var (
		highStatus HookStatus
		highCalls  []HookCall
		lowCalls   int
	)
	RegisterHook("bg-ready-high-test", func(_ context.Context, call HookCall) HookResult {
		highCalls = append(highCalls, call)
		if highStatus == HookFailed {
			return HookResult{Status: HookFailed, Err: errors.New("probe broke")}
		}
		return HookResult{Status: highStatus, Note: "not running"}
	})
	RegisterHook("bg-ready-low-test", func(context.Context, HookCall) HookResult {
		lowCalls++
		return HookResult{Status: HookOK}
	})

	t.Run("validation accepts registered hook and rejects unregistered hook or unknown point", func(t *testing.T) {
		valid := backgroundDefinition(t, "validbg", "validbg", "any", true, 250, true, []map[string]any{{"name": "AUTO_VAR", "auto_only": true}}, "bg-ready-high-test")
		def, err := DecodeDefinition("validbg.json", valid)
		testassert.NoErr(t, err)
		testassert.Eq(t, def.SchemaVersion, DefinitionSchemaVersion)
		testassert.Eq(t, def.Hooks[HookPointBackgroundReady], "bg-ready-high-test")

		badHook := mutateFixture(t, func(root map[string]any) {
			root["hooks"] = map[string]any{HookPointBackgroundReady: "missing-bg-hook"}
		})
		testassert.ErrContains(t, testassert.ErrOf(DecodeDefinition("faketerm.json", badHook)), "field hooks.background_ready")

		badPoint := mutateFixture(t, func(root map[string]any) {
			root["hooks"] = map[string]any{"not_a_point": "bg-ready-high-test"}
		})
		testassert.ErrContains(t, testassert.ErrOf(DecodeDefinition("faketerm.json", badPoint)), "unknown mount point (report_session, focus_pane, place_container, background_ready)")

		withoutHook := backgroundDefinition(t, "plainbg", "plainbg", "posix", true, 0, false, nil, "")
		def, err = DecodeDefinition("plainbg.json", withoutHook)
		testassert.NoErr(t, err)
		testassert.Eq(t, len(def.Hooks), 0)
	})

	t.Run("LiveBackgroundLaunchers and ResolveBackground filter by hook status", func(t *testing.T) {
		global := isolateDefinitions(t)
		writeDefinition(t, global, "highbg", backgroundDefinition(t, "highbg", "highbg", "any", true, 250, true, []map[string]any{{"name": "HIGH_ID", "auto_only": true}}, "bg-ready-high-test"))
		writeDefinition(t, global, "lowbg", backgroundDefinition(t, "lowbg", "lowbg", "posix", true, 0, false, nil, "bg-ready-low-test"))
		writeDefinition(t, global, "staticbg", backgroundDefinition(t, "staticbg", "staticbg", "posix", true, 0, false, nil, ""))
		ReloadDefinitions()

		env := map[string]string{"HC_SOCKET": "/tmp/test.sock"}
		getenv := func(name string) string { return env[name] }
		look := func(name string) (string, error) { return "/custom/bin/" + name, nil }

		testassert.DeepEq(t, BackgroundLaunchers(false, getenv, look), []string{"highbg", "lowbg", "staticbg"})

		highStatus, highCalls, lowCalls = HookOK, nil, 0
		testassert.DeepEq(t, LiveBackgroundLaunchers(false, getenv, look), []string{"highbg", "lowbg", "staticbg"})
		testassert.Len(t, highCalls, 1)
		testassert.Eq(t, highCalls[0].Launcher, "highbg")
		testassert.Eq(t, highCalls[0].Point, HookPointBackgroundReady)
		testassert.Eq(t, highCalls[0].Conn.Program, "/custom/bin/highbg")
		testassert.Eq(t, highCalls[0].Values["windows"], "false")
		testassert.Eq(t, highCalls[0].Getenv("HC_SOCKET"), "/tmp/test.sock")

		highCalls, lowCalls = nil, 0
		got, ok := ResolveBackground(false, getenv, look)
		testassert.True(t, ok)
		testassert.Eq(t, got.Name(), "highbg")
		testassert.Eq(t, lowCalls, 0, "lower-priority hook must not run when higher-priority candidate is ready")

		for _, status := range []HookStatus{HookDegraded, HookFailed} {
			highStatus, highCalls, lowCalls = status, nil, 0
			testassert.DeepEq(t, LiveBackgroundLaunchers(false, getenv, look), []string{"lowbg", "staticbg"})
			got, ok := ResolveBackground(false, getenv, look)
			testassert.True(t, ok)
			testassert.Eq(t, got.Name(), "lowbg")

			highCalls = nil
			_, ok = ResolveBackground(true, getenv, look)
			testassert.False(t, ok)
			testassert.Len(t, highCalls, 1)
			testassert.Eq(t, highCalls[0].Values["windows"], "true")
		}
	})
}
