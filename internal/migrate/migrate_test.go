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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type fakeUI struct {
	t            *testing.T
	selects      []string
	inputs       []string
	multiSelects [][]string
	notes        []struct{ title, body string }
	cancelOnNote int
	noteCount    int
}

func (u *fakeUI) Note(title, body string) error {
	u.noteCount++
	u.notes = append(u.notes, struct{ title, body string }{title: title, body: body})
	if u.cancelOnNote > 0 && u.noteCount == u.cancelOnNote {
		return install.ErrWizardCancelled
	}
	return nil
}

func (u *fakeUI) Select(title, body string, _ []install.WizardOption, value string) (string, error) {
	testassert.NotEq(u.t, len(u.selects), 0, "unexpected select prompt: %s (body=%s)", title, body)
	ans := u.selects[0]
	u.selects = u.selects[1:]
	if ans == "CANCEL" {
		return "", install.ErrWizardCancelled
	}
	if ans == "" {
		return value, nil
	}
	return ans, nil
}

func (u *fakeUI) MultiSelect(title, _ string, _ []install.WizardOption, defaults []string) ([]string, error) {
	if len(u.multiSelects) == 0 {
		return slices.Clone(defaults), nil
	}
	ans := u.multiSelects[0]
	u.multiSelects = u.multiSelects[1:]
	if len(ans) == 1 && ans[0] == "CANCEL" {
		return nil, install.ErrWizardCancelled
	}
	return ans, nil
}

func (u *fakeUI) Input(title, _, value string, validate func(string) error) (string, error) {
	testassert.NotEq(u.t, len(u.inputs), 0, "unexpected input prompt: %s", title)
	ans := u.inputs[0]
	u.inputs = u.inputs[1:]
	if ans == "CANCEL" {
		return "", install.ErrWizardCancelled
	}
	if ans == "" {
		ans = value
	}
	if validate != nil {
		testassert.NoErr(u.t, validate(ans), "input validation for %q with %q", title, ans)
	}
	return ans, nil
}

func isolateMigrateEnv(t *testing.T) (home, cfgPath, clientHome string) {
	t.Helper()
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	home = t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	cfgPath = filepath.Join(home, ".config", "kander", "config.json")
	clientHome = filepath.Join(home, ".local", "share", "kander", "client")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv(config.EnvConfig, cfgPath)
	t.Setenv(config.EnvClientHome, clientHome)
	installtest.IsolateAgentConfigEnv(t)
	return home, cfgPath, clientHome
}

func initGitRepoWithOrigin(t *testing.T, dir, originURL string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", dir},
		{"-C", dir, "config", "user.email", "test@example.com"},
		{"-C", dir, "config", "user.name", "Test User"},
	} {
		cmd := exec.Command("git", args...)
		out, err := cmd.CombinedOutput()
		testassert.NoErr(t, err, "git %v: %s", args, string(out))
	}
	if originURL != "" {
		cmd := exec.Command("git", "-C", dir, "remote", "add", "origin", originURL)
		out, err := cmd.CombinedOutput()
		testassert.NoErr(t, err, "git remote add: %s", string(out))
	}
}

func writeV1Board(t *testing.T, repoRoot string) string {
	t.Helper()
	boardDir := filepath.Join(repoRoot, "kanban")
	for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(boardDir, state), 0o755))
	}
	taskDir := filepath.Join(boardDir, "todo", "20260101-demo-v1-task")
	spec := strings.Join([]string{
		"# Demo v1 task",
		"",
		"- TYPE: Feature",
		"- SIZE: small",
		"- LANGUAGE: en",
		"- CREATED_AT: 2026-01-01 10:00",
		"- OWNER:",
		"- SESSION:",
		"- WINDOW:",
		"- STARTED_AT:",
		"- FINISHED_AT:",
		"- TASK_BRANCH:",
		"- RESULT:",
		"",
		"## GOAL",
		"",
		"Keep all task history.",
		"",
		"## EXPECTED_OUTCOME",
		"",
		"Imported cleanly into v2.",
		"",
		"## ACCEPTANCE_CRITERIA",
		"",
		"- [ ] Imported cleanly into v2.",
		"",
		"## OUT_OF_SCOPE",
		"",
		"None.",
		"",
		"## DISCUSSION",
		"",
		"- SELF_REVIEW: ok",
		"",
		"## IMPLEMENTATION",
		"",
		"## SUMMARY",
		"",
	}, "\n")
	testkit.WriteFile(t, filepath.Join(taskDir, "spec.md"), spec)
	return boardDir
}

