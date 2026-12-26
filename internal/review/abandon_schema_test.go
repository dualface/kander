package review

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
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
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

// abandon is an evidence command of server mode only, and its schema needs no
// server binding.
func TestAbandonSchemaNeedsNoServerAndSpeaksEveryLanguage(t *testing.T) {
	testassert.False(t, !remoteDispositionCommands["abandon"] || !schemaCommand("abandon"), "abandon is not an evidence command with a schema")
	registered := false
	for _, sub := range NewCommand().Commands() {
		registered = registered || sub.Name() == "abandon"
	}
	testassert.True(t, registered, "kander review has no abandon subcommand")
	dir := t.TempDir()
	setupLang(t, filepath.Join(dir, "config.json"))
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Setenv(config.EnvLang, lang)
		config.BindEffectiveLanguage()
		out := schemaOutput(t, "abandon")
		testassert.True(t, strings.HasPrefix(out, "command: abandon\n"), "%s: %q", lang, out)
		for _, field := range []string{"run_id", "decision", "reason"} {
			description := config.Text(schemaTextID("abandon", field))
			testassert.False(t, !strings.Contains(out, "field: "+field+"\nrequired: yes\n") || !strings.Contains(out, description) || strings.HasPrefix(description, "review.schema."), "%s: %s undocumented:\n%s", lang, field, out)
		}
	}
}

func TestReviewExecutableUsesRegistryAndEnvOverride(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	exe, err := os.Executable()
	testassert.NoErr(t, err)
	for _, agent := range config.ReviewAgentNames() {
		key := strings.ToUpper(agent) + "_REVIEW_BIN"
		t.Setenv(key, "")
		settings, err := agentSettingsFor(agent, "PMQA", "large")
		testassert.NoErr(t, err)
		testassert.Eq(t, settings.executable, config.AgentExecutableName(agent), settings.executable)
		t.Setenv(key, "review-only-wrapper")
		settings, err = agentSettingsFor(agent, "PMQA", "large")
		testassert.False(t, err != nil || settings.executable != "review-only-wrapper", "%+v %v", settings, err)
	}
	testassert.Err(t, testassert.ErrOf(agentSettingsFor("custom", "PMQA", "large")), "custom reviewer accepted")
	dir := t.TempDir()
	helperDef := testkit.MarshalJSON(t, map[string]any{"schema_version": 2, "name": "helper", "path": exe, "args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--review"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": config.ReviewCWDRuntime, "output_name": "out.txt", "last_message_report": true, "output": map[string]any{"source": "file", "parse": "raw"}}})
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "helper.json"), helperDef, 0o600))
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: dir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
	settings, err := agentSettingsFor("helper", "PMQA", "large")
	testassert.False(t, err != nil || settings.executable != exe, "custom path fallback %+v %v", settings, err)
	testassert.True(t, config.ReviewLastMessageReport("helper"), "ReviewLastMessageReport(helper) = false, want true")
}

func TestEvidenceOversizedPromptSuggestsShorterContext(t *testing.T) {
	root := t.TempDir()
	setupLang(t, filepath.Join(root, "config.json"))
	size := artifactRequestLimit / 4 * 3
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "prompt.txt"), make([]byte, size), 0o600))
	// An accidental upload would try to use the uninitialized session.
	archive := archiveExecution{store: &remoteReviewStore{}}
	err := archive.snapshotRuntime(root, "")
	var gate *gateError
	testassert.False(t, !errors.As(err, &gate) || gate.code != 2, "prompt limit did not fail as a gate error: %v", err)
	message := gate.Error()
	for _, want := range []string{"prompt.txt", "Shorten supplemental review context", "new run ID"} {
		testassert.CheckContains(t, message, want, "prompt limit message does not include")
	}
	testassert.CheckNotContains(t, message, ".gitattributes", "prompt limit message gives unrelated evidence guidance")
	// review-contract.md is the other non-evidence artifact. Its advice also
	// permits shortening custom instructions rather than changing Git config.
	contract := config.Text("review.artifact_request_too_large", config.ReviewContractFilename, size, artifactRequestLimit+1, artifactRequestLimit, "")
	testassert.CheckFalse(t, !strings.Contains(contract, "custom review instructions") || strings.Contains(contract, ".gitattributes"), "wrong contract limit guidance: %s", contract)
}

