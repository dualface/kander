package worker

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestRulesUpdateNewerPackageAfterInterruptedInstall(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	const (
		task      = "20270101-active-task"
		written   = "KANDER-CODE-RULES.md"
		untouched = "KANDER-GIT-RULES.md"
		added     = "KANDER-REVIEW-RULES.md"
		template  = "templates/note.md"
		leader    = "leader/KANDER-LEADER.md"
	)
	for _, tc := range []struct {
		name            string
		mixed, failScan bool
	}{
		{name: "only template left"},
		{name: "new rules and delayed scan", mixed: true, failScan: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, dir := t.TempDir(), seedEmbeddedRulesDir(t)
			srv, hs := newFakeRulesServer(t)
			srv.taskStates[task] = "working"
			testassert.NoErr(t, remote.WriteCredential(home, remote.Credential{
				ServerURL: hs.URL, ClientID: "c-host", ProjectID: "p-1", TaskID: task,
				ExecutionID: "ex-1", Generation: 1, Token: "tok", Window: "herdr-core:t1", Session: "agyc s1",
			}))
			offer := func(rev int, files map[string]string) {
				name, archive, sum := buildWorkerRulesArchive(t, "2.0.8", rev, "2.0.8", "changes", files)
				srv.mu.Lock()
				defer srv.mu.Unlock()
				srv.pkgData[name] = archive
				srv.offer = api.RulesOffer{Enabled: true, Status: api.RulesOfferAvailable, Package: &api.RulesPackageSummary{
					Name: name, RulesVersion: "2.0.8", Revision: rev, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum,
				}}
			}
			beat := func(agent *hostAgent) {
				t.Helper()
				_, _, err := agent.beat(t.Context(), hs.URL)
				testassert.NoErr(t, err)
			}
			offer(1, map[string]string{written: "# code\n", untouched: "# never written\n"})
			first := newTestRulesHost(t, home, dir, func(o *Options) {
				o.rulesInstallPackage = func(_ context.Context, paths config.InstallPaths, pkg *rulespack.Package) (install.RulesPackageInstallResult, error) {
					testkit.WriteFile(t, filepath.Join(paths.RulesDir, written), string(pkg.Files[written]))
					return install.RulesPackageInstallResult{}, errors.New("interrupted after writing code rules")
				}
			})
			beat(first)
			reports := srv.getReports()
			testassert.Len(t, reports, 1)
			testassert.Eq(t, reports[0].Result, api.RulesResultFailed)
			changes := map[string]string{written: "# code\n", template: "# template\n"}
			files := []string{written, template}
			relevant := []string{written}
			if tc.mixed {
				changes[added] = "# review\n"
				changes[leader] = "# leader\n"
				files = []string{written, added, leader, template}
				relevant = append(relevant, added)
			}
			offer(2, changes)
			next := newTestRulesHost(t, home, dir, nil)
			if tc.failScan {
				next.rules.scanFn = func(string) ([]remote.Credential, error) { return nil, errors.New("scan unavailable") }
			}
			beat(next)
			reports = srv.getReports()
			testassert.Len(t, reports, 2)
			testassert.Eq(t, reports[1].Result, api.RulesResultInstalled)
			if got := reports[1].ChangedFiles; !slices.Equal(got, files) {
				t.Errorf("installed files = %v, want %v", got, files)
			}
			if tc.failScan {
				next.rules.notifyPending(t.Context())
				testassert.Len(t, srv.getNotes(), 0)
				next = newTestRulesHost(t, home, dir, nil)
			}
			next.rules.notifyPending(t.Context())
			notes := srv.getTaskNotes(task)
			testassert.Len(t, notes, 1)
			testassert.Eq(t, notes[0].Message, formatRulesNotifyMessage("2.0.8-r2", relevant))
			again := newTestRulesHost(t, home, dir, nil)
			beat(again)
			again.rules.notifyPending(t.Context())
			testassert.Len(t, srv.getTaskNotes(task), 1)
		})
	}
}

func TestRulesUpdateRecoverOnlyCompletedRemovals(t *testing.T) {
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	removed, retained := "snippets/removed.md", "snippets/retained.md"
	testkit.WriteFile(t, filepath.Join(paths.RulesDir, retained), "retained")
	var updater rulesUpdater
	updater.state.Staging = &rulesInstalledRecord{
		PackageSHA256: "r1",
		StagedHashes:  map[string]string{removed: "", retained: ""},
	}
	got := updater.recoveredChanges(paths, &rulespack.Package{SHA256: "r2"}, nil)
	testassert.DeepEq(t, got, []string{removed})
}