func TestBuildAndFormatGuideLocales(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	for _, lang := range []string{"en", "cn", "ja"} {
		config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
		doc := BuildGuide()
		testassert.NotEq(t, doc.Title, "", "title for %s", lang)
		testassert.Len(t, doc.Sections, 3, "sections for %s", lang)
		for _, sec := range doc.Sections {
			testassert.NotEq(t, sec.Title, "", "section title for %s", lang)
			testassert.True(t, len(sec.Items) > 0, "section items for %s", lang)
		}
		rendered := FormatGuide(doc)
		testassert.Contains(t, rendered, doc.Title)
		testassert.Contains(t, rendered, "kander migrate")
		raw, err := json.Marshal(doc)
		testassert.NoErr(t, err)
		var decoded GuideDocument
		testassert.NoErr(t, json.Unmarshal(raw, &decoded))
		testassert.Eq(t, decoded.Title, doc.Title)
		testassert.Len(t, decoded.Sections, len(doc.Sections))
	}
}

func TestSanitizeProjectName(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"kander", "kander"},
		{"my_app-2", "my_app-2"},
		{"123app", "p-123app"},
		{"---foo  bar---", "foo-bar"},
		{"中文项目", "p"},
		{"", "p"},
		{strings.Repeat("a", 200), strings.Repeat("a", 128)},
	} {
		got := SanitizeProjectName(tc.in)
		testassert.Eq(t, got, tc.want, "input %q", tc.in)
		testassert.True(t, api.ValidProjectName(got), "valid project name for %q -> %q", tc.in, got)
	}
}

func TestInspectProjectDirAndScanParentDir(t *testing.T) {
	isolateMigrateEnv(t)
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}

	projA := filepath.Join(root, "alpha")
	initGitRepoWithOrigin(t, projA, "https://github.com/example/alpha.git")
	writeV1Board(t, projA)
	testkit.WriteFile(t, filepath.Join(projA, ".kander", "bin", "kander"), "legacy\n")
	testkit.WriteFile(t, filepath.Join(projA, ".kander", "share", "terminals", "custom.json"), `{"name":"custom"}`)

	projB := filepath.Join(root, "group", "beta")
	writeV1Board(t, projB)
	testkit.WriteFile(t, filepath.Join(projB, config.OverlayFilename), `{"project":{"name":"beta-bound"}}`)

	tooDeep := filepath.Join(root, "d1", "d2", "d3")
	writeV1Board(t, tooDeep)

	ignored := filepath.Join(root, "node_modules", "ignored-proj")
	writeV1Board(t, ignored)

	candA, ok, err := InspectProjectDir(t.Context(), projA)
	testassert.NoErr(t, err)
	testassert.True(t, ok, "alpha detected")
	testassert.Eq(t, candA.Root, projA)
	testassert.Eq(t, candA.SuggestedName, "alpha")
	testassert.True(t, candA.SafeOrigin)
	testassert.Eq(t, candA.RemoteURL, "https://github.com/example/alpha.git")
	testassert.False(t, candA.AlreadyBound)
	testassert.True(t, candA.HasLegacyInstall)
	testassert.Len(t, candA.LegacyTerminals, 1)

	candDirect, ok, err := InspectProjectDir(t.Context(), filepath.Join(projA, "kanban"))
	testassert.NoErr(t, err)
	testassert.True(t, ok, "direct kanban dir detected")
	testassert.Eq(t, candDirect.Root, projA)

	candidates, err := ScanParentDir(t.Context(), root)
	testassert.NoErr(t, err)
	testassert.Len(t, candidates, 2, "expected alpha and beta only, got %+v", candidates)
	testassert.Eq(t, candidates[0].Root, projA, "unbound candidate sorted first")
	testassert.Eq(t, candidates[1].Root, projB, "bound candidate sorted after unbound")
	testassert.True(t, candidates[1].AlreadyBound)
	testassert.Eq(t, candidates[1].BoundProject, "beta-bound")

	subInsideA := filepath.Join(projA, "packages")
	nestedProj := filepath.Join(subInsideA, "nested")
	writeV1Board(t, nestedProj)
	nestedCands, err := ScanParentDir(t.Context(), subInsideA)
	testassert.NoErr(t, err)
	testassert.Len(t, nestedCands, 1, "scanning subdir inside git repo must not climb to ancestor repo")
	testassert.Eq(t, nestedCands[0].Root, nestedProj)

	outerInnerWorkspace := filepath.Join(t.TempDir(), "ws")
	if resolved, rerr := filepath.EvalSymlinks(outerInnerWorkspace); rerr == nil {
		outerInnerWorkspace = resolved
	}
	outerProj := filepath.Join(outerInnerWorkspace, "outer")
	innerProj := filepath.Join(outerProj, "inner")
	writeV1Board(t, outerProj)
	writeV1Board(t, innerProj)
	nestedPair, err := ScanParentDir(t.Context(), outerInnerWorkspace)
	testassert.NoErr(t, err)
	testassert.Len(t, nestedPair, 2, "must list both depth-1 outer and depth-2 inner: %+v", nestedPair)
	testassert.Eq(t, nestedPair[0].Root, outerProj)
	testassert.Eq(t, nestedPair[1].Root, innerProj)

	if runtime.GOOS != "windows" {
		linkDir := filepath.Join(root, "linked-alpha")
		testassert.NoErr(t, os.Symlink(projA, linkDir))
		scanned, err := ScanParentDir(t.Context(), root)
		testassert.NoErr(t, err)
		testassert.Len(t, scanned, 2, "symlinked directory must be skipped during scan")
		_, _, err = InspectProjectDir(t.Context(), linkDir)
		testassert.Err(t, err, "symlinked target must be rejected")

		symGitProj := filepath.Join(t.TempDir(), "symgit")
		if resolved, rerr := filepath.EvalSymlinks(symGitProj); rerr == nil {
			symGitProj = resolved
		}
		writeV1Board(t, symGitProj)
		testassert.NoErr(t, os.Symlink(filepath.Join(projA, ".git"), filepath.Join(symGitProj, ".git")))
		candSym, ok, err := InspectProjectDir(t.Context(), symGitProj)
		testassert.NoErr(t, err)
		testassert.True(t, ok)
		testassert.False(t, candSym.SafeOrigin, "symlinked .git must not invoke git remote")
		testassert.False(t, candSym.HasLegacyInstall, "symlinked .git must not inspect legacy git metadata")
	}
}