func TestReviewScaleMissingSizeFallsBackToLarge(t *testing.T) {
	spec := filepath.Join(t.TempDir(), "spec.md")
	testassert.NoErr(t, os.WriteFile(spec, []byte("# No size line\n\n- TYPE: Chore\n"), 0o600))
	testassert.Eq(t, reviewScaleFromTask(spec), "large", "reviewScaleFromTask(missing SIZE)")
}

func TestRemoteReviewStoreSnapshotMissingSizeIsLarge(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	const name = "rev-size"
	id := api.ProjectID(name)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
		case "/api/v1/projects/" + id + "/tasks/20261208-nosize-task":
			_ = json.NewEncoder(w).Encode(api.Task{
				TaskID:   "20261208-nosize-task",
				State:    "working",
				Revision: 1,
				Text:     "# No size\n\n- TYPE: Chore\n",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Server.URL, cfg.Project.Name = hs.URL, name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	session, err := remote.Open(context.Background(), cfg, "")
	testassert.NoErr(t, err)
	store := &remoteReviewStore{session: session}
	snap, err := store.Snapshot("20261208-nosize-task")
	testassert.NoErr(t, err)
	testassert.Eq(t, snap.Entry.Kind, "large", "Snapshot Kind for missing SIZE")
}

// The Code Mode switch belongs to Claude executor launches only: a Claude
// review with the switch on gets no CLAUDE_CODE_EXPERIMENTAL_CODE_MODE from
// Kander.
func TestClaudeReviewIgnoresTheCodeModeSwitch(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	defaults := config.DefaultConfig()
	config.SetExecutorCodeMode(defaults, true)
	testassert.NoErr(t, testassert.ErrOf(config.Save(defaults)))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	t.Setenv("CLAUDE_CODE_EXPERIMENTAL_CODE_MODE", "")
	testassert.NoErr(t, os.Unsetenv("CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"))
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	testassert.True(t, config.ExecutorCodeMode(cfg), "the switch did not load as on")
	settings, err := agentSettingsFor("claude", "PMQA", "large")
	testassert.NoErr(t, err)
	ctx := reviewContext{
		agent: "claude", settings: settings, root: "/work",
		program:     process.AgentProgram{Path: "/bin/reviewer"},
		instruction: mustInstruction(t, "Perform the PMQA review.", "/rt/prompt.txt"),
	}
	inv, _, err := reviewerArguments(ctx, "/rt", "/rt/out", "/rt/prompt.txt")
	testassert.NoErr(t, err)
	value, ok := inv.Env["CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"]
	testassert.False(t, ok, "review environment carries CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=%q", value)
}

// Legacy inline review sections in config.json are ignored as unknown fields
// while built-in review definitions remain usable from the agent registry.
func TestReviewOverlayIgnoresRemovedInlineReviewSection(t *testing.T) {
	writeUserConfig(t, map[string]any{
		"agy":   map[string]any{"review": map[string]any{"git_inspection": true}},
		"codex": map[string]any{"review": map[string]any{"git_inspection": false}},
	})
	cfg, err := config.Effective(nil)
	testassert.NoErr(t, err)
	var ignored []string
	for _, item := range cfg.Ignored {
		ignored = append(ignored, item.PathString())
	}
	slices.Sort(ignored)
	want := []string{"agents.agy.review", "agents.codex.review"}
	testassert.True(t, slices.Equal(ignored, want), "ignored keys = %v, want %v", ignored, want)
	for _, agent := range []string{"agy", "codex"} {
		testassert.CheckTrue(t, config.HasReviewTemplate(agent), "%s has no usable review definition", agent)
	}
}

func TestReviewContractGitInstructions(t *testing.T) {
	isolateBuiltinConfig(t)
	ctx := promptContractContext("codex")
	for _, reviewed := range []string{"", baselineReviewed} {
		ctx.reviewed = reviewed
		contract := mustBuildContract(t, ctx)
		for _, want := range []string{
			"git ls-tree -r --name-only <commit>",
			"It does not contain diffs",
			"worktree named in the bootstrap",
			"git -C \"<worktree>\"",
			"first review inspect `<base>..<commit>`",
			"fix range `<reviewed>..<commit>`",
			"Always pass `--no-ext-diff --no-textconv` to `git diff`, `git log`, and `git show`",
			"--stat <range>` or use `--numstat`",
			"git cat-file -s <commit>:<path>",
			"':(exclude)<path>'",
			"inspect only relevant hunks or truncate long lines",
			"Run only Git commands that do not write",
			"dubious ownership",
			"git -c safe.directory=\"<worktree>\"",
			"If Git remains unavailable, say so in the report and mark any conclusion that depends on the diff Unverifiable",
		} {
			testassert.CheckContains(t, contract, want, "reviewed=%q: contract lacks %q", reviewed, want)
		}
		for _, removed := range []string{"COMMIT TREE", "OMITTED DIFFS", "the patch as navigation"} {
			testassert.CheckNotContains(t, contract, removed, "reviewed=%q: contract still contains %q", reviewed, removed)
		}
	}
}

func TestPreviouslyInstalledReviewContractRendersWithoutOmissionSection(t *testing.T) {
	isolateBuiltinConfig(t)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	paths, err := config.CurrentInstallPaths()
	testassert.NoErr(t, err)
	filename := config.ReviewContractFilename
	dir := filepath.Join(paths.RulesDir, reviewTemplatesDir)
	testassert.NoErr(t, os.MkdirAll(dir, 0o700))
	old := readFile(t, filepath.Join("testdata", "installed-41694947", filename))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, filename), []byte(old), 0o600))
	contract := mustBuildContract(t, promptContractContext("codex"))
	testassert.Contains(t, contract, "The COMMIT TREE in the evidence file", "expected the installed template to be used")
	testassert.NotContains(t, contract, "omitted or shown only as previews", "the legacy omission section was rendered")
}

