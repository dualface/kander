package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestLegacyCleanupNeverExecutesRepoBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell probe script")
	}
	home, cfgPath, _ := isolateMigrateEnv(t)
	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	repo := filepath.Join(home, "works", "untrusted-bin")
	initGitRepoWithOrigin(t, repo, "")
	writeV1Board(t, repo)
	sentinel := filepath.Join(t.TempDir(), "pwned")
	binPath := filepath.Join(repo, ".kander", "bin", "kander")
	testkit.WriteFile(t, binPath, "#!/bin/sh\necho executed > "+sentinel+"\n")
	testassert.NoErr(t, os.Chmod(binPath, 0o755))
	testkit.WriteFile(t, filepath.Join(repo, ".kander", "config.json"), `{"launcher":"tmux"}`)

	ui := &fakeUI{
		t:       t,
		selects: []string{"clean", "skip"},
		inputs:  []string{"untrusted-bin"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:      ui,
		FromDir: repo,
		Out:     &out,
		Err:     &errOut,
		RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
			return server.ImportOutcome{Result: api.ImportResult{Tasks: 1}}, nil
		},
		RunInit: func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
			return remote.InitOutcome{ProjectName: opts.ProjectName, ServerURL: "http://127.0.0.1:7878", Binding: "local"}, nil
		},
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.True(t, res.Completed)
	_, statErr := os.Stat(sentinel)
	testassert.True(t, os.IsNotExist(statErr), "repo binary inside .kander/bin/kander must NEVER be executed")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(binPath)), "unconfirmed binary must be kept for manual cleanup")
	testassert.Contains(t, out.String(), binPath)
	overlay, err := config.ReadOverlayFile(filepath.Join(repo, config.OverlayFilename))
	testassert.NoErr(t, err)
	val, ok := config.OverlayGet(overlay, "launcher")
	testassert.True(t, ok && val == "tmux", "allowed .kander/config.json setting must still migrate to overlay: %+v", overlay)
}

func TestFromDirUsesCandidateServerNotCWDServer(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)

	storeA, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = storeA.Close() })
	httpA := httptest.NewServer(storeA.Handler())
	t.Cleanup(httpA.Close)

	dataB := filepath.Join(home, ".local", "share", "kander-server")
	storeB, err := server.Open(server.Options{
		DataDir: dataB,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = storeB.Close() })
	httpB := httptest.NewServer(storeB.Handler())
	t.Cleanup(httpB.Close)

	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	baseCfg.Server.URL = httpB.URL
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	cwdRepo := filepath.Join(home, "works", "cwd-bound-to-a")
	initGitRepoWithOrigin(t, cwdRepo, "")
	testkit.WriteFile(t, filepath.Join(cwdRepo, config.OverlayFilename), `{"server":{"url":"`+httpA.URL+`"},"project":{"name":"proj-a"}}`)

	targetRepo := filepath.Join(home, "works", "target-v1")
	initGitRepoWithOrigin(t, targetRepo, "")
	writeV1Board(t, targetRepo)

	t.Chdir(cwdRepo)
	ui := &fakeUI{
		t:       t,
		selects: []string{"skip"},
		inputs:  []string{"target-v1"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		FromDir:    targetRepo,
		CWD:        cwdRepo,
		Out:        &out,
		Err:        &errOut,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 1)
	testassert.NoErr(t, res.Imported[0].Err, "out=%s err=%s", out.String(), errOut.String())

	cliA, err := client.New(httpA.URL, "check-a")
	testassert.NoErr(t, err)
	projsA, err := cliA.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projsA.Projects, 0, "server A (CWD overlay) must not receive target-v1 import")

	cliB, err := client.New(httpB.URL, "check-b")
	testassert.NoErr(t, err)
	projsB, err := cliB.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projsB.Projects, 1, "server B (candidate global config) must receive target-v1")
	testassert.Eq(t, projsB.Projects[0].Name, "target-v1")
	tasksB, err := cliB.Project(projsB.Projects[0].ID).List(t.Context(), "todo")
	testassert.NoErr(t, err)
	testassert.Len(t, tasksB.Tasks, 1)
	testassert.Eq(t, tasksB.Tasks[0].TaskID, "20260101-demo-v1-task")
}

