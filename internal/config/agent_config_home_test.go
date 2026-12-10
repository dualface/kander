package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAgentConfigDirValidation(t *testing.T) {
	for _, tt := range []struct {
		name, agent, value string
		ok                 bool
		want               string
	}{
		{"absolute", "codex", filepath.Join(t.TempDir(), "codex"), true, ""},
		{"tilde", "claude", "~", true, ""},
		{"tilde prefix", "pi", "~/.config/pi", true, ""},
		{"relative", "codex", "codex", false, ""},
		{"control", "codex", "/tmp/a\nb", false, ""},
		{"fixed directory", "cursor", filepath.Join(t.TempDir(), "cursor"), true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fields := map[string]any{"config_dir": tt.value}
			got, err := agentHostEntries(map[string]any{tt.agent: fields})
			if tt.ok != (err == nil) {
				t.Fatalf("err=%v want ok=%v", err, tt.ok)
			}
			if err != nil && !strings.Contains(err.Error(), tt.agent) {
				t.Fatalf("error does not name the agent: %v", err)
			}
			if tt.agent == "cursor" && got["cursor"].ConfigDir != "" {
				t.Fatalf("fixed cursor config_dir should be ignored, got %+v", got["cursor"])
			}
		})
	}
}

func TestEmbeddedConfigHomeValidation(t *testing.T) {
	load := func(home map[string]any) error {
		def := map[string]any{
			"schema_version":  2,
			"name":            "demo",
			"path":            "demo",
			"process_name":    "demo",
			"args":            map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"-"}},
			"review":          map[string]any{"cwd": "root", "output_name": "output.txt", "inspection": "read-only", "output": map[string]any{"source": "stdout", "parse": "raw"}},
			"session":         map[string]any{"mode": "generated"},
			"display_name":    "Demo",
			"program_status":  map[string]any{"reports": false},
			"prompt_delivery": map[string]any{"mode": "argv"},
			"rules":           map[string]any{"project": "AGENTS.md", "integration": "markdown-reference"},
			"config_home":     home,
		}
		data, _ := json.Marshal(def)
		_, _, err := loadEmbeddedAgentsFrom(fstest.MapFS{
			"index.json": &fstest.MapFile{Data: []byte(`["demo"]`)},
			"demo.json":  &fstest.MapFile{Data: data},
		})
		return err
	}
	if err := load(map[string]any{"default": ".demo", "env": []any{map[string]any{"name": "DEMO_HOME"}}}); err != nil {
		t.Fatalf("valid declaration rejected: %v", err)
	}
	for _, tt := range []struct {
		name string
		home map[string]any
		want string
	}{
		{"absolute default", map[string]any{"default": "/demo"}, "config_home.default"},
		{"bad env name", map[string]any{"default": ".demo", "env": []any{map[string]any{"name": "demo-home"}}}, "config_home.env.name"},
		{"escaping join", map[string]any{"default": ".demo", "env": []any{map[string]any{"name": "XDG", "join": "../x"}}}, "config_home.env.join"},
		{"fixed with env", map[string]any{"default": ".demo", "fixed": true, "env": []any{map[string]any{"name": "DEMO_HOME"}}}, "config_home.fixed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := load(tt.home); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err=%v want %s", err, tt.want)
			}
		})
	}
}

func TestOverlayAgentFieldOwners(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	overlay := filepath.Join(work, OverlayFilename)
	data := `{"agents":{"pi":{"config_dir":"/tmp/pi"},"codex":{"path":"codex"},"claude":{"config_dir":"~/c"}}}`
	if err := os.WriteFile(overlay, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	file, names, err := OverlayAgentFieldOwners("config_dir")
	if err != nil {
		t.Fatal(err)
	}
	if !sameFile(t, file, overlay) || !slices.Equal(names, []string{"claude", "pi"}) {
		t.Fatalf("file=%q names=%v", file, names)
	}
}

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

func TestOverlayConfigDirNeverMerged(t *testing.T) {
	scope := map[string]any{"agents": map[string]any{"codex": map[string]any{"config_dir": "/scope/codex"}}}
	overlay := map[string]any{"agents": map[string]any{
		"codex":  map[string]any{"config_dir": "relative"},
		"claude": map[string]any{"config_dir": "/overlay/claude"},
	}}
	merged, err := mergeOverlayRaw(scope, overlay)
	if err != nil {
		t.Fatal(err)
	}
	agents := merged["agents"].(map[string]any)
	if got := agents["codex"].(map[string]any)["config_dir"]; got != "/scope/codex" {
		t.Fatalf("scope value lost: %v", got)
	}
	if _, ok := agents["claude"]; ok {
		t.Fatal("overlay agent with only config_dir merged")
	}
	if _, ok := overlay["agents"].(map[string]any)["codex"].(map[string]any)["config_dir"]; !ok {
		t.Fatal("caller overlay modified")
	}
}

func TestOverlayConfigDirOnlyAgentValidates(t *testing.T) {
	overlay := map[string]any{"agents": map[string]any{"myagent": map[string]any{"config_dir": "~/agent"}}}
	cfg, err := MergeScopeAndOverlay(DefaultConfig(), overlay)
	if err != nil {
		t.Fatalf("config_dir-only overlay agent failed validation: %v", err)
	}
	if _, ok := cfg.Agents["myagent"]; ok {
		t.Fatal("empty overlay agent merged")
	}
}
