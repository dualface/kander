package main

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/remote"
)

func TestRequestKindErrorListsEveryAcceptedKind(t *testing.T) {
	unboundCheckout(t)
	for _, language := range []string{"en", "cn", "ja"} {
		result := runCLI(t, "--lang", language, "request", sampleTask, "bogus", "text")
		if result.code != 2 {
			t.Fatalf("%s: exit=%d stderr=%s", language, result.code, result.stderr)
		}
		message, _, _ := strings.Cut(result.stderr, "\n")
		for _, kind := range remote.RequestKinds() {
			if !strings.Contains(message, kind) {
				t.Errorf("%s: the error does not list %q: %s", language, kind, message)
			}
		}
		for _, kind := range []string{"wrap-up", "fix", "sync"} {
			if strings.Contains(message, kind) {
				t.Errorf("%s: the error lists retired kind %s: %s", language, kind, message)
			}
		}
	}
}