func TestInitRemarkFailureReportedAndContinuesNextProject(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	parent := filepath.Join(home, "repos")
	repo1 := filepath.Join(parent, "p-one")
	repo2 := filepath.Join(parent, "p-two")
	writeV1Board(t, repo1)
	writeV1Board(t, repo2)

	ui := &fakeUI{
		t:            t,
		multiSelects: [][]string{{repo1, repo2}},
		selects:      []string{"skip", "skip"},
		inputs:       []string{"p-one", "p-two"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:      ui,
		ScanDir: parent,
		Out:     &out,
		Err:     &errOut,
		RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
			return server.ImportOutcome{Result: api.ImportResult{Tasks: 1}}, nil
		},
		RunInit: func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
			if opts.ProjectName == "p-one" && opts.OnRemark != nil {
				opts.OnRemark("project_rules_not_written", "permission denied writing AGENTS.md")
			}
			return remote.InitOutcome{ProjectName: opts.ProjectName, ServerURL: "http://127.0.0.1:7878", Binding: "local"}, nil
		},
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 2)
	testassert.True(t, res.Imported[0].HadInitWarning)
	testassert.False(t, res.Imported[1].HadInitWarning)
	testassert.Contains(t, errOut.String(), "permission denied writing AGENTS.md")
	testassert.Contains(t, errOut.String(), "kander init --project p-one")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(repo1, "kanban", "todo", "20260101-demo-v1-task", "spec.md"))))
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(repo2, "kanban", "todo", "20260101-demo-v1-task", "spec.md"))))
}

func TestCancelOnBoundCWDPreservesBoundCWD(t *testing.T) {
	home, _, _ := isolateMigrateEnv(t)
	boundRepo := filepath.Join(home, "works", "already-bound")
	testkit.WriteFile(t, filepath.Join(boundRepo, config.OverlayFilename), `{"project":{"name":"already-bound"}}`)

	marked := false
	ui := &fakeUI{t: t, cancelOnNote: 1}
	var errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:       ui,
		FirstRun: true,
		CWD:      boundRepo,
		Out:      io.Discard,
		Err:      &errOut,
		MarkGuided: func(time.Time) error {
			marked = true
			return nil
		},
	})
	testassert.NoErr(t, err)
	testassert.True(t, res.Cancelled)
	testassert.True(t, res.BoundCWD, "cancelling Step 1 in an already-bound repo must still report BoundCWD=true")
	testassert.True(t, marked)
	testassert.Contains(t, errOut.String(), "kander migrate")
}

func TestConfigStepDistinguishesReadOnlyVsRepairedWithBackup(t *testing.T) {
	isolateMigrateEnv(t)
	summary := config.V1ConfigSummary{
		Path:                 "/tmp/config.json",
		Exists:               true,
		PreservedKeys:        []string{"language"},
		LegacyExecutionTiers: []string{"kanban_agents.large"},
		RetiredKeys:          []string{"install_rules"},
	}

	readOnlyText := formatConfigSummary(summary, false, "")
	testassert.Contains(t, readOnlyText, "not yet rewritten")
	testassert.Contains(t, readOnlyText, "not yet removed")
	testassert.Contains(t, readOnlyText, "no backup was created")
	testassert.NotContains(t, readOnlyText, "Configuration backup saved at")

	repairedText := formatConfigSummary(summary, true, "/tmp/config.json.bak.20261223")
	testassert.Contains(t, repairedText, "Auto-upgraded execution tiers")
	testassert.Contains(t, repairedText, "Retired keys cleaned up")
	testassert.Contains(t, repairedText, "/tmp/config.json.bak.20261223")
}

func TestMarkGuidedFailureReportedToCaller(t *testing.T) {
	isolateMigrateEnv(t)
	ui := &fakeUI{t: t, selects: []string{"done"}}
	var errOut bytes.Buffer
	diskErr := errors.New("disk full")
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		Out:        io.Discard,
		Err:        &errOut,
		MarkGuided: func(time.Time) error { return diskErr },
	})
	testassert.ErrIs(t, err, diskErr)
	testassert.ErrIs(t, res.GuideRecordErr, diskErr)
	testassert.Contains(t, errOut.String(), "disk full")
	testassert.Contains(t, errOut.String(), "kander migrate")
}

func TestImportCtrlCCancellationStopsWizardAndMarksFirstRunGuided(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	parent := filepath.Join(home, "repos")
	repo1 := filepath.Join(parent, "p-one")
	repo2 := filepath.Join(parent, "p-two")
	writeV1Board(t, repo1)
	writeV1Board(t, repo2)

	importCalls := 0
	marked := false
	ui := &fakeUI{
		t:            t,
		multiSelects: [][]string{{repo1, repo2}},
		selects:      []string{"skip"},
		inputs:       []string{"p-one"},
	}
	var errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:       ui,
		ScanDir:  parent,
		FirstRun: true,
		Out:      io.Discard,
		Err:      &errOut,
		RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
			importCalls++
			return server.ImportOutcome{Cancelled: true}, errors.New("import cancelled")
		},
		MarkGuided: func(time.Time) error {
			marked = true
			return nil
		},
	})
	testassert.NoErr(t, err)
	testassert.True(t, res.Cancelled, "RunImport Cancelled=true must trigger wizard cancellation")
	testassert.Eq(t, importCalls, 1, "second project must not be prompted or imported after Ctrl+C")
	testassert.True(t, marked, "first-run cancellation must record v1_migration_guided_at")
	testassert.Contains(t, errOut.String(), "kander migrate")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(repo1, "kanban", "todo", "20260101-demo-v1-task", "spec.md"))))
}

