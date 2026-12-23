package remote

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRunInitBindsWritesRulesAndAutoInitializesPolicy(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, func(cfg *config.Config) { cfg.Server.URL, cfg.Project.Name = "", "" })
	repo := initRulesRepository(t)
	writeFile(t, filepath.Join(repo, "CLAUDE.md"), "# Mine\n")

	var remarks []string
	outcome, err := RunInit(t.Context(), InitOptions{
		Dir:          repo,
		ServerURL:    url,
		ServerURLSet: true,
		ProjectName:  "golf",
		ProjectSet:   true,
		PolicyMode:   InitPolicyAuto,
		OnRemark: func(code, _ string) {
			remarks = append(remarks, code)
		},
	})
	testassert.NoErr(t, err, "RunInit")
	testassert.Eq(t, outcome.ProjectName, "golf", "project name")
	testassert.Eq(t, outcome.Binding, "origin", "binding kind")
	testassert.Eq(t, outcome.ServerURL, url, "server url")
	testassert.NotEq(t, len(outcome.RulesWritten), 0, "rules files written")
	testassert.True(t, outcome.PolicyWritten != nil && outcome.PolicyWritten.Revision > 0, "auto policy written")
	testassert.False(t, outcome.PolicyUnset, "policy should be set")
	testassert.True(t, slices.Contains(remarks, noticeRulesCommit), "commit hint emitted: %v", remarks)

	overlay, err := config.ReadOverlayFile(filepath.Join(repo, config.OverlayFilename))
	testassert.NoErr(t, err, "read overlay")
	gotName, _ := config.OverlayGet(overlay, "project", "name")
	testassert.Eq(t, gotName, "golf", "overlay project.name")
}
