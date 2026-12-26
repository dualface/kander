package migrate

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type recordingUI struct {
	fakeUI
	selectPrompts  []struct{ title, body string }
	multiOptValues [][]string
}

func (u *recordingUI) Select(title, body string, options []install.WizardOption, value string) (string, error) {
	u.selectPrompts = append(u.selectPrompts, struct{ title, body string }{title: title, body: body})
	return u.fakeUI.Select(title, body, options, value)
}

func (u *recordingUI) MultiSelect(title, body string, options []install.WizardOption, defaults []string) ([]string, error) {
	vals := make([]string, 0, len(options))
	for _, opt := range options {
		vals = append(vals, opt.Value)
	}
	u.multiOptValues = append(u.multiOptValues, vals)
	return u.fakeUI.MultiSelect(title, body, options, defaults)
}

func writeSingleFileV1Card(t *testing.T, boardDir, state, taskID, goal string) {
	t.Helper()
	for _, s := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(boardDir, s), 0o755))
	}
	owner := ""
	started := ""
	if state == "working" || state == "review" {
		owner = "claude"
		started = "2026-01-01 10:05"
	}
	spec := strings.Join([]string{
		"# " + taskID,
		"",
		"- TYPE: Feature",
		"- SIZE: small",
		"- LANGUAGE: en",
		"- CREATED_AT: 2026-01-01 10:00",
		"- OWNER: " + owner,
		"- SESSION:",
		"- WINDOW:",
		"- STARTED_AT: " + started,
		"- FINISHED_AT:",
		"- TASK_BRANCH:",
		"- RESULT:",
		"",
		"## GOAL",
		"",
		goal,
		"",
		"## EXPECTED_OUTCOME",
		"",
		"Imported cleanly into v2.",
		"",
		"## ACCEPTANCE_CRITERIA",
		"",
		"- [ ] Imported into v2",
		"",
		"## OUT_OF_SCOPE",
		"",
		"None",
		"",
		"## DISCUSSION",
		"",
		"None",
		"",
		"## IMPLEMENTATION",
		"",
		"None",
		"",
		"## SUMMARY",
		"",
		"",
	}, "\n")
	testkit.WriteFile(t, filepath.Join(boardDir, state, taskID+".md"), spec)
}

func startMigrateTestServer(t *testing.T, home, cfgPath string) (*httptest.Server, *client.Client) {
	t.Helper()
	serverDataDir := filepath.Join(home, ".local", "share", "kander-server")
	store, err := server.Open(server.Options{
		DataDir: serverDataDir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)

	baseCfg := config.DefaultConfig()
	baseCfg.WelcomeComplete = true
	baseCfg.Server.URL = httpServer.URL
	rawCfg, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	cli, err := client.New(httpServer.URL, "migrate-test-client")
	testassert.NoErr(t, err)
	return httpServer, cli
}

func TestScanWorkspaceWithStateNamedSubdirsFindsChildProjectOnly(t *testing.T) {
	stateDirs := []string{"backlog", "todo", "working", "review", "done", "archived", "trash"}
	for _, stateDir := range stateDirs {
		t.Run(stateDir, func(t *testing.T) {
			isolateMigrateEnv(t)
			ws := filepath.Join(t.TempDir(), "ws")
			testassert.NoErr(t, os.MkdirAll(filepath.Join(ws, stateDir), 0o755))
			demo := filepath.Join(ws, "demo")
			writeV1Board(t, demo)
			if resolved, err := filepath.EvalSymlinks(ws); err == nil {
				ws = resolved
				demo = filepath.Join(ws, "demo")
			}

			cands, issues, err := ScanParentDirWithIssues(t.Context(), ws)
			testassert.NoErr(t, err)
			testassert.Len(t, issues, 0)
			testassert.Len(t, cands, 1, "expected only %s, got %+v", demo, cands)
			testassert.Eq(t, cands[0].Root, demo)

			ui := &recordingUI{
				fakeUI: fakeUI{
					t:            t,
					multiSelects: [][]string{{}},
				},
			}
			_, err = Run(t.Context(), RunOptions{
				UI:         ui,
				ScanDir:    ws,
				CWD:        ws,
				Out:        io.Discard,
				Err:        io.Discard,
				MarkGuided: func(time.Time) error { return nil },
			})
			testassert.NoErr(t, err)
			testassert.Len(t, ui.multiOptValues, 1)
			testassert.True(t, slices.Equal(ui.multiOptValues[0], []string{demo}), "expected only [%s], got %v", demo, ui.multiOptValues[0])
		})
	}
}

func TestScanDirectKanbanDirAndFromDirectBoardDir(t *testing.T) {
	isolateMigrateEnv(t)
	ws := filepath.Join(t.TempDir(), "ws")
	demo := filepath.Join(ws, "demo")
	writeV1Board(t, demo)
	if resolved, err := filepath.EvalSymlinks(ws); err == nil {
		ws = resolved
		demo = filepath.Join(ws, "demo")
	}
	kanbanDir := filepath.Join(demo, "kanban")

	cands, err := ScanParentDir(t.Context(), kanbanDir)
	testassert.NoErr(t, err)
	testassert.Len(t, cands, 1)
	testassert.Eq(t, cands[0].Root, demo)
	testassert.Eq(t, cands[0].BoardDir, kanbanDir)

	directCustomBoard := filepath.Join(ws, "custom-board-dir")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(directCustomBoard, "todo"), 0o755))
	candFrom, ok, err := InspectExplicitProjectDir(t.Context(), directCustomBoard)
	testassert.NoErr(t, err)
	testassert.True(t, ok, "--from must still accept a direct v1 board directory")
	testassert.Eq(t, candFrom.BoardDir, directCustomBoard)
	testassert.Eq(t, candFrom.Root, ws)

	candFromKanban, ok, err := InspectExplicitProjectDir(t.Context(), kanbanDir)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	testassert.Eq(t, candFromKanban.BoardDir, kanbanDir)
	testassert.Eq(t, candFromKanban.Root, demo)
}

