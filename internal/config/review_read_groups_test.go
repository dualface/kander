package config

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestCodexDeclaresReviewWindowsReadGroups(t *testing.T) {
	if got := ReviewWindowsReadGroups("codex"); !slices.Equal(got, []string{"CodexSandboxUsers"}) {
		t.Fatalf("codex groups = %v", got)
	}
	for _, name := range EmbeddedAgentNames() {
		if name == "codex" {
			continue
		}
		if got := ReviewWindowsReadGroups(name); len(got) != 0 {
			t.Fatalf("%s unexpectedly declares review read groups: %v", name, got)
		}
	}
	if got := ReviewWindowsReadGroups("no-such-agent"); got != nil {
		t.Fatalf("unknown agent resolved groups: %v", got)
	}
	returned := ReviewWindowsReadGroups("codex")
	returned[0] = "Users"
	if got := ReviewWindowsReadGroups("codex"); got[0] != "CodexSandboxUsers" {
		t.Fatalf("caller mutation leaked into built-in table: %v", got)
	}
}

func TestReviewWindowsReadGroupsRejectedInAgentJSON(t *testing.T) {
	doc := minimalExternalAgentDoc("demo")
	doc["review_windows_read_groups"] = []string{"Users"}
	data, _ := json.Marshal(doc)
	_, _, err := loadEmbeddedAgentsFrom(fstest.MapFS{
		"index.json": &fstest.MapFile{Data: []byte(`["demo"]`)},
		"demo.json":  &fstest.MapFile{Data: data},
	})
	if err == nil || !strings.Contains(err.Error(), "review_windows_read_groups") {
		t.Fatalf("review_windows_read_groups must be rejected by strict decoder: %v", err)
	}
}