func TestNestedSubdirInsideGitRepoDoesNotOverwriteOuterOverlay(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	ws := filepath.Join(home, "ws")
	outer := filepath.Join(ws, "outer")
	inner := filepath.Join(outer, "inner")
	initGitRepoWithOrigin(t, outer, "")
	writeV1Board(t, outer)
	writeV1Board(t, inner)

	var initProjects []string
	ui := &fakeUI{
		t:            t,
		multiSelects: [][]string{{outer, inner}},
		selects:      []string{"skip"},
		inputs:       []string{"outer"},
	}
	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:      ui,
		ScanDir: ws,
		Out:     &out,
		Err:     &errOut,
		RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
			return server.ImportOutcome{Result: api.ImportResult{Tasks: 1}}, nil
		},
		RunInit: func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
			initProjects = append(initProjects, opts.ProjectName)
			testkit.WriteFile(t, filepath.Join(outer, config.OverlayFilename), `{"project":{"name":"`+opts.ProjectName+`"}}`)
			return remote.InitOutcome{ProjectName: opts.ProjectName, ServerURL: "http://127.0.0.1:7878", Binding: "local"}, nil
		},
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 2)
	testassert.NoErr(t, res.Imported[0].Err)
	testassert.Err(t, res.Imported[1].Err)
	testassert.Len(t, initProjects, 1, "inner sharing outer overlay must be blocked before writing")
	testassert.Eq(t, boundProjectName(outer), "outer", "outer overlay must remain bound to outer")
	testassert.Contains(t, errOut.String(), filepath.Join(outer, config.OverlayFilename))
	testassert.Contains(t, errOut.String(), "kander migrate --from")
}

