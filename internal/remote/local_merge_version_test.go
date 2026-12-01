package remote_test

import (
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestMergeVersionFailureFollowsRepositoryBinding(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			var f *integrationFixture
			if local {
				f = newLocalIntegrationFixture(t, false)
			} else {
				f = newIntegrationGitFixture(t)
			}
			f.reviewedTask()
			f.mergeIdentity()
			if local {
				commitFile(t, f.second, "other.txt", "foreign\n", "Foreign work")
			} else {
				f.advanceTarget("other.txt")
			}
			f.gitWrapper(`for a do case "$a" in merge-tree) exit 129;; esac; done
exec "$KANDER_TEST_REAL_GIT" "$@"
`)
			_, err := f.a.Integrate(t.Context(), f.first, f.options("old-git-message"))
			id := "remote.integration_auto_merge_git_version"
			if local {
				id = "remote.local_integration_auto_merge_git_version"
			}
			if err == nil || err.Error() != config.Text(id, "2.38") {
				t.Fatalf("message=%v want %s", err, config.Text(id, "2.38"))
			}
		})
	}
}
