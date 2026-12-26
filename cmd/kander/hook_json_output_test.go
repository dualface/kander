package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/server/eventstore"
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

	evStore, err := eventstore.Open(dataDir, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	_, err = evStore.AppendBatch(context.Background(), []eventstore.Record{{
		OutboxID: "ob-e2e-1",
		Event: api.Event{
			At:          t0,
			ProjectID:   "p-demo",
			ProjectName: "demo",
			Kind:        api.EventTaskChanged,
			Type:        api.EventTypeTaskMoved,
			TaskID:      "20261214-e2e-task",
			State:       "review",
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	evID := evStore.Epoch() + ":1"
	if err := evStore.Close(); err != nil {
		t.Fatal(err)
	}

	requireResult(t, runKander(t, "hook", "list", "--data", dataDir, "--json"), "hook list", "hooks")
	requireResult(t, runKander(t, "hook", "show", "e2e-hook", "--scope", "server", "--data", dataDir, "--json"), "hook show", "scope", "name", "definition", "counts")
	requireResult(t, runKander(t, "hook", "check", "--scope", "server", "--data", dataDir, "--json"), "hook check", "ok", "checked", "errors", "warnings", "results")
	requireResult(t, runKander(t, "hook", "test", "e2e-hook", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--json"), "hook test", "scope", "hook", "matched", "reason", "fired", "webhook")
	requireResult(t, runKander(t, "hook", "replay", "e2e-hook", "--scope", "server", "--data", dataDir, "--event-id", evID, "--json"), "hook replay", "scope", "hook", "enqueued", "delivery_ids")
	requireResult(t, runKander(t, "hook", "deliveries", "--scope", "server", "--data", dataDir, "--json"), "hook deliveries", "deliveries")

	store, err := hooks.OpenStore(filepath.Join(dataDir, hooks.DispatchDBName), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimDue(context.Background(), hooks.ClaimDueOptions{Limit: 10})
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimDue: len=%d err=%v", len(claimed), err)
	}
	if err := store.MarkDead(context.Background(), claimed[0].ID, 500, "boom"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	requireResult(t, runKander(t, "hook", "retry", "--hook", "e2e-hook", "--dead", "--scope", "server", "--data", dataDir, "--json"), "hook retry", "scope", "online", "requeued", "delivery_ids")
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