func TestManualRecoveryCommandsPreserveTargetOriginLocalAndShellQuoting(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	repoWithSpaces := filepath.Join(home, "old projects", "demo app")
	initGitRepoWithOrigin(t, repoWithSpaces, "https://github.com/example/demo.git")
	writeV1Board(t, repoWithSpaces)

	uiImportReject := &fakeUI{
		t:       t,
		selects: []string{"origin", "skip", "skip"},
		inputs:  []string{"demo-app"},
	}
	var errOut1 bytes.Buffer
	res1, err := Run(t.Context(), RunOptions{
		UI:      uiImportReject,
		FromDir: repoWithSpaces,
		Out:     io.Discard,
		Err:     &errOut1,
		RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
			return server.ImportOutcome{}, &api.Error{Code: api.CodeBoardRejected, Message: "conflict"}
		},
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.True(t, res1.HasFailure())
	testassert.Contains(t, errOut1.String(), "cd "+shellQuote(repoWithSpaces)+" && kander server import")
	testassert.Contains(t, errOut1.String(), "--git-remote https://github.com/example/demo.git")

	uiLocalInitReject := &fakeUI{
		t:       t,
		selects: []string{"local", "skip"},
		inputs:  []string{"demo-app"},
	}
	var errOut2 bytes.Buffer
	res2, err := Run(t.Context(), RunOptions{
		UI:      uiLocalInitReject,
		FromDir: repoWithSpaces,
		Out:     io.Discard,
		Err:     &errOut2,
		RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
			return server.ImportOutcome{Result: api.ImportResult{Tasks: 1}}, nil
		},
		RunInit: func(_ context.Context, _ remote.InitOptions) (remote.InitOutcome, error) {
			return remote.InitOutcome{}, errors.New("binding conflict")
		},
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.True(t, res2.HasFailure())
	testassert.Contains(t, errOut2.String(), "cd "+shellQuote(repoWithSpaces)+" && kander init --project demo-app --local")

	uiSuccess := &fakeUI{
		t:       t,
		selects: []string{"origin", "skip"},
		inputs:  []string{"demo-app"},
	}
	var out3 bytes.Buffer
	res3, err := Run(t.Context(), RunOptions{
		UI:      uiSuccess,
		FromDir: repoWithSpaces,
		Out:     &out3,
		Err:     io.Discard,
		RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
			return server.ImportOutcome{Result: api.ImportResult{Tasks: 1}}, nil
		},
		RunInit: func(_ context.Context, _ remote.InitOptions) (remote.InitOutcome, error) {
			return remote.InitOutcome{
				ProjectName:  "demo-app",
				ServerURL:    "http://127.0.0.1:7878",
				Binding:      "origin",
				RulesWritten: []string{filepath.Join(repoWithSpaces, "AGENTS.md")},
			}, nil
		},
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.False(t, res3.HasFailure())
	quoted := shellQuote(repoWithSpaces)
	testassert.Contains(t, out3.String(), "cd "+quoted)
	if runtime.GOOS != "windows" {
		cmd := exec.Command("sh", "-c", "cd "+quoted+" && pwd -P")
		gotDir, cerr := cmd.CombinedOutput()
		testassert.NoErr(t, cerr, "POSIX cd failed: %s", string(gotDir))
		testassert.Eq(t, strings.TrimSpace(string(gotDir)), repoWithSpaces)
	}
}

func TestLegacyConfigAndTerminalIOFailuresReportedAndContinue(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires non-root POSIX chmod permissions")
	}
	for _, mode := range []string{"config-read", "terminal-read", "terminal-write"} {
		t.Run(mode, func(t *testing.T) {
			home, cfgPath, _ := isolateMigrateEnv(t)
			baseCfg := config.DefaultConfig()
			baseCfg.WelcomeComplete = true
			rawCfg, err := json.Marshal(baseCfg)
			testassert.NoErr(t, err)
			testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

			parent := filepath.Join(home, "repos")
			repo1 := filepath.Join(parent, "p-one")
			repo2 := filepath.Join(parent, "p-two")
			initGitRepoWithOrigin(t, repo1, "")
			writeV1Board(t, repo1)
			writeV1Board(t, repo2)

			cfg1 := filepath.Join(repo1, ".kander", "config.json")
			term1 := filepath.Join(repo1, ".kander", "share", "terminals", "custom.json")
			testkit.WriteFile(t, cfg1, `{"launcher":"tmux"}`)
			testkit.WriteFile(t, term1, `{"name":"custom"}`)
			globalTerms := filepath.Join(home, ".local", "share", "kander", "terminals")

			switch mode {
			case "config-read":
				testassert.NoErr(t, os.Chmod(cfg1, 0o000))
				t.Cleanup(func() { _ = os.Chmod(cfg1, 0o600) })
			case "terminal-read":
				testassert.NoErr(t, os.Chmod(term1, 0o000))
				t.Cleanup(func() { _ = os.Chmod(term1, 0o600) })
			case "terminal-write":
				testassert.NoErr(t, os.MkdirAll(globalTerms, 0o755))
				testassert.NoErr(t, os.Chmod(globalTerms, 0o555))
				t.Cleanup(func() { _ = os.Chmod(globalTerms, 0o755) })
			}

			ui := &fakeUI{
				t:            t,
				multiSelects: [][]string{{repo1, repo2}},
				selects:      []string{"clean", "copy", "skip", "skip"},
				inputs:       []string{"p-one", "p-two"},
			}
			var out, errOut bytes.Buffer
			res, err := Run(t.Context(), RunOptions{
				UI:      ui,
				ScanDir: parent,
				Out:     &out,
				Err:     &errOut,
				RunImport: func(_ context.Context, _ server.ImportOptions) (server.ImportOutcome, error) {
					return server.ImportOutcome{Result: api.ImportResult{Tasks: 1}}, nil
				},
				RunInit: func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
					return remote.InitOutcome{ProjectName: opts.ProjectName, ServerURL: "http://127.0.0.1:7878", Binding: "local"}, nil
				},
				MarkGuided: func(time.Time) error { return nil },
			})
			testassert.NoErr(t, err)
			testassert.Len(t, res.Imported, 2, "second project must still be processed")
			testassert.NoErr(t, res.Imported[1].Err)
			switch mode {
			case "config-read":
				testassert.Contains(t, errOut.String(), cfg1)
				testassert.Contains(t, errOut.String(), ".kander-config.json")
			case "terminal-read":
				testassert.Contains(t, errOut.String(), term1)
				testassert.Contains(t, errOut.String(), "~/.local/share/kander/terminals/")
			case "terminal-write":
				testassert.Contains(t, errOut.String(), filepath.Join(globalTerms, "custom.json"))
			}
			testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(repo1, "kanban", "todo", "20260101-demo-v1-task", "spec.md"))))
		})
	}
}
