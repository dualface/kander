package terminal

import (
	"context"
	"errors"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestOriginEnvValidationAndKeys(t *testing.T) {
	resetLanguage(t)

	t.Run("validates origin_env and origin_pane_env declarations", func(t *testing.T) {
		valid := mutateFixture(t, func(root map[string]any) {
			launchers := object(root, "launchers")
			spec := launchers["faketerm"].(map[string]any)
			spec["origin_env"] = []string{"FAKET_SOCKET", "FAKET_SESSION"}
			spec["origin_pane_env"] = "FAKET_PANE"
			req := spec["requires"].(map[string]any)
			req["env"] = []map[string]any{{"name": "FAKET_ENV", "value": "1"}, {"name": "FAKET_PANE"}}
		})
		def, err := DecodeDefinition("faketerm.json", valid)
		testassert.NoErr(t, err)
		testassert.DeepEq(t, def.Launchers["faketerm"].OriginEnv, []string{"FAKET_SOCKET", "FAKET_SESSION"})
		testassert.Eq(t, def.Launchers["faketerm"].OriginPaneEnv, "FAKET_PANE")

		cases := []struct {
			name   string
			mutate func(spec map[string]any)
			want   string
		}{
			{
				name:   "invalid env name in origin_env",
				mutate: func(spec map[string]any) { spec["origin_env"] = []string{"BAD-NAME"} },
				want:   "origin_env[0]",
			},
			{
				name:   "disallowed PATH in origin_env",
				mutate: func(spec map[string]any) { spec["origin_env"] = []string{"PATH"} },
				want:   "not allowed in origin_env",
			},
			{
				name:   "disallowed token in origin_env",
				mutate: func(spec map[string]any) { spec["origin_env"] = []string{"GITHUB_TOKEN"} },
				want:   "not allowed in origin_env",
			},
			{
				name:   "disallowed secret in origin_env",
				mutate: func(spec map[string]any) { spec["origin_env"] = []string{"MY_SECRET_VAR"} },
				want:   "not allowed in origin_env",
			},
			{
				name:   "disallowed kander internal env in origin_env",
				mutate: func(spec map[string]any) { spec["origin_env"] = []string{"KANDER_START_AUTH"} },
				want:   "not allowed in origin_env",
			},
			{
				name:   "disallowed DATABASE_URL in origin_env",
				mutate: func(spec map[string]any) { spec["origin_env"] = []string{"DATABASE_URL"} },
				want:   "not allowed in origin_env",
			},
			{
				name:   "duplicate in origin_env",
				mutate: func(spec map[string]any) { spec["origin_env"] = []string{"FAKET_SOCK", "FAKET_SOCK"} },
				want:   "duplicate environment variable",
			},
			{
				name:   "undeclared origin_pane_env",
				mutate: func(spec map[string]any) { spec["origin_pane_env"] = "UNDECLARED_PANE" },
				want:   "must name a variable declared in requires.env or origin_env",
			},
			{
				name:   "invalid origin_pane_env name",
				mutate: func(spec map[string]any) { spec["origin_pane_env"] = "123BAD" },
				want:   "origin_pane_env",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				raw := mutateFixture(t, func(root map[string]any) {
					launchers := object(root, "launchers")
					tc.mutate(launchers["faketerm"].(map[string]any))
				})
				testassert.ErrContains(t, testassert.ErrOf(DecodeDefinition("faketerm.json", raw)), tc.want)
			})
		}
	})

	t.Run("OriginEnvKeys reads explicit origin_env and excludes requires.env preconditions such as DATABASE_URL", func(t *testing.T) {
		global := isolateDefinitions(t)
		raw := mutateFixture(t, func(root map[string]any) {
			root["name"], root["binary"] = "origterm", "origterm"
			launchers := object(root, "launchers")
			spec := launchers["faketerm"].(map[string]any)
			delete(launchers, "faketerm")
			spec["origin_env"] = []string{"ORIG_PANE", "ORIG_SOCKET", "ORIG_SESSION"}
			req := spec["requires"].(map[string]any)
			req["env"] = []map[string]any{
				{"name": "ORIG_PANE"},
				{"name": "DATABASE_URL"},
				{"name": "PATH"},
				{"name": "API_SECRET"},
			}
			launchers["origterm"] = spec
		})
		writeDefinition(t, global, "origterm", raw)
		ReloadDefinitions()

		testassert.DeepEq(t, OriginEnvKeys("origterm"), []string{"ORIG_PANE", "ORIG_SESSION", "ORIG_SOCKET"})
		testassert.DeepEq(t, OriginEnvKeys("unknown-launcher"), []string(nil))

		filtered, ok := FilterOriginEnv("origterm", map[string]string{"ORIG_PANE": "p1", "ORIG_SOCKET": "/tmp/s"})
		testassert.True(t, ok)
		testassert.DeepEq(t, filtered, map[string]string{"ORIG_PANE": "p1", "ORIG_SOCKET": "/tmp/s"})

		_, ok = FilterOriginEnv("origterm", map[string]string{"ORIG_PANE": "p1", "DATABASE_URL": "postgres://u:p@db/app"})
		testassert.False(t, ok)

		_, ok = FilterOriginEnv("origterm", map[string]string{"ORIG_PANE": "p1", "PATH": "/evil"})
		testassert.False(t, ok)

		_, ok = FilterOriginEnv("origterm", map[string]string{"ORIG_PANE": "bad\x00val"})
		testassert.False(t, ok)

		paneOnly := mutateFixture(t, func(root map[string]any) {
			root["name"], root["binary"] = "paneonly", "paneonly"
			launchers := object(root, "launchers")
			spec := launchers["faketerm"].(map[string]any)
			delete(launchers, "faketerm")
			spec["origin_pane_env"] = "CUSTOM_PANE_ID"
			req := spec["requires"].(map[string]any)
			req["env"] = []map[string]any{
				{"name": "CUSTOM_PANE_ID"},
				{"name": "DATABASE_URL"},
			}
			launchers["paneonly"] = spec
		})
		writeDefinition(t, global, "paneonly", paneOnly)
		ReloadDefinitions()

		testassert.DeepEq(t, OriginEnvKeys("paneonly"), []string{"CUSTOM_PANE_ID"})
		filtered, ok = FilterOriginEnv("paneonly", map[string]string{"CUSTOM_PANE_ID": "p42"})
		testassert.True(t, ok)
		testassert.DeepEq(t, filtered, map[string]string{"CUSTOM_PANE_ID": "p42"})
		_, ok = FilterOriginEnv("paneonly", map[string]string{"CUSTOM_PANE_ID": "p42", "DATABASE_URL": "postgres://u:p@db/app"})
		testassert.False(t, ok)
	})
}