func TestActiveCardsBlockLocalBindingAcrossStatesAndForms(t *testing.T) {
	cases := []struct {
		name       string
		state      string
		singleFile bool
	}{
		{name: "working_dir", state: "working", singleFile: false},
		{name: "working_file", state: "working", singleFile: true},
		{name: "review_dir", state: "review", singleFile: false},
		{name: "review_file", state: "review", singleFile: true},
	}

	for _, tc := range cases {
		t.Run("safe_origin_skip_"+tc.name, func(t *testing.T) {
			home, cfgPath, _ := isolateMigrateEnv(t)
			_, cli := startMigrateTestServer(t, home, cfgPath)

			repo := filepath.Join(home, "works", "proj-"+tc.name)
			initGitRepoWithOrigin(t, repo, "https://github.com/example/proj.git")
			boardDir := filepath.Join(repo, "kanban")
			if tc.singleFile {
				writeSingleFileV1Card(t, boardDir, tc.state, "20261224-active-task", "Active single-file card.")
			} else {
				writeV1Card(t, boardDir, tc.state, "20261224-active-task", "Active directory card.")
			}

			ui := &recordingUI{
				fakeUI: fakeUI{
					t:       t,
					inputs:  []string{"proj"},
					selects: []string{"local", "skip"},
				},
			}
			var outBuf, errBuf bytes.Buffer
			res, err := Run(t.Context(), RunOptions{
				UI:         ui,
				FromDir:    repo,
				CWD:        repo,
				Out:        &outBuf,
				Err:        &errBuf,
				MarkGuided: func(time.Time) error { return nil },
			})
			testassert.NoErr(t, err)
			testassert.Len(t, res.Imported, 1)
			testassert.True(t, res.Imported[0].Skipped, "expected project to be skipped")
			testassert.Len(t, ui.selectPrompts, 2, "expected binding mode prompt + active-card conflict prompt")
			testassert.Contains(t, ui.selectPrompts[1].title, "working/")
			testassert.Contains(t, ui.selectPrompts[1].title, "review/")
			testassert.Contains(t, ui.selectPrompts[1].body, "working/")
			testassert.Contains(t, ui.selectPrompts[1].body, "review/")

			projs, err := cli.Projects(t.Context())
			testassert.NoErr(t, err)
			testassert.Len(t, projs.Projects, 0, "server must not create project when skipped")
		})

		t.Run("unsafe_origin_skip_"+tc.name, func(t *testing.T) {
			home, cfgPath, _ := isolateMigrateEnv(t)
			_, cli := startMigrateTestServer(t, home, cfgPath)

			repo := filepath.Join(home, "works", "unsafe-"+tc.name)
			initGitRepoWithOrigin(t, repo, "https://user:secret@github.com/example/unsafe.git")
			boardDir := filepath.Join(repo, "kanban")
			if tc.singleFile {
				writeSingleFileV1Card(t, boardDir, tc.state, "20261224-active-task", "Active single-file card.")
			} else {
				writeV1Card(t, boardDir, tc.state, "20261224-active-task", "Active directory card.")
			}

			ui := &recordingUI{
				fakeUI: fakeUI{
					t:      t,
					inputs: []string{"unsafeproj"},
				},
			}
			var outBuf, errBuf bytes.Buffer
			res, err := Run(t.Context(), RunOptions{
				UI:         ui,
				FromDir:    repo,
				CWD:        repo,
				Out:        &outBuf,
				Err:        &errBuf,
				MarkGuided: func(time.Time) error { return nil },
			})
			testassert.NoErr(t, err)
			testassert.Len(t, res.Imported, 1)
			testassert.True(t, res.Imported[0].Skipped, "expected project with unsafe origin and active card to be skipped")
			testassert.Contains(t, errBuf.String(), "working/")
			testassert.Contains(t, errBuf.String(), "review/")

			projs, err := cli.Projects(t.Context())
			testassert.NoErr(t, err)
			testassert.Len(t, projs.Projects, 0, "server must not create project when skipped")
		})
	}
}