func TestReviewDefDirExpansionAndProgramResolution(t *testing.T) {
	defDir := t.TempDir()
	scriptName := "rev.sh"
	if runtime.GOOS == "windows" {
		// Use a direct executable on Windows. Batch-script argument
		// framing has its own tests in the process package.
		scriptName = "rev.exe"
	}
	scriptPath := filepath.Join(defDir, scriptName)
	testassert.NoErr(t, os.WriteFile(scriptPath, []byte("#!/bin/sh\necho ok\n"), 0o755))

	def := config.AgentDefinition{
		Name:          "customrev",
		Path:          "customrev",
		DefinitionDir: defDir,
		Args:          config.AgentArgs{Review: []string{"--cfg", "{def_dir}/review.json", "{instruction}"}},
		Review: &config.AgentReview{
			Path: "{def_dir}/" + scriptName,
			Env:  map[string]string{"PLUGIN_ROOT": "{def_dir}"},
			CWD:  config.ReviewCWDRoot,
		},
	}

	prog, err := config.ResolveReviewProgram(def)
	testassert.False(t, err != nil || prog == nil || prog.Path != scriptPath, "ResolveReviewProgram = %v, %v; want %q", prog, err, scriptPath)

	ctx := reviewContext{
		agent:       "customrev",
		root:        t.TempDir(),
		instruction: "review this",
		program:     *prog,
		settings: agentSettings{
			name:       "customrev",
			def:        def,
			reviewHome: t.TempDir(),
			cwd:        config.ReviewCWDRoot,
			reviewArgs: def.Args.Review,
			env:        def.Review.Env,
		},
	}
	inv, _, err := reviewerArguments(ctx, t.TempDir(), "out.txt", "prompt.md")
	testassert.NoErr(t, err, "reviewerArguments")
	wantCfg := filepath.Join(defDir, "review.json")
	testassert.False(t, !slices.Contains(inv.Argv, defDir+"/review.json") && !slices.Contains(inv.Argv, wantCfg), "argv did not expand {def_dir}: %q", inv.Argv)
	testassert.Eq(t, inv.Env["PLUGIN_ROOT"], defDir, "PLUGIN_ROOT")

	// Symlink review.path inside defDir must be rejected.
	outside := filepath.Join(t.TempDir(), scriptName)
	testassert.NoErr(t, os.WriteFile(outside, []byte("#!/bin/sh\necho bad\n"), 0o755))
	linkPath := filepath.Join(defDir, "link-"+scriptName)
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	def.Review.Path = "{def_dir}/link-" + scriptName
	testassert.Err(t, testassert.ErrOf(config.ResolveReviewProgram(def)), "ResolveReviewProgram must reject symlink target")
	_ = process.AgentProgram{}
}