func TestResolveSameFamilyBackground(t *testing.T) {
	resetLanguage(t)

	var readyState HookStatus
	RegisterHook("family-bg-ready-test", func(context.Context, HookCall) HookResult {
		return HookResult{Status: readyState, Note: "down"}
	})

	global := isolateDefinitions(t)
	familyDef := mutateFixture(t, func(root map[string]any) {
		root["name"], root["binary"] = "fam", "fam"
		root["hooks"] = map[string]any{HookPointBackgroundReady: "family-bg-ready-test"}
		launchers := object(root, "launchers")
		base := launchers["faketerm"].(map[string]any)
		delete(launchers, "faketerm")
		base["auto_priority"] = 100
		base["background"] = false
		req := base["requires"].(map[string]any)
		req["platform"] = "posix"
		req["inside_session"] = true
		req["env"] = []map[string]any{{"name": "FAM_PANE"}}
		launchers["fam"] = base

		launchers["fam-bg-low"] = map[string]any{
			"background": true,
			"requires":   map[string]any{"platform": "posix", "binary": true, "inside_session": false},
		}
		launchers["fam-bg-high"] = map[string]any{
			"auto_priority": 50,
			"background":    true,
			"requires": map[string]any{
				"platform":       "posix",
				"binary":         true,
				"inside_session": true,
				"env":            []map[string]any{{"name": "FAM_AUTO", "auto_only": true}},
			},
		}
	})
	otherDef := backgroundDefinition(t, "otherbg", "otherbg", "posix", true, 500, true, []map[string]any{{"name": "OTHER_ID", "auto_only": true}}, "")
	writeDefinition(t, global, "fam", familyDef)
	writeDefinition(t, global, "otherbg", otherDef)
	ReloadDefinitions()

	getenv := func(string) string { return "" }
	look := func(name string) (string, error) { return "/bin/" + name, nil }

	readyState = HookOK
	got, ok := ResolveSameFamilyBackground("fam", false, getenv, look)
	testassert.True(t, ok)
	testassert.Eq(t, got.Name(), "fam-bg-high")

	_, ok = ResolveSameFamilyBackground("fam", true, getenv, look)
	testassert.False(t, ok)

	_, ok = ResolveSameFamilyBackground("otherbg", false, getenv, look)
	testassert.False(t, ok)

	_, ok = ResolveSameFamilyBackground("missing", false, getenv, look)
	testassert.False(t, ok)

	readyState = HookDegraded
	_, ok = ResolveSameFamilyBackground("fam", false, getenv, look)
	testassert.False(t, ok)

	readyState = HookOK
	_, ok = ResolveSameFamilyBackground("fam", false, getenv, func(string) (string, error) { return "", errors.New("not found") })
	testassert.False(t, ok)
}

func TestSnapshotOriginSpace(t *testing.T) {
	resetLanguage(t)

	var spaceReply string
	RegisterHook("space-place-test", func(context.Context, HookCall) HookResult {
		return HookResult{Status: HookOK}
	})
	RegisterOriginSpaceCapturer("space-place-test", func(_ context.Context, conn Conn, getenv func(string) string) string {
		if conn.Program == "/bin/spaceterm" && getenv("SPACE_TERM_ID") == "t1" {
			return spaceReply
		}
		return ""
	})

	global := isolateDefinitions(t)
	raw := mutateFixture(t, func(root map[string]any) {
		root["name"], root["binary"] = "spaceterm", "spaceterm"
		root["hooks"] = map[string]any{HookPointPlaceContainer: "space-place-test"}
		launchers := object(root, "launchers")
		spec := launchers["faketerm"].(map[string]any)
		delete(launchers, "faketerm")
		launchers["spaceterm"] = spec
	})
	writeDefinition(t, global, "spaceterm", raw)
	ReloadDefinitions()

	backend, ok := Lookup("spaceterm")
	testassert.True(t, ok)
	look := func(name string) (string, error) { return "/bin/" + name, nil }
	getenv := func(key string) string {
		if key == "SPACE_TERM_ID" {
			return "t1"
		}
		return ""
	}

	spaceReply = "sp_valid-1"
	testassert.Eq(t, SnapshotOriginSpace(t.Context(), backend, look, getenv), "sp_valid-1")

	spaceReply = "bad space!"
	testassert.Eq(t, SnapshotOriginSpace(t.Context(), backend, look, getenv), "")

	spaceReply = "sp_valid-1"
	testassert.Eq(t, SnapshotOriginSpace(t.Context(), backend, func(string) (string, error) { return "", errors.New("missing") }, getenv), "")
}