func TestRunWizardEndToEnd(t *testing.T) {
	home, cfgPath, clientHome := isolateMigrateEnv(t)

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
	baseCfg.Language = "en"
	baseCfg.Launcher = "tmux"
	baseCfg.Server.URL = httpServer.URL
	baseRaw, err := json.Marshal(baseCfg)
	testassert.NoErr(t, err)
	v1Cfg := map[string]any{}
	testassert.NoErr(t, json.Unmarshal(baseRaw, &v1Cfg))
	v1Cfg["install_rules"] = true
	v1Cfg["kanban_agents"] = map[string]any{
		"large": "codex",
		"small": "claude",
	}
	v1Cfg["agents"] = map[string]any{
		"legacycustom": map[string]any{
			"schema_version":  1,
			"dialect":         "agy",
			"path":            filepath.Join(t.TempDir(), "bin", "agy"),
			"process_name":    "agy",
			"args":            map[string]any{"start": []string{"--x"}},
			"session":         map[string]any{"mode": "none"},
			"prompt_delivery": map[string]any{"mode": "argv"},
		},
	}
	rawCfg, err := json.MarshalIndent(v1Cfg, "", "  ")
	testassert.NoErr(t, err)
	testkit.WriteFile(t, cfgPath, string(rawCfg)+"\n")

	preSummary, err := config.InspectV1ConfigMigration()
	testassert.NoErr(t, err)
	testassert.True(t, preSummary.Exists)
	testassert.True(t, slices.Contains(preSummary.LegacyExecutionTiers, "kanban_agents.large"))
	testassert.True(t, slices.Contains(preSummary.RetiredKeys, "install_rules"))

	repo := filepath.Join(home, "works", "demo-v1")
	initGitRepoWithOrigin(t, repo, "https://github.com/example/demo-v1.git")
	boardDir := writeV1Board(t, repo)
	testkit.WriteFile(t, filepath.Join(repo, ".kander", "config.json"), `{"schema_version":1,"launcher":"tmux"}`)
	testkit.WriteFile(t, filepath.Join(repo, ".kander", "share", "terminals", "myterm.json"), `{"name":"myterm"}`)
	testkit.WriteFile(t, filepath.Join(repo, ".kander", "share", "terminals", "existing.json"), `{"name":"from-legacy"}`)
	globalTermDir := filepath.Join(home, ".local", "share", "kander", "terminals")
	testkit.WriteFile(t, filepath.Join(globalTermDir, "existing.json"), `{"name":"keep-global"}`)

	t.Chdir(repo)
	ui := &fakeUI{
		t: t,
		selects: []string{
			"clean",
			"cwd",
			"origin",
			"clean",
			"copy",
			"auto",
			"done",
		},
		inputs: []string{
			"demo-v1",
		},
	}

	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:               ui,
		PreRepairSummary: &preSummary,
		CWD:              repo,
		Out:              &out,
		Err:              &errOut,
	})
	testassert.NoErr(t, err)
	testassert.True(t, res.Completed)
	testassert.False(t, res.Cancelled)
	testassert.Len(t, res.Imported, 1, "out=%s err=%s", out.String(), errOut.String())
	testassert.NoErr(t, res.Imported[0].Err, "out=%s err=%s", out.String(), errOut.String())
	testassert.True(t, res.BoundCWD, "out=%s err=%s", out.String(), errOut.String())
	testassert.Eq(t, res.Imported[0].ProjectName, "demo-v1")
	testassert.Eq(t, res.Imported[0].Tasks, 1)
	testassert.Eq(t, res.Imported[0].Binding, "origin")
	testassert.True(t, res.Imported[0].PolicyWritten)

	testassert.Len(t, ui.notes, 2, "step 1 config note + step 3 guide note")
	testassert.Contains(t, ui.notes[0].body, "install_rules")
	testassert.Contains(t, ui.notes[0].body, "large")
	testassert.Contains(t, ui.notes[1].body, "kander migrate")

	migratedAgent := filepath.Join(home, ".local", "share", "kander", "agents", "legacycustom.json")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(migratedAgent)), "inline agent migrated to Schema v2 file")

	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(globalTermDir, "myterm.json"))), "new terminal copied")
	existingData, err := os.ReadFile(filepath.Join(globalTermDir, "existing.json"))
	testassert.NoErr(t, err)
	testassert.Eq(t, string(existingData), `{"name":"keep-global"}`, "existing global terminal must not be overwritten")

	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(boardDir, "todo", "20260101-demo-v1-task", "spec.md"))), "original v1 kanban must remain untouched")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(repo, config.OverlayFilename))), "project overlay written")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(repo, "AGENTS.md"))), "AGENTS.md written")

	testassert.Contains(t, out.String(), "git add")
	testassert.Contains(t, out.String(), "kander takeover")

	cli, err := client.New(httpServer.URL, "test-check")
	testassert.NoErr(t, err)
	projs, err := cli.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Len(t, projs.Projects, 1)
	testassert.Eq(t, projs.Projects[0].Name, "demo-v1")
	taskList, err := cli.Project(projs.Projects[0].ID).List(t.Context(), "todo")
	testassert.NoErr(t, err)
	testassert.Len(t, taskList.Tasks, 1)
	testassert.Eq(t, taskList.Tasks[0].TaskID, "20260101-demo-v1-task")

	rec, err := remote.ReadHostRecord(clientHome)
	testassert.NoErr(t, err)
	testassert.NotEq(t, rec.V1MigrationGuidedAt, "", "v1_migration_guided_at recorded")
}

