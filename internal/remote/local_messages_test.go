package remote

import (
	"errors"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

func TestLocalCleanupWarningsShowPhysicalEvidenceRefs(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "")
	config.ApplyLanguageArgument([]string{"--lang", "en"})
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
	logical := "refs/heads/kander/project/task/g1/commit"
	for _, report := range []EvidenceCleanupReport{
		{Err: errors.New("failed"), Scope: []string{logical + "*"}},
		{Kept: []KeptEvidenceRef{{Ref: logical, Reason: "failed"}}},
		{Kept: []KeptEvidenceRef{{Ref: logical, Reason: "failed", Unconfirmed: true}}},
	} {
		report.Local = true
		warning := report.Warning()
		if strings.Contains(warning, "remote") || strings.Contains(warning, "refs/heads/kander/") || !strings.Contains(warning, "refs/kander/evidence/") {
			t.Fatalf("warning=%s", warning)
		}
	}
}

func TestGCSelectsLocalBindingMessages(t *testing.T) {
	for _, local := range []bool{false, true} {
		binding := "https://example.invalid/repo"
		if local {
			binding = api.LocalRemote("host", strings.Repeat("a", 64))
		}
		r := gcRun{s: &Session{Info: api.Project{Remote: binding}}}
		for _, id := range []string{"gc.client_origin_unverified", "gc.client_fetch_deferred", "gc.client_unintegrated"} {
			want := id
			if local {
				want = strings.Replace(id, "gc.client_", "gc.client_local_", 1)
			}
			if got := r.bindingText(id, "commit", "target"); got != config.Text(want, "commit", "target") {
				t.Fatalf("%s: %s", id, got)
			}
		}
	}
}