func TestMigrateUsernameOriginWithActiveCardDoesNotSkip(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	_, cli := startMigrateTestServer(t, home, cfgPath)

	const secretUser = "ghp_exampletoken"
	repo := filepath.Join(home, "works", "username-origin")
	initGitRepoWithOrigin(t, repo, "https://"+secretUser+"@github.com/example/demo.git")
	boardDir := filepath.Join(repo, "kanban")
	writeV1Card(t, boardDir, "working", "20261225-active-card-task", "Active directory card.")

	cand, found, err := InspectExplicitProjectDir(t.Context(), repo)
	testassert.NoErr(t, err)
	testassert.True(t, found)
	testassert.True(t, cand.SafeOrigin)
	testassert.False(t, cand.UnsafeOrigin)
	testassert.Eq(t, cand.RemoteURL, "https://github.com/example/demo.git")

	ui := &recordingUI{
		fakeUI: fakeUI{
			t:       t,
			inputs:  []string{"userdemo"},
			selects: []string{"origin", "skip"},
		},
	}
	var outBuf, errBuf bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		FromDir:    repo,
		CWD:        repo,
		Out:        &outBuf,
		Err:        &errBuf,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 1)
	testassert.False(t, res.Imported[0].Skipped, "username origin with active card should not be skipped: out=%s err=%s", outBuf.String(), errBuf.String())
	testassert.Eq(t, res.Imported[0].Err, nil)
	testassert.NotContains(t, outBuf.String()+errBuf.String(), secretUser)

	proj, err := cli.ProjectByName(t.Context(), "userdemo")
	testassert.NoErr(t, err)
	testassert.Eq(t, proj.Remote, "https://github.com/example/demo.git")
}

func TestHasV1ActiveCardsIgnoresNonTaskEntries(t *testing.T) {
	boardDir := filepath.Join(t.TempDir(), "kanban")
	for _, s := range []string{"working", "review"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(boardDir, s), 0o755))
		testkit.WriteFile(t, filepath.Join(boardDir, s, "README.md"), "# notes\n")
		testkit.WriteFile(t, filepath.Join(boardDir, s, "not-a-task", "spec.md"), "# ignored\n")
	}
	testassert.False(t, hasV1ActiveCards(boardDir), "non-task entries must not be treated as active cards")
}

func TestActiveCardConflictMessagesCoverWorkingAndReviewInAllLocales(t *testing.T) {
	isolateMigrateEnv(t)
	for _, lang := range []string{"en", "cn", "ja"} {
		config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
		title := config.Text("migrate.local_working_conflict_title", "demo")
		body := config.Text("migrate.local_working_conflict_body", "https://github.com/example/demo.git")
		unsafe := config.Text("migrate.unsafe_origin_working_blocked", "demo", "/tmp/demo")
		for _, text := range []string{title, body, unsafe} {
			testassert.Contains(t, text, "working/", "lang=%s text=%q", lang, text)
			testassert.Contains(t, text, "review/", "lang=%s text=%q", lang, text)
		}
	}
}