func TestEvidenceRangesMatchOriginalCommands(t *testing.T) {
	repo := t.TempDir()
	gitRepo(t, repo, "init", "-q")
	gitRepo(t, repo, "config", "core.quotePath", "false")
	base := commitFile(t, repo, "a.txt", "base\n", "base")
	reviewed := commitFile(t, repo, "résumé.txt", "first diff body\n", "first")
	fixed := commitFile(t, repo, "résumé.txt", "fix diff body\n", "fixed")
	for _, tc := range []struct{ name, commit, reviewed string }{{"first", reviewed, ""}, {"incremental", fixed, reviewed}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := reviewContext{root: repo, base: base, commit: tc.commit, reviewed: tc.reviewed}
			runtime := t.TempDir()
			path := filepath.Join(runtime, "evidence.txt")
			testassert.NoErr(t, testassert.ErrOf(writeEvidence(ctx, runtime, path)))
			got, want := readFile(t, path), expectedRangeEvidence(t, ctx)
			testassert.False(t, got != want, "wrong evidence\nwant:\n%s\ngot:\n%s", want, got)
		})
	}
}

// The remaining sections are byte-for-byte the Git output of d786183b,
// with the original framing and a single new explanation line.
func expectedRangeEvidence(t *testing.T, ctx reviewContext) string {
	t.Helper()
	var out strings.Builder
	out.WriteString("Review range: " + ctx.base + ".." + ctx.commit + "\n")
	if ctx.reviewed != "" {
		out.WriteString("Incremental re-review; fix range: " + ctx.reviewed + ".." + ctx.commit + "\n")
	}
	out.WriteString("Diffs are not included. Inspect them with read-only Git in the review worktree; see the review contract.\n")
	reviewRange := ctx.base + ".." + ctx.commit
	out.WriteString("\n=== COMMITS ===\n")
	out.WriteString(evidenceTestGit(t, ctx.root, "log", "--no-ext-diff", "--no-textconv", "--format=fuller", "--no-patch", reviewRange))
	out.WriteString("\n=== FILE LEDGER ===\n")
	out.WriteString(evidenceTestGit(t, ctx.root, "diff", "--no-ext-diff", "--no-textconv", "--find-renames", "--name-status", reviewRange))
	if ctx.reviewed != "" {
		fixRange := ctx.reviewed + ".." + ctx.commit
		out.WriteString("\n=== FIX RANGE COMMITS ===\n")
		out.WriteString(evidenceTestGit(t, ctx.root, "log", "--no-ext-diff", "--no-textconv", "--format=fuller", "--no-patch", fixRange))
		out.WriteString("\n=== FIX RANGE FILE LEDGER ===\n")
		out.WriteString(evidenceTestGit(t, ctx.root, "diff", "--no-ext-diff", "--no-textconv", "--find-renames", "--name-status", fixRange))
	}
	return out.String()
}

func evidenceTestGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = root
	cmd.Env = append(cmd.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	testassert.NoErr(t, err, "git %v: %v", args, err)
	return string(out)
}