func TestRunImportConflictRetryAndContinueOnFailure(t *testing.T) {
	home, _, _ := isolateMigrateEnv(t)
	parent := filepath.Join(home, "repos")
	repo1 := filepath.Join(parent, "app-one")
	repo2 := filepath.Join(parent, "app-two")
	writeV1Board(t, repo1)
	writeV1Board(t, repo2)

	var calls []server.ImportOptions
	fakeImport := func(_ context.Context, opts server.ImportOptions) (server.ImportOutcome, error) {
		calls = append(calls, opts)
		if opts.Project == "app-one" && !opts.SkipConflicts {
			return server.ImportOutcome{}, &api.Error{Code: api.CodeBoardRejected, Message: "duplicate card"}
		}
		if opts.Project == "app-two" {
			return server.ImportOutcome{}, errors.New("connection reset")
		}
		return server.ImportOutcome{
			Result: api.ImportResult{Tasks: 2},
		}, nil
	}
	fakeInit := func(_ context.Context, opts remote.InitOptions) (remote.InitOutcome, error) {
		return remote.InitOutcome{
			ProjectName: opts.ProjectName,
			ServerURL:   "http://127.0.0.1:7878",
			Binding:     "local",
		}, nil
	}

	ui := &fakeUI{
		t: t,
		multiSelects: [][]string{
			{repo1, repo2},
		},
		selects: []string{
			"skip",
			"retry",
			"skip",
		},
		inputs: []string{
			"app-one",
			"app-two",
		},
	}

	var out, errOut bytes.Buffer
	res, err := Run(t.Context(), RunOptions{
		UI:         ui,
		ScanDir:    parent,
		Out:        &out,
		Err:        &errOut,
		RunImport:  fakeImport,
		RunInit:    fakeInit,
		MarkGuided: func(time.Time) error { return nil },
	})
	testassert.NoErr(t, err)
	testassert.True(t, res.Completed)
	testassert.Len(t, res.Imported, 2)
	testassert.NoErr(t, res.Imported[0].Err)
	testassert.Err(t, res.Imported[1].Err)
	testassert.True(t, res.HasFailure())
	testassert.Len(t, calls, 3)
	testassert.False(t, calls[0].SkipConflicts)
	testassert.True(t, calls[1].SkipConflicts)
	testassert.Contains(t, errOut.String(), "kander server import --project app-two")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(repo2, "kanban", "todo", "20260101-demo-v1-task", "spec.md"))), "failed import must not delete kanban")
}