func TestUnreadableLegacyTerminalsDirReportsAndContinues(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permission test")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores chmod 000 directory read restrictions")
	}

	home, cfgPath, _ := isolateMigrateEnv(t)
	_, cli := startMigrateTestServer(t, home, cfgPath)

	ws := filepath.Join(home, "works")
	alpha := filepath.Join(ws, "alpha")
	beta := filepath.Join(ws, "beta")
	initGitRepoWithOrigin(t, alpha, "https://github.com/example/alpha.git")
	initGitRepoWithOrigin(t, beta, "https://github.com/example/beta.git")
	writeV1Card(t, filepath.Join(alpha, "kanban"), "todo", "20261224-alpha-task", "Alpha task.")
	writeV1Card(t, filepath.Join(beta, "kanban"), "todo", "20261224-beta-task", "Beta task.")

	terminalsDir := filepath.Join(alpha, ".kander", "share", "terminals")
	testassert.NoErr(t, os.MkdirAll(terminalsDir, 0o755))
	testassert.NoErr(t, os.Chmod(terminalsDir, 0o000))
	t.Cleanup(func() { _ = os.Chmod(terminalsDir, 0o755) })

	ui := &recordingUI{
		fakeUI: fakeUI{
			t:            t,
			multiSelects: [][]string{{alpha, beta}},
			inputs:       []string{"alpha", "beta"},
			selects:      []string{"origin", "skip", "origin", "skip"},
		},
	}
	var outBuf, errBuf bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		ScanDir:    ws,
		CWD:        ws,
		Out:        &outBuf,
		Err:        &errBuf,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 2)
	testassert.NoErr(t, res.Imported[0].Err)
	testassert.False(t, res.Imported[0].Skipped)
	testassert.NoErr(t, res.Imported[1].Err)
	testassert.False(t, res.Imported[1].Skipped)

	errText := errBuf.String()
	testassert.Contains(t, errText, terminalsDir)
	testassert.Contains(t, errText, "permission denied")
	testassert.Contains(t, errText, "kander migrate --from "+shellQuote(alpha))

	projs, err := cli.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projs.Projects, 2, "both alpha and beta must be imported")
}

func TestMissingLegacyTerminalsDirProducesNoExtraOutput(t *testing.T) {
	home, cfgPath, _ := isolateMigrateEnv(t)
	startMigrateTestServer(t, home, cfgPath)

	repo := filepath.Join(home, "works", "clean-proj")
	initGitRepoWithOrigin(t, repo, "https://github.com/example/clean-proj.git")
	writeV1Card(t, filepath.Join(repo, "kanban"), "todo", "20261224-clean-task", "Clean task.")

	ui := &recordingUI{
		fakeUI: fakeUI{
			t:       t,
			inputs:  []string{"clean-proj"},
			selects: []string{"origin", "skip"},
		},
	}
	var outBuf, errBuf bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		FromDir:    repo,
		CWD:        repo,
		Out:        &outBuf,
		Err:        &errBuf,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 1)
	testassert.NoErr(t, res.Imported[0].Err)
	testassert.Eq(t, strings.TrimSpace(res.Imported[0].ProjectName), "clean-proj")
	testassert.False(t, strings.Contains(errBuf.String(), "terminals"), "no terminals error output expected: %s", errBuf.String())
	testassert.False(t, strings.Contains(outBuf.String(), "terminals"), "no terminals output expected: %s", outBuf.String())
}

func TestScanDirectKanbanDirCaseVariant(t *testing.T) {
	isolateMigrateEnv(t)
	ws := filepath.Join(t.TempDir(), "ws")
	demo := filepath.Join(ws, "demo")
	writeV1Board(t, demo)
	if resolved, err := filepath.EvalSymlinks(ws); err == nil {
		ws = resolved
		demo = filepath.Join(ws, "demo")
	}
	lowerKanban := filepath.Join(demo, "kanban")
	upperKanban := filepath.Join(demo, "KANBAN")
	lowerInfo, err := os.Lstat(lowerKanban)
	testassert.NoErr(t, err)
	if upperInfo, uerr := os.Lstat(upperKanban); uerr == nil && os.SameFile(lowerInfo, upperInfo) {
		cands, err := ScanParentDir(t.Context(), upperKanban)
		testassert.NoErr(t, err)
		testassert.Len(t, cands, 1)
		testassert.Eq(t, cands[0].Root, demo)
		return
	}
	other := filepath.Join(ws, "other")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(other, "KANBAN", "todo"), 0o755))
	testassert.False(t, isKanbanDirName(filepath.Join(other, "KANBAN")))
}

