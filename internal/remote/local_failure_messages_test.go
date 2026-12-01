package remote

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

func TestIntegrationFailureMessagesFollowRepositoryBinding(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			isolateGitConfig(t)
			t.Setenv(config.EnvLang, "en")
			t.Setenv(config.EnvLangCLI, "")
			config.ApplyLanguageArgument([]string{"--lang", "en"})
			t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
			for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"} {
				t.Setenv(name, "")
			}
			binding := "https://example.invalid/project.git"
			if local {
				binding = api.LocalRemote("host", strings.Repeat("a", 64))
			}
			s := &Session{Home: t.TempDir(), Info: api.Project{Remote: binding}}
			repo := t.TempDir()
			localTestGit(t, repo, "init", "-q")
			unrelated := t.TempDir()
			t.Chdir(unrelated)
			for _, tc := range []struct {
				name, originID, localID string
				run                     func() error
			}{
				{"recovery", "remote.integration_recovery_required", "remote.local_integration_recovery_required", func() error { return s.VerifyIntegration(t.Context(), repo, api.Integration{}) }},
				{"identity", "remote.integration_auto_merge_identity", "remote.local_integration_auto_merge_identity", func() error { return s.gitIdentity(t.Context(), repo) }},
				{"checkout", "remote.wrap_up_checkout_required", "remote.local_wrap_up_checkout_required", func() error { _, err := s.completionCheckout(t.Context(), unrelated); return err }},
			} {
				t.Run(tc.name, func(t *testing.T) {
					id := tc.originID
					var args []any
					if tc.name == "checkout" {
						args = []any{unrelated, binding}
					}
					if local {
						id = tc.localID
						if tc.name == "checkout" {
							args = []any{unrelated}
						}
					}
					err := tc.run()
					if err == nil {
						t.Fatal("expected binding-specific failure")
					}
					message := err.Error()
					if tc.name == "checkout" {
						failure, ok := err.(*api.Error)
						if !ok || failure.Code != api.CodeEvidenceIncomplete {
							t.Fatalf("checkout=%v", err)
						}
						message = failure.Message
					}
					if message != config.Text(id, args...) {
						t.Fatalf("message=%s want %s", message, config.Text(id, args...))
					}
				})
			}
		})
	}
}
