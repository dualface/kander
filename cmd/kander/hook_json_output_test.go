package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestJSONHookSubcommands(t *testing.T) {
	home := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "server-data")
	serverHooks := filepath.Join(dataDir, "hooks")
	if err := os.MkdirAll(serverHooks, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("KANDER_CLIENT_HOME", filepath.Join(home, "client-home"))

	hookBody := `{
  "schema_version": 1,
  "name": "e2e-hook",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://hooks.example.com/${E2E_SECRET}"}
}`
	if err := os.WriteFile(filepath.Join(serverHooks, "e2e-hook.json"), []byte(hookBody), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("E2E_SECRET", "never-leak-this")

	requireResult(t, runKander(t, "hook", "list", "--data", dataDir, "--json"), "hook list", "hooks")
	requireResult(t, runKander(t, "hook", "show", "e2e-hook", "--scope", "server", "--data", dataDir, "--json"), "hook show", "scope", "name", "definition", "counts")
	requireResult(t, runKander(t, "hook", "check", "--scope", "server", "--data", dataDir, "--json"), "hook check", "ok", "checked", "errors", "warnings", "results")
	requireResult(t, runKander(t, "hook", "test", "e2e-hook", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--json"), "hook test", "scope", "hook", "matched", "reason", "fired", "webhook")
	requireResult(t, runKander(t, "hook", "deliveries", "--scope", "server", "--data", dataDir, "--json"), "hook deliveries", "deliveries")
	requireResult(t, runKander(t, "hook", "reload", "--scope", "server", "--data", dataDir, "--json"), "hook reload", "scopes")

	res := runKander(t, "hook", "retry", "--scope", "server", "--json")
	if res.code != 2 {
		t.Fatalf("hook retry usage error: exit=%d stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
	}
	res = runKander(t, "hook", "replay", "e2e-hook", "--scope", "server", "--json")
	if res.code != 2 {
		t.Fatalf("hook replay usage error: exit=%d stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
	}
}
