package config

import (
	"strings"
	"testing"
)

func TestCodexTrustDialogHasRepositoryRootRemedy(t *testing.T) {
	definition := AgentFor(nil, "codex")
	for _, rule := range definition.RenameDelivery.Blocked {
		if rule.Match == "Trust this folder?" {
			if !strings.Contains(rule.Remedy, "repository root") || !strings.Contains(rule.Remedy, "Trust and continue") || !strings.Contains(rule.Remedy, "codex") {
				t.Fatalf("remedy=%s", rule.Remedy)
			}
			return
		}
	}
	t.Fatal("trust dialog rule missing")
}
