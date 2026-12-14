package main

import (
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func TestJSONServerGCEvents(t *testing.T) {
	serverCommandEnv(t)
	dir := t.TempDir()

	// Seed expired events directly into events.sqlite so real CLI `kander server gc --json`
	// exercises both dry-run and real pruning output.
	oldTime := time.Now().UTC().Add(-10 * 24 * time.Hour)
	store, err := eventstore.Open(dir, func() time.Time { return oldTime })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendBatch(t.Context(), []eventstore.Record{
		{
			OutboxID: "cli-gc-1",
			Event: api.Event{
				Kind:        "task_created",
				Type:        api.EventTypeTaskCreated,
				ProjectID:   "p-0123456789abcdef",
				ProjectName: "demo",
				TaskID:      "20261201-cli-gc-1",
				At:          oldTime,
				Source:      "api",
			},
		},
		{
			OutboxID: "cli-gc-2",
			Event: api.Event{
				Kind:        "task_created",
				Type:        api.EventTypeTaskCreated,
				ProjectID:   "p-0123456789abcdef",
				ProjectName: "demo",
				TaskID:      "20261201-cli-gc-2",
				At:          oldTime,
				Source:      "api",
			},
		},
	}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	dry := requireResult(t, runServerJSON(t, "gc", "--json", "--data", dir, "--dry-run", "--older-than", "7d"), "gc dry-run", "dry_run", "events")
	if dry["dry_run"] != true {
		t.Fatalf("gc dry-run: %v", dry)
	}
	dryEvents, ok := dry["events"].(map[string]any)
	if !ok || dryEvents["pruned"] != float64(2) || dryEvents["pruned_through_seq"] != float64(2) {
		t.Fatalf("gc dry-run events: %v", dry["events"])
	}

	real := requireResult(t, runServerJSON(t, "gc", "--json", "--data", dir, "--yes", "--older-than", "7d"), "gc real", "dry_run", "events")
	if real["dry_run"] != false {
		t.Fatalf("gc real: %v", real)
	}
	realEvents, ok := real["events"].(map[string]any)
	if !ok || realEvents["pruned"] != float64(2) || realEvents["pruned_through_seq"] != float64(2) {
		t.Fatalf("gc real events: %v", real["events"])
	}
}
