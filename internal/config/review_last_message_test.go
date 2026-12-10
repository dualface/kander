package config

import (
	"slices"
	"testing"
)

func TestReviewLastMessageReportDeclarations(t *testing.T) {
	var declared []string
	for name, emb := range embeddedAgents {
		if emb.Review != nil && emb.Review.LastMessageReport {
			declared = append(declared, name)
		}
	}
	slices.Sort(declared)
	if want := []string{"agy", "claude", "cursor", "droid", "grok", "kimi"}; !slices.Equal(declared, want) {
		t.Fatalf("built-in definitions declaring last_message_report: %v, want %v", declared, want)
	}
	for _, name := range declared {
		if !ReviewLastMessageReport(name) {
			t.Fatalf("%s: lookup disagrees with the definition", name)
		}
	}
	if ReviewLastMessageReport("codex") || ReviewLastMessageReport("no-such-agent") {
		t.Fatal("an agent without the declaration must report false")
	}
}
