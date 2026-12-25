package launch

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestVerifyDeliverOriginUsername(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "absent"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	useDeliverTestEnglish(t)

	repo := filepath.Join(t.TempDir(), "repo")
	testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithBranch("main"), testkit.WithInitialCommit("initial"))

	const expected = "https://example.invalid/demo.git"
	const withUser = "https://ghp_exampletoken@example.invalid/demo.git"

	deliverTestGit(t, repo, "remote", "add", "origin", withUser)
	testassert.NoErr(t, verifyDeliverOrigin(t.Context(), repo, expected, false))
	testassert.NoErr(t, verifyDeliverOrigin(t.Context(), repo, expected, true))

	deliverTestGit(t, repo, "remote", "set-url", "--push", "origin", expected)
	testassert.Err(t, verifyDeliverOrigin(t.Context(), repo, expected, true), "mismatched push URL without username must fail")

	deliverTestGit(t, repo, "remote", "set-url", "--push", "origin", "https://other@example.invalid/demo.git")
	testassert.Err(t, verifyDeliverOrigin(t.Context(), repo, expected, true), "mismatched push URL with different username must fail")

	deliverTestGit(t, repo, "remote", "set-url", "--push", "origin", withUser)
	deliverTestGit(t, repo, "remote", "set-url", "--add", "origin", "https://example.invalid/other.git")
	testassert.Err(t, verifyDeliverOrigin(t.Context(), repo, expected, false), "multiple fetch URLs must fail")

	deliverTestGit(t, repo, "config", "--replace-all", "remote.origin.url", "https://alice:secret@example.invalid/demo.git")
	testassert.Err(t, verifyDeliverOrigin(t.Context(), repo, expected, false), "password URL must fail")
}