func TestRunCancelBehavior(t *testing.T) {
	isolateMigrateEnv(t)
	for _, firstRun := range []bool{true, false} {
		marked := false
		ui := &fakeUI{t: t, cancelOnNote: 1}
		var out, errOut bytes.Buffer
		res, err := Run(t.Context(), RunOptions{
			UI:       ui,
			FirstRun: firstRun,
			Out:      &out,
			Err:      &errOut,
			MarkGuided: func(time.Time) error {
				marked = true
				return nil
			},
		})
		testassert.NoErr(t, err)
		testassert.True(t, res.Cancelled)
		testassert.False(t, res.Completed)
		testassert.Eq(t, marked, firstRun, "firstRun=%v markGuided", firstRun)
		testassert.Contains(t, errOut.String(), "kander migrate")
	}
}

func TestRunExplicitInvalidFromAndScanReturnError(t *testing.T) {
	isolateMigrateEnv(t)
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	marked := false
	_, err := Run(t.Context(), RunOptions{
		UI:         &fakeUI{t: t},
		FromDir:    missing,
		Out:        io.Discard,
		Err:        io.Discard,
		MarkGuided: func(time.Time) error { marked = true; return nil },
	})
	testassert.Err(t, err)
	testassert.False(t, marked)

	_, err = Run(t.Context(), RunOptions{
		UI:         &fakeUI{t: t},
		ScanDir:    missing,
		Out:        io.Discard,
		Err:        io.Discard,
		MarkGuided: func(time.Time) error { marked = true; return nil },
	})
	testassert.Err(t, err)
	testassert.False(t, marked)
}

func TestMigrateCommandCLI(t *testing.T) {
	isolateMigrateEnv(t)

	code, stdout, _ := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--guide")
	})
	testassert.Eq(t, code, 0)
	testassert.Contains(t, stdout, "Kander v1 -> v2 Usage Guide")
	testassert.Contains(t, stdout, "kander migrate")

	code, stdout, _ = commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--guide", "--json")
	})
	testassert.Eq(t, code, 0)
	var doc GuideDocument
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &doc))
	testassert.NotEq(t, doc.Title, "")
	testassert.Len(t, doc.Sections, 3)

	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--json")
	})
	testassert.Eq(t, code, 2)
	testassert.Eq(t, stdout, "")
	var errEnvelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stderr), &errEnvelope))
	testassert.Eq(t, errEnvelope.Error.Code, "interactive_required")

	for _, args := range [][]string{
		{"--guide", "--scan", "/tmp"},
		{"--guide", "--from", "/tmp"},
		{"--scan", "/tmp", "--from", "/tmp"},
		{"--scan", ""},
		{"--from", ""},
		{"unexpected-arg"},
	} {
		code, _, _ = commandtest.Capture(func() int {
			return commandtest.Run(NewCommand(), args...)
		})
		testassert.Eq(t, code, 2, "args %v", args)
	}
}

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