// clearExecutionEnv drops the execution identity an executing agent session
// carries. remote.Session picks only that execution's credential when the
// variable is set, so the tests would depend on the runner's session; a test
// that needs a value sets it with t.Setenv. Both TestMain variants call it
// after their fake program entry points so a re-entered child still sees the
// values a test passed.
func clearExecutionEnv() {
	for _, name := range []string{process.EnvExecutionID, process.EnvCoordinatorExecutionID} {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
}

// TestMainClearsInheritedExecutionEnv re-runs this test binary with both
// execution identity variables set, so the regression shows up in an ordinary
// run where the runner's session carries neither.
func TestMainClearsInheritedExecutionEnv(t *testing.T) {
	const childMarker = "KANDER_REVIEW_TEST_EXECUTION_ENV_CHILD"
	names := []string{process.EnvExecutionID, process.EnvCoordinatorExecutionID}
	if os.Getenv(childMarker) == "1" {
		for _, name := range names {
			value, ok := os.LookupEnv(name)
			testassert.False(t, ok, "%s survived TestMain: %q", name, value)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainClearsInheritedExecutionEnv$", "-test.count=1")
	cmd.Env = append(os.Environ(), childMarker+"=1")
	for _, name := range names {
		cmd.Env = append(cmd.Env, name+"=inherited-"+name)
	}
	out, err := cmd.CombinedOutput()
	testassert.False(t, err != nil, "child test failed: %v\n%s", err, out)
}

func TestUnknownReviewerAgentsFailOnUse(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Reviewers["large"]["PMQA"] = "newreviewer"
	data, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))

	_, err = reviewerFromConfig("PMQA", "large")
	testassert.ErrContains(t, err, "newreviewer", "a role naming an unknown reviewer must fail on use and name it")
	_, _, err = splitAgentArgs([]string{"futureagent", filepath.Join(t.TempDir(), "review")})
	testassert.ErrContains(t, err, "futureagent", "an explicit unknown reviewer must name the agent")
}

func TestReviewGitSafeDirectoryEnvironment(t *testing.T) {
	path := filepath.ToSlash(filepath.Join(t.TempDir(), "O'Brien = sandbox"))
	for _, tc := range []struct {
		name, goos, prior string
		groups            []string
		add               bool
	}{
		{name: "new entry", goos: "windows", groups: []string{"CodexSandboxUsers"}, add: true},
		{name: "append", goos: "windows", groups: []string{"CodexSandboxUsers"}, prior: "'safe.directory=/existing'", add: true},
		{name: "no declared groups", goos: "windows", prior: "'safe.directory=/existing'"},
		{name: "POSIX", goos: "linux", groups: []string{"CodexSandboxUsers"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			if tc.prior != "" {
				env[gitConfigParameters] = tc.prior
			}
			before := maps.Clone(env)
			addReviewGitSafeDirectory(tc.goos, tc.groups, path, env)
			if !tc.add {
				testassert.CheckTrue(t, maps.Equal(env, before), "environment changed: %v", env)
				return
			}

			cmd := exec.CommandContext(t.Context(), "git", "config", "--get-all", "safe.directory")
			// Scope the probe to the parameters under test rather than the user's
			// system, global, or checkout configuration.
			cmd.Dir = t.TempDir()
			cmd.Env = append(cmd.Environ(), "GIT_CONFIG_SYSTEM=", "GIT_CONFIG_GLOBAL=", "GIT_CONFIG_NOSYSTEM=1",
				"GIT_CONFIG_COUNT=0", "GIT_CEILING_DIRECTORIES="+filepath.Dir(cmd.Dir),
				gitConfigParameters+"="+env[gitConfigParameters])
			out, err := cmd.CombinedOutput()
			testassert.NoErr(t, err, "git could not read constructed environment: %v\n%s", err, out)
			want := path + "\n"
			if tc.prior != "" {
				want = "/existing\n" + want
			}
			if got := strings.ReplaceAll(string(out), "\r\n", "\n"); got != want {
				t.Errorf("Git read %q, want %q (parameters %q)", got, want, env[gitConfigParameters])
			}
		})
	}
}

func captureRun(t *testing.T, args []string) (int, string, string) {
	t.Helper()
	stdoutR, stdoutW, err := os.Pipe()
	testassert.NoErr(t, err)
	stderrR, stderrW, err := os.Pipe()
	testassert.NoErr(t, err)
	// Drain both pipes while Run writes: a Windows pipe buffers only a few KiB, so a large report or
	// aggregate view would otherwise block the command forever.
	type drained struct {
		data []byte
		err  error
	}
	drain := func(r *os.File) <-chan drained {
		ch := make(chan drained, 1)
		go func() { data, err := io.ReadAll(r); ch <- drained{data, err} }()
		return ch
	}
	outCh, errCh := drain(stdoutR), drain(stderrR)
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutW, stderrW
	code := commandtest.Run(NewCommand(), args...)
	_ = stdoutW.Close()
	_ = stderrW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	outResult, errResult := <-outCh, <-errCh
	testassert.Nil(t, outResult.err, outResult.err)
	testassert.Nil(t, errResult.err, errResult.err)
	out, errb := outResult.data, errResult.data
	_ = stdoutR.Close()
	_ = stderrR.Close()
	return code, string(out), string(errb)
}

func gitRepo(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git %v: %v\n%s", args, err, out)
	return strings.TrimSpace(string(out))
}

func commitFile(t *testing.T, repo, name, body, message string) string {
	t.Helper()
	testkit.WriteFile(t, filepath.Join(repo, name), body)
	gitRepo(t, repo, "add", name)
	gitRepo(t, repo, "commit", "-q", "-m", message)
	return gitRepo(t, repo, "rev-parse", "HEAD")
}

func setupLang(t *testing.T, configPath string) {
	t.Helper()
	t.Setenv(config.EnvConfig, configPath)
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	testkit.WriteConfig(t, configPath, map[string]any{"schema_version": 1, "welcome_complete": true, "kanban_agent": "codex", "launcher": "tmux", "reviewers": map[string]string{"PM": "codex", "CSA": "codex", "Hacker": "codex", "QA": "codex"}})
}

func readFile(t *testing.T, path string) string { t.Helper(); return testkit.ReadFile(t, path) }

func contains(list []string, item string) bool {
	for _, v := range list {
		if v == item {
			return true
		}
	}
	return false
}

func assertArg(t *testing.T, argv []string, flag, value string) {
	t.Helper()
	for i, v := range argv {
		if v == flag {
			testassert.False(t, i+1 >= len(argv) || argv[i+1] != value, "%s want %q in %v", flag, value, argv)
			return
		}
	}
	t.Fatalf("missing %s in %v", flag, argv)
}

// On Windows, FlushFileBuffers on the write end of a pipe blocks until the read end drains it.
// The review result is handed back to the caller through stdout, so a broken guard means a deadlock.
func TestSyncStreamDoesNotBlockOnPipe(t *testing.T) {
	reader, writer, err := os.Pipe()
	testassert.NoErr(t, err)
	defer reader.Close()
	defer writer.Close()
	testassert.NoErr(t, testassert.ErrOf(writer.WriteString("pending output\n")))
	done := make(chan struct{})
	go func() {
		syncStream(writer)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("syncStream blocked on an undrained pipe")
	}
}

func TestIntegratedReviewRolePromptsComposeHistoricalRoles(t *testing.T) {
	pmqa := mustRoleRules(t, "PMQA")
	contract, quality := strings.Index(pmqa, "Build a requirement table"), strings.Index(pmqa, "Act as the quality owner")
	testassert.False(t, contract < 0 || quality <= contract || !strings.Contains(pmqa, "PM component owns explicit performance acceptance") || !strings.Contains(pmqa, "root cause once") || !strings.Contains(pmqa, "PMQA-prefixed finding IDs"), "PMQA must cover original PM+QA duties without losing contract-before-quality order")
	testassert.False(t, !strings.Contains(pmqa, "Find logic defects, regressions, incomplete fixes") || !strings.Contains(pmqa, "requirement table is analysis"), "PMQA dropped original PM or QA clauses")
	testassert.False(t, !strings.Contains(pmqa, strings.TrimSpace(mustRoleRules(t, "PM"))) || !strings.Contains(pmqa, strings.TrimSpace(mustRoleRules(t, "QA"))), "PMQA must compose the shared PM and QA role resources")
	security := mustRoleRules(t, "Security")
	boundary, attacker := strings.Index(security, "Trace untrusted inputs across trust boundaries"), strings.Index(security, "Act as an external attacker")
	testassert.False(t, boundary < 0 || attacker <= boundary || !strings.Contains(security, "root cause only once") || !strings.Contains(security, "no qualifying exploit chain exists") || !strings.Contains(security, "Security-prefixed finding IDs"), "Security must cover original CSA+Hacker duties without losing boundary-before-chains order")
	testassert.False(t, mustRoleRules(t, "PM") == "" || mustRoleRules(t, "QA") == "" || mustRoleRules(t, "CSA") == "" || mustRoleRules(t, "Hacker") == "", "historical roles need prompts for open four-key batches")
	testassert.False(t, !strings.Contains(security, strings.TrimSpace(mustRoleRules(t, "CSA"))) || !strings.Contains(security, strings.TrimSpace(mustRoleRules(t, "Hacker"))), "Security must compose the shared CSA and Hacker role resources")
}

func TestParseReviewRoleAcceptsCurrentAndHistoricalNames(t *testing.T) {
	for _, input := range []string{"PMQA", "pmqa", "PmQa", "Security", "security", "SECURITY"} {
		role, ok := parseReviewRole(input)
		testassert.False(t, !ok || !currentReviewRole(role), "rejected current role %q as %q", input, role)
	}
	got, ok := parseReviewRole("CodeSecurityAnalyst")
	testassert.False(t, !ok || got != "CSA", "CodeSecurityAnalyst -> %q %v", got, ok)
	for _, input := range []string{"PM", "QA", "CSA", "Hacker", "pm", "qa", "csa", "hacker"} {
		role, ok := parseReviewRole(input)
		testassert.False(t, !ok || currentReviewRole(role), "historical %q -> %q %v", input, role, ok)
	}
	testassert.False(t, testassert.OkOf(parseReviewRole("Owner")), "accepted unknown role")
}