func TestDeliverUsernameOriginEndToEndAnd401(t *testing.T) {
	execPathOut, err := exec.CommandContext(t.Context(), "git", "--exec-path").Output()
	testassert.NoErr(t, err)
	backendName := "git-http-backend"
	if runtime.GOOS == "windows" {
		backendName += ".exe"
	}
	backendPath := filepath.Join(strings.TrimSpace(string(execPathOut)), backendName)
	if _, err := os.Stat(backendPath); err != nil {
		t.Skipf("git-http-backend not available at %s: %v", backendPath, err)
	}

	const secretUser = "ghp_exampletoken"
	const secretPass = "testpass"

	useDeliverTestEnglish(t)
	prevWorker := ensureRemoteWorker
	ensureRemoteWorker = func(string) (string, error) { return "", nil }
	t.Cleanup(func() { ensureRemoteWorker = prevWorker })

	reposRoot := t.TempDir()
	bareDir := filepath.Join(reposRoot, "demo.git")
	testkit.InitGitRepo(t, testkit.WithDir(bareDir), testkit.WithBare())
	deliverTestGit(t, bareDir, "config", "http.receivepack", "true")

	var force401 atomic.Bool
	var forceReceivePack401 atomic.Bool
	gitServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if force401.Load() || (forceReceivePack401.Load() && (strings.Contains(r.URL.Path, "git-receive-pack") || r.URL.Query().Get("service") == "git-receive-pack")) {
			w.Header().Set("WWW-Authenticate", `Basic realm="kander-deliver-test"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != secretUser || pass != secretPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="kander-deliver-test"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h := &cgi.Handler{
			Path: backendPath,
			Env: []string{
				"GIT_PROJECT_ROOT=" + reposRoot,
				"GIT_HTTP_EXPORT_ALL=1",
				"REMOTE_USER=" + user,
			},
			InheritEnv: []string{"PATH", "HOME", "TMPDIR", "TEMP", "TMP", "SYSTEMROOT", "WINDIR"},
			Stderr:     io.Discard,
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(gitServer.Close)

	parsedGit, err := url.Parse(gitServer.URL)
	testassert.NoErr(t, err)
	credFile := filepath.Join(t.TempDir(), "git-credentials")
	credContent := "http://wronguser:wrongpass@" + parsedGit.Host + "\n" +
		"http://" + secretUser + ":" + secretPass + "@" + parsedGit.Host + "\n"
	testassert.NoErr(t, os.WriteFile(credFile, []byte(credContent), 0o600))
	globalCfg := filepath.Join(t.TempDir(), "gitconfig")
	testassert.NoErr(t, os.WriteFile(globalCfg, []byte("[credential]\n\thelper = store --file="+filepath.ToSlash(credFile)+"\n"), 0o600))
	t.Setenv("GIT_CONFIG_GLOBAL", globalCfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	normalizedRemote := gitServer.URL + "/demo.git"
	parsedRemote, err := url.Parse(normalizedRemote)
	testassert.NoErr(t, err)
	parsedRemote.User = url.User(secretUser)
	userRemote := parsedRemote.String()

	root := t.TempDir()
	cfgPath := filepath.Join(root, "config.json")
	clientHome := filepath.Join(root, "client")
	t.Setenv(config.EnvConfig, cfgPath)
	t.Setenv(remote.EnvClientHome, clientHome)
	t.Setenv(board.EnvBoardDir, filepath.Join(root, "forbidden-board"))
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")

	var logBuf bytes.Buffer
	srv, err := server.Open(server.Options{
		DataDir: filepath.Join(root, "server"),
		Logger:  slog.New(slog.NewTextHandler(&logBuf, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })

	var reqMu sync.Mutex
	var requests []string
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Error(readErr)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		reqMu.Lock()
		requests = append(requests, r.Method+" "+r.URL.String()+" "+string(body))
		reqMu.Unlock()
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(httpServer.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.AgentLanguage = "en"
	cfg.Server.URL = httpServer.URL
	cfg.Project.Name = "http-deliver"
	cfg.Git.BranchMode = config.GitBranchModeMainOnly
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)

	mainDir := filepath.Join(root, "main-repo")
	testkit.InitGitRepo(t, testkit.WithDir(mainDir), testkit.WithBranch("main"), testkit.WithInitialCommit("initial"))
	base := deliverTestGit(t, mainDir, "rev-parse", "HEAD")
	deliverTestGit(t, mainDir, "remote", "add", "origin", userRemote)
	deliverTestGit(t, mainDir, "push", "-u", "origin", "main")

	session, err := remote.Open(t.Context(), cfg, mainDir)
	testassert.NoErr(t, err)
	session.WorkerStarter = func(string) error { return nil }
	testassert.Eq(t, session.Info.Remote, normalizedRemote)

	env := &deliverTestEnv{
		t:          t,
		root:       root,
		bareDir:    bareDir,
		mainDir:    mainDir,
		cfgPath:    cfgPath,
		cfg:        cfg,
		srv:        srv,
		httpServer: httpServer,
		session:    session,
		base:       base,
	}

	task, cred, taskDir := env.createCard("http-user", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "feature.txt", "hello http username\n", "add feature")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	pushedBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	t.Chdir(taskDir)
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewDeliverCommand(), task.TaskID, "--decision", "user-approved", "--json")
	})
	testassert.Eq(t, code, 0, "deliver failed: stdout=%s stderr=%s", stdout, stderr)
	testassert.NotContains(t, stdout+stderr, secretUser)

	var out deliverResult
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &out))
	testassert.Eq(t, out.Commit, commit)
	testassert.Eq(t, out.Steps.PublishDelivery, deliverStepPerformed)
	testassert.Eq(t, out.Steps.Integrate, deliverStepPerformed)
	testassert.Eq(t, out.Steps.VerifyAndSync, deliverStepPerformed)
	testassert.Eq(t, out.Steps.CleanupRemote, deliverStepPerformed)
	testassert.True(t, slices.Equal(out.DeletedRemoteBranches, []string{pushedBranch}), "deleted=%v want=%v", out.DeletedRemoteBranches, []string{pushedBranch})

	remoteMain := strings.Fields(deliverTestGit(t, mainDir, "ls-remote", "--heads", "origin", "refs/heads/main"))[0]
	testassert.Eq(t, remoteMain, commit)
	testassert.Eq(t, deliverTestGit(t, mainDir, "rev-parse", "refs/heads/main"), commit)

	evidenceRef := api.DeliveryRef(session.Info.ID, task.TaskID, cred.Generation, commit)
	readOut := deliverTestGit(t, mainDir, "ls-remote", "--refs", "origin", evidenceRef)
	testassert.Contains(t, readOut, commit+"\t"+evidenceRef)

	shownDone, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	updatedSpec := strings.Replace(shownDone.Text, "## SUMMARY\n", "## SUMMARY\n\nCompleted.\n", 1)
	_, err = session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{
		Path:             "spec.md",
		Text:             updatedSpec,
		ExpectedRevision: shownDone.Revision,
	}, cred.Claim())
	testassert.NoErr(t, err)
	codeRes, outRes, errRes := commandtest.Capture(func() int {
		return commandtest.Run(remote.NewResidualCommand(), "record", task.TaskID, "--none")
	})
	testassert.Eq(t, codeRes, 0, "residual record failed: %s %s", outRes, errRes)

	_, cleanupReport, err := session.MoveTaskCleaningEvidence(t.Context(), task.TaskID, api.Move{State: "done", Result: "completed"})
	testassert.NoErr(t, err)
	testassert.Eq(t, cleanupReport.Err, nil)
	testassert.True(t, slices.Contains(cleanupReport.Deleted, evidenceRef), "deleted=%v want=%v", cleanupReport.Deleted, evidenceRef)
	testassert.Eq(t, deliverTestGit(t, mainDir, "ls-remote", "--refs", "origin", evidenceRef), "")

	force401.Store(true)
	_, fetchErr := fetchDeliverOriginTarget(t.Context(), mainDir, "main")
	testassert.Err(t, fetchErr)
	testassert.NotContains(t, fetchErr.Error(), secretUser)

	_, _, cleanupErr := cleanupDeliverRemoteBranches(t.Context(), mainDir, normalizedRemote, session.Info.ID, task.TaskID, "main", commit)
	testassert.Err(t, cleanupErr)
	testassert.NotContains(t, cleanupErr.Error(), secretUser)
	force401.Store(false)
	testassert.NoErr(t, os.WriteFile(credFile, []byte(credContent), 0o600))

	env.pushRemoteTaskBranch(taskDir, task.TaskID, "g2", commit)
	forceReceivePack401.Store(true)
	_, _, deletePushErr := cleanupDeliverRemoteBranches(t.Context(), mainDir, normalizedRemote, session.Info.ID, task.TaskID, "main", commit)
	testassert.Err(t, deletePushErr)
	testassert.NotContains(t, deletePushErr.Error(), secretUser)
	forceReceivePack401.Store(false)
	testassert.NoErr(t, os.WriteFile(credFile, []byte(credContent), 0o600))

	task401, _, taskDir401 := env.createCard("http-user-401", "", "", "working", true, true)
	commit401 := deliverTestCommitFile(t, taskDir401, "fail401.txt", "401 test\n", "commit for 401")
	env.createPlan(task401.TaskID, env.base, commit401, true, true)
	force401.Store(true)
	t.Chdir(taskDir401)
	code401, stdout401, stderr401 := commandtest.Capture(func() int {
		return commandtest.Run(NewDeliverCommand(), task401.TaskID, "--decision", "user-approved", "--json")
	})
	testassert.NotEq(t, code401, 0)
	testassert.NotContains(t, stdout401+stderr401, secretUser)
	force401.Store(false)

	testassert.Eq(t, deliverTestGit(t, mainDir, "remote", "get-url", "origin"), userRemote)

	reqMu.Lock()
	allReqs := strings.Join(requests, "\n")
	reqMu.Unlock()
	testassert.NotContains(t, allReqs, secretUser)
	testassert.NotContains(t, logBuf.String(), secretUser)
}