func TestUnreadableLegacyTerminalsShareDirReportsAndContinues(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permission test")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores chmod 0600 directory traversal restrictions")
	}

	home, cfgPath, _ := isolateMigrateEnv(t)
	_, cli := startMigrateTestServer(t, home, cfgPath)

	ws := filepath.Join(home, "works")
	alpha := filepath.Join(ws, "alpha")
	beta := filepath.Join(ws, "beta")
	initGitRepoWithOrigin(t, alpha, "https://github.com/example/alpha.git")
	initGitRepoWithOrigin(t, beta, "https://github.com/example/beta.git")
	writeV1Card(t, filepath.Join(alpha, "kanban"), "todo", "20261224-alpha-task", "Alpha task.")
	writeV1Card(t, filepath.Join(beta, "kanban"), "todo", "20261224-beta-task", "Beta task.")

	shareDir := filepath.Join(alpha, ".kander", "share")
	terminalsDir := filepath.Join(shareDir, "terminals")
	testassert.NoErr(t, os.MkdirAll(terminalsDir, 0o755))
	testassert.NoErr(t, os.Chmod(shareDir, 0o600))
	t.Cleanup(func() { _ = os.Chmod(shareDir, 0o755) })

	ui := &recordingUI{
		fakeUI: fakeUI{
			t:            t,
			multiSelects: [][]string{{alpha, beta}},
			inputs:       []string{"alpha", "beta"},
			selects:      []string{"origin", "skip", "origin", "skip"},
		},
	}
	var outBuf, errBuf bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		ScanDir:    ws,
		CWD:        ws,
		Out:        &outBuf,
		Err:        &errBuf,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 2)
	testassert.NoErr(t, res.Imported[0].Err)
	testassert.NoErr(t, res.Imported[1].Err)

	errText := errBuf.String()
	testassert.Contains(t, errText, terminalsDir)
	testassert.Contains(t, errText, "permission denied")
	testassert.Contains(t, errText, "kander migrate --from "+shellQuote(alpha))
	testassert.False(t, strings.Contains(errText, filepath.Join(beta, ".kander")))

	projs, err := cli.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projs.Projects, 2)
}

func TestUnreadableLegacyTerminalsCustomBoardRetryUsesBoardPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permission test")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores chmod 000 directory read restrictions")
	}

	home, cfgPath, _ := isolateMigrateEnv(t)
	startMigrateTestServer(t, home, cfgPath)

	demo := filepath.Join(home, "works", "demo")
	initGitRepoWithOrigin(t, demo, "https://github.com/example/demo.git")
	customBoard := filepath.Join(demo, "custom-board")
	writeV1Card(t, customBoard, "todo", "20261224-custom-task", "Custom board task.")

	terminalsDir := filepath.Join(demo, ".kander", "share", "terminals")
	testkit.WriteFile(t, filepath.Join(terminalsDir, "myterm.json"), `{"name":"myterm"}`)
	testassert.NoErr(t, os.Chmod(terminalsDir, 0o000))
	t.Cleanup(func() { _ = os.Chmod(terminalsDir, 0o755) })

	ui := &recordingUI{
		fakeUI: fakeUI{
			t:       t,
			inputs:  []string{"demo"},
			selects: []string{"origin", "skip"},
		},
	}
	var outBuf, errBuf bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		FromDir:    customBoard,
		CWD:        demo,
		Out:        &outBuf,
		Err:        &errBuf,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.Len(t, res.Imported, 1)
	testassert.NoErr(t, res.Imported[0].Err)
	testassert.Contains(t, errBuf.String(), "kander migrate --from "+shellQuote(customBoard))

	testassert.NoErr(t, os.Chmod(terminalsDir, 0o755))
	candRetry, ok, err := InspectExplicitProjectDir(t.Context(), customBoard)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	testassert.Eq(t, candRetry.BoardDir, customBoard)
	testassert.NoErr(t, candRetry.LegacyTerminalsErr)
	testassert.Len(t, candRetry.LegacyTerminals, 1)
}

func TestCandidateFromArgRespectsFilesystemCaseSensitivity(t *testing.T) {
	demo := filepath.Join(t.TempDir(), "demo")
	upperBoard := filepath.Join(demo, "KANBAN")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(upperBoard, "todo"), 0o755))
	lowerBoard := filepath.Join(demo, "kanban")

	cand := Candidate{Root: demo, BoardDir: upperBoard}
	upperInfo, err := os.Lstat(upperBoard)
	testassert.NoErr(t, err)
	if lowerInfo, lerr := os.Lstat(lowerBoard); lerr == nil && os.SameFile(upperInfo, lowerInfo) {
		testassert.Eq(t, candidateFromArg(cand), demo)
	} else {
		testassert.Eq(t, candidateFromArg(cand), upperBoard)
	}
	testassert.Eq(t, candidateFromArg(Candidate{Root: demo, BoardDir: lowerBoard}), demo)
}
