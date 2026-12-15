//go:build unix

package review

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	upgradeGroup = "20261118-upgrade-group"
	upgradeBase  = "3333333333333333333333333333333333333333"
	upgradeHead  = "4444444444444444444444444444444444444444"
)

// sentPrepare is a prepare request as the server received it.
type sentPrepare struct {
	publication string
	body        []byte
}

// legacyHistoryName is the replay record name of a client from before the
// version left the key: a hash of the operation and the whole material.
func legacyHistoryName(t *testing.T, request api.ReviewPrepare) string {
	t.Helper()
	raw := testkit.MarshalJSON(t, request)
	var material any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	testassert.NoErr(t, decoder.Decode(&material))
	logical := testkit.MarshalJSON(t, material)
	data := testkit.MarshalJSON(t, struct {
		Operation string
		Material  json.RawMessage
	}{"review-prepare", logical})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) + ".json"
}

// TestPrepareAfterUpgradeReusesJointPublication prepares a run of a plan whose
// two cards are held by two clients, then prepares it again as a client of
// another version through the store, which reads the recorded version itself.
func TestPrepareAfterUpgradeReusesJointPublication(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "current history", true: "history of an older client"}[legacy], func(t *testing.T) {
			t.Setenv(remote.EnvExecutionID, "")
			t.Setenv(remote.EnvCoordinatorExecutionID, "")
			t.Setenv(config.EnvLang, "en")
			t.Setenv(config.EnvLangCLI, "1")
			dataDir := filepath.Join(t.TempDir(), "server")
			srv, err := server.Open(server.Options{DataDir: dataDir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			testassert.NoErr(t, err)
			// The retry must send the frozen material of the first prepare.
			var mu sync.Mutex
			var prepares []sentPrepare
			handler := srv.Handler()
			httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reviews/runtime/prepare") {
					body, err := io.ReadAll(r.Body)
					testassert.CheckNoErr(t, err)
					r.Body = io.NopCloser(bytes.NewReader(body))
					mu.Lock()
					prepares = append(prepares, sentPrepare{publication: r.Header.Get(api.HeaderPublication), body: body})
					mu.Unlock()
				}
				handler.ServeHTTP(w, r)
			}))
			t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
			a, _ := client.New(httpServer.URL, "host-a")
			b, _ := client.New(httpServer.URL, "host-b")
			info, err := a.Register(t.Context(), "upgrade-plan", "")
			testassert.NoErr(t, err)
			var sessions []*remote.Session
			var ids []string
			for i, c := range []*client.Client{a, b} {
				s := &remote.Session{Client: c, Project: c.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: t.TempDir()}
				task, err := s.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: []string{"upgrade-one", "upgrade-two"}[i], Title: "Prepare across an upgrade", Language: "en"})
				testassert.NoErr(t, err)
				text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
				text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+upgradeGroup, 1)
				text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
				text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
				text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
				task, err = s.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
				testassert.NoErr(t, err)
				task, err = s.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
				testassert.NoErr(t, err)
				grant, err := s.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: c.ClientID(), ExecutionID: "execution-" + task.TaskID, Owner: "codex"})
				testassert.NoErr(t, err)
				testassert.NoErr(t, s.SaveCredential(remote.Credential{ServerURL: httpServer.URL, ClientID: c.ClientID(), ProjectID: info.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}))
				sessions = append(sessions, s)
				ids = append(ids, task.TaskID)
			}
			holder, other := sessions[0], sessions[1]
			confirmFor := func(err error, task string, by *remote.Session) {
				t.Helper()
				id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
				testassert.False(t, !api.IsCode(err, api.CodeEvidenceIncomplete) || id == "", "want a wait for the other holder: %v", err)
				testassert.NoErr(t, testassert.ErrOf(by.ConfirmReviewPublication(t.Context(), id, task)))
			}

			plan := board.ReviewPlan{Schema: 1, PlanID: "upgrade-plan", Author: "coordinator", Basis: "upgrade", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "upgrade-batch", TaskIDs: ids, Base: upgradeBase, TargetCommit: upgradeHead, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}}}}
			_, err = holder.ReviewAuthority(t.Context(), "review-plan", plan, ids)
			confirmFor(err, ids[1], other)
			proof, err := holder.ReviewAuthority(t.Context(), "review-plan", plan, ids)
			testassert.NoErr(t, err)
			testassert.NoErr(t, testassert.ErrOf(holder.Project.ReviewPlan(t.Context(), client.NewKey(), plan, proof)))

			store, err := newRemoteReviewStore(holder)
			testassert.NoErr(t, err)
			unlock, err := store.Lock("upgrade-run")
			testassert.NoErr(t, err)
			defer unlock()
			input := board.ReviewInput{RunID: "upgrade-run", BatchID: "upgrade-batch", TaskIDs: ids, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", Base: upgradeBase, Commit: upgradeHead, ReportLanguage: "en"}
			requirements := map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}
			originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
			_, _, err = store.Prepare(input, requirements, nil, originals, "v-a")
			confirmFor(err, ids[1], other)
			run, fresh, err := store.Prepare(input, requirements, nil, originals, "v-a")
			testassert.False(t, err != nil || !fresh || run.KanderVersion != "v-a", "confirmed prepare: %+v %v", run, err)

			mu.Lock()
			first := prepares[len(prepares)-1]
			mu.Unlock()
			testassert.NotEq(t, first.publication, "", "the joint prepare carried no publication")

			var legacyPath string
			if legacy {
				// Replace the record of this client by the one an older client wrote.
				root, err := holder.LocalDataRoot()
				testassert.NoErr(t, err)
				history := filepath.Join(root, "review-operations")
				entries, err := os.ReadDir(history)
				testassert.NoErr(t, err)
				var published string
				for _, entry := range entries {
					path := filepath.Join(history, entry.Name())
					var recorded []string
					if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &recorded) == nil && len(recorded) > 0 {
						if publication, err := holder.Project.Publication(t.Context(), recorded[0]); err == nil && publication.Operation == "review-prepare" {
							published = recorded[0]
							testassert.NoErr(t, os.Remove(path))
						}
					}
				}
				testassert.NotEq(t, published, "", "no replay record of the prepare")
				older := testkit.MarshalJSON(t, []string{published})
				request := api.ReviewPrepare{Input: input, Requirements: requirements, Originals: originals, Version: "v-a", WriterHash: board.ReviewDigest([]byte(store.writers[input.RunID]))}
				request.Input.CWD = "project:" + info.ID
				legacyPath = filepath.Join(history, legacyHistoryName(t, request))
				testassert.NoErr(t, os.WriteFile(legacyPath, older, 0o600))
			}

			publications := func() int {
				count := 0
				testassert.NoErr(t, filepath.WalkDir(dataDir, func(path string, d fs.DirEntry, err error) error {
					if err == nil && !d.IsDir() && filepath.Base(filepath.Dir(path)) == "publications" && strings.HasSuffix(path, ".json") {
						count++
					}
					return err
				}))
				return count
			}
			requests := func() int {
				all, err := holder.Project.Requests(t.Context(), ids[1])
				testassert.NoErr(t, err)
				return len(all)
			}
			// Each retry is a new request that carries the first prepare's
			// publication and exact body, and it adds no publication or request.
			retry := func(version string) {
				t.Helper()
				mu.Lock()
				sentBefore := len(prepares)
				mu.Unlock()
				beforePublications, beforeRequests := publications(), requests()
				again, fresh, err := store.Prepare(input, requirements, nil, originals, version)
				testassert.False(t, err != nil || fresh || again.KanderVersion != "v-a", "prepare as %s: %+v fresh=%v %v", version, again, fresh, err)
				mu.Lock()
				defer mu.Unlock()
				testassert.Eq(t, len(prepares), sentBefore+1, "prepare as %s sent %d requests", version, len(prepares)-sentBefore)
				retried := prepares[len(prepares)-1]
				testassert.False(t, retried.publication != first.publication || !bytes.Equal(retried.body, first.body), "prepare as %s did not send the frozen material of publication %s: %s", version, first.publication, retried.publication)
				if publications() != beforePublications || requests() != beforeRequests {
					t.Fatalf("prepare as %s created publications %d -> %d or requests %d -> %d", version, beforePublications, publications(), beforeRequests, requests())
				}
			}
			retry("v-b")
			if legacyPath != "" {
				testassert.
					// The older record found the publication and wrote it under the
					// current key, so the older record is no longer needed.
					NoErr(t, os.Remove(legacyPath))
				retry("v-c")
			}
		})
	}
}

// TestRemoteReviewRetriesAfterClientUpgrade interrupts the publication of a
// finished run, replaces the client binary by one of another version, and runs
// the same command again.
func TestRemoteReviewRetriesAfterClientUpgrade(t *testing.T) {
	t.Setenv(remote.EnvExecutionID, "")
	useServer(t)
	h := newCodexHarness(t)
	t.Chdir(h.repo)
	t.Setenv(board.EnvBoardDir, filepath.Join(h.root, "forbidden-board"))
	t.Setenv(remote.EnvClientHome, filepath.Join(h.root, "client"))
	srv, err := server.Open(server.Options{DataDir: filepath.Join(h.root, "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	defer srv.Close()
	handler := srv.Handler()
	var failPublish atomic.Bool
	var mu sync.Mutex
	var prepares [][]byte
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/prepare") {
			body, err := io.ReadAll(r.Body)
			testassert.CheckNoErr(t, err)
			r.Body = io.NopCloser(bytes.NewReader(body))
			mu.Lock()
			prepares = append(prepares, body)
			mu.Unlock()
		}
		if failPublish.Load() && strings.HasSuffix(r.URL.Path, "/publish") {
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"not_ready","message":"injected publication outage"}`))
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer httpServer.Close()
	var cfg map[string]any
	configPath := os.Getenv(config.EnvConfig)
	testassert.NoErr(t, json.Unmarshal([]byte(readFile(t, configPath)), &cfg))
	cfg["server"] = map[string]string{"url": httpServer.URL}
	cfg["project"] = map[string]string{"name": "review-upgrade"}
	data := testkit.MarshalJSON(t, cfg)
	testassert.NoErr(t, os.WriteFile(configPath, data, 0600))
	effective, err := config.Load(false)
	testassert.NoErr(t, err)
	// This upgrade fixture starts unbound; its claim keeps later checkout
	// registrations unbound while it exercises publication recovery.
	session, err := remote.Open(t.Context(), effective, h.root)
	testassert.NoErr(t, err)
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "upgrade-review", Title: "Review across an upgrade", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
	testassert.NoErr(t, testassert.ErrOf(session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := session.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: session.Client.ClientID(), ExecutionID: "review-execution", Owner: "codex"})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewedAt: grant.Claim.RenewedAt, TTL: grant.TTL, RenewInterval: grant.RenewInterval}
	testassert.NoErr(t, session.SaveCredential(credential))
	requirements := filepath.Join(h.root, "requirements.json")
	testassert.NoErr(t, os.WriteFile(requirements, []byte(`{"PMQA":"required","Security":"N/A: project"}`), 0600))
	report := "Upgrade report\n" + emptyStructuredReview
	t.Setenv("FAKE_CODEX_REPORT", report)
	args := []string{"codex", "--task", task.TaskID, "--run-id", "upgrade-run", "--batch-id", "upgrade-batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA", "Frozen upgrade task"}

	t.Cleanup(func(old string) func() { return func() { version.Version = old } }(version.Version))
	version.Version = "v-a"
	failPublish.Store(true)
	code, out, stderr := captureRun(t, args)
	testassert.NotEq(t, code, 0, "an interrupted publication succeeded: %q %s", out, stderr)
	run := serviceRun(t, session, "upgrade-run")
	testassert.False(t, run.Phase != "finalized" || run.ExecutionStatus != "ok" || run.Published[task.TaskID], "the interruption must leave a finished, unpublished run: %+v", run)
	store, err := newRemoteReviewStore(session)
	testassert.NoErr(t, err)
	pending := store.pendingPath(run.RunID)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(pending)), "pending evidence removed before publication")
	launched := readFile(t, h.argvLog)

	// The binary is replaced: it has another version and no reviewer to launch.
	version.Version = "v-b"
	failPublish.Store(false)
	testassert.NoErr(t, os.Remove(h.fake))
	code, out, stderr = captureRun(t, args)
	testassert.False(t, code != 0 || out != report+"\n", "retry after the upgrade: %d %q %s", code, out, stderr)
	testassert.Eq(t, readFile(t, h.argvLog), launched, "the retry launched the reviewer again")
	run = serviceRun(t, session, "upgrade-run")
	testassert.False(t, !run.Published[task.TaskID] || run.KanderVersion != "v-a", "retry did not publish the run it found: %+v", run)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(pending))), "pending evidence remained after publication")
	published, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	indexes, err := board.ParseReviewIndexes(published.Text)
	testassert.False(t, err != nil || len(indexes) != 1 || indexes[0].RunID != "upgrade-run", "card index: %+v %v", indexes, err)

	// A prepare for a run the service does not know carries the client version.
	mu.Lock()
	defer mu.Unlock()
	var first api.ReviewPrepare
	testassert.False(t, len(prepares) == 0 || json.Unmarshal(prepares[0], &first) != nil || first.Version != "v-a", "the first prepare did not carry the client version: %s", prepares)
}

func serviceRun(t *testing.T, session *remote.Session, id string) board.ReviewRun {
	t.Helper()
	raw, err := session.Project.ReviewResource(t.Context(), "runs", id)
	testassert.NoErr(t, err)
	run := testkit.UnmarshalJSON[board.ReviewRun](t, raw)
	return run
}

// agy, grok, kimi, and opencode run read-only Git through their shell tools, so a
// new run with any of them reaches the reviewer instead of being refused.
func TestReviewLaunchesShellReviewers(t *testing.T) {
	h, _, task, requirements := remoteReviewHarness(t, nil)
	// The review home of a definition that names one would otherwise resolve to
	// the real user home; grok requires it to exist, so isolate it per run.
	homeEnv := map[string]string{"grok": "GROK_HOME", "kimi": "KIMI_CODE_HOME"}
	for _, agent := range []string{"agy", "grok", "kimi", "opencode"} {
		t.Run(agent, func(t *testing.T) {
			t.Setenv(strings.ToUpper(agent)+"_REVIEW_BIN", h.fake)
			if name, ok := homeEnv[agent]; ok {
				t.Setenv(name, t.TempDir())
			}
			positional := []string{h.repo, h.base, h.head, "PMQA", "Inspect only the review range"}
			for _, bound := range []bool{false, true} {
				err := os.Remove(h.argvLog)
				testassert.False(t, err != nil && !os.IsNotExist(err), err)
				args := []string{agent}
				if bound {
					args = append(args, "--task", task.TaskID, "--run-id", "shell-"+agent,
						"--batch-id", "shell", "--requirements-file", requirements)
				}
				_, _, stderr := captureRun(t, append(args, positional...))
				testassert.NotContains(t, stderr, "cannot run read-only Git", "bound=%t: reviewer refused: %s", bound, stderr)
				if _, err := os.Stat(h.argvLog); err != nil {
					t.Fatalf("bound=%t: reviewer not launched: %v; stderr=%s", bound, err, stderr)
				}
			}
		})
	}
}

// reviewArgvFor runs a custom reviewer whose args.review passes the rules
// directory behind a flag, and returns the argv the fake reviewer received.
func reviewArgvFor(t *testing.T, h *reviewHarness) []string {
	t.Helper()
	t.Setenv("FAKE_CUSTOM_MODE", "file")
	writeCustomReviewerConfig(t, h, map[string]any{
		"path": h.fake,
		"args": map[string]any{
			"start": []string{}, "resume": []string{},
			"review": []string{"--out", "{output}", "--add-dir", "{rules_dir}", "{instruction}"},
		},
		"session": map[string]any{"mode": "none"},
		"review": map[string]any{
			"cwd": "runtime", "output_name": "result.txt", "home_policy": "optional", "stdin": "none",
			"output": map[string]any{"source": "file", "parse": "raw"},
		},
	})
	code, out, errText := h.review("helper", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "code=%d err=%s out=%s", code, errText, out)
	return strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
}

func TestRulesDirReachesTheReviewerArgv(t *testing.T) {
	h := newCustomHarness(t)
	rulesDir := filepath.Join(h.home, ".agents", "kander")
	testassert.NoErr(t, os.MkdirAll(rulesDir, 0o755))
	argv := reviewArgvFor(t, h)
	i := slices.Index(argv, "--add-dir")
	testassert.False(t, i < 0 || i+1 >= len(argv) || argv[i+1] != rulesDir, "argv=%v, want --add-dir %s", argv, rulesDir)
}

func TestMissingRulesDirDropsTheElementAndItsFlag(t *testing.T) {
	h := newCustomHarness(t)
	argv := reviewArgvFor(t, h)
	testassert.False(t, slices.Contains(argv, "--add-dir"), "argv=%v keeps the flag before the missing rules directory", argv)
	for _, arg := range argv {
		testassert.NotContains(t, arg, ".agents", "argv=%v names the missing rules directory", argv)
	}
	testassert.True(t, slices.Contains(argv, "--out"), "argv=%v lost the unrelated arguments", argv)
}

const staleCycleGroup = "20260907-stale-group"

// staleCycleRun runs path 2 up to the plan: a passing run through the command, a
// member the coordinator cannot follow, and a reset.
func staleCycleRun(t *testing.T, h *reviewHarness, root string, args []string) string {
	t.Helper()
	id := "20260907-stale-cycle-task"
	dir := filepath.Join(root, "working", id)
	testassert.NoErr(t, os.Mkdir(dir, 0o700))
	text := "# Stale cycle\n\n- TYPE: Chore\n- SIZE: small\n- LANGUAGE: zh-CN\n- TASK_GROUP: " + staleCycleGroup + "\n- TASK_BRANCH: task\n- OWNER: codex\n- STARTED_AT: 2026-01-01 00:00\n\n## LIFECYCLE_DECISION\n\n{\"kind\":\"claim\",\"claim_id\":\"00000000000000000000000000000001\"}\n\n## GOAL\n\nReview recovery\n\n## SUMMARY\n\nFixture delivery verified.\n"
	path := filepath.Join(dir, "spec.md")
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o600))
	c, err := board.ClaimCoordinator(context.Background(), root, board.CoordinatorClaim{GroupID: staleCycleGroup, Owner: "coordinator", Token: "session", Basis: "fixture", Members: []string{id}})
	testassert.NoErr(t, err)
	reconcile := func() {
		t.Helper()
		s, e := board.ReadSnapshot(root, id)
		testassert.Nil(t, e)
		c, e = board.ReconcileCoordinator(context.Background(), root, board.CoordinatorReconcile{GroupID: c.GroupID, ExpectedRevision: c.Revision, Authority: c.Authority, Members: map[string]board.CoordinatorObservation{id: {Revision: s.Revision}}}, nil)
		var blocked *board.CoordinatorBlockedError
		testassert.False(t, e != nil && !errors.As(e, &blocked), e)
		if blocked != nil {
			c, e = board.ReadCoordinatorCheckpoint(root, staleCycleGroup)
			testassert.False(t, e != nil, e)
		}
	}
	reconcile()
	commandOK(t, staleCycleArgs(args, id, "old-run")...)
	published := []byte(testkit.ReadFile(t, path))
	testassert.NoErr(t, os.WriteFile(path, []byte(strings.Replace(string(published), "00000000000000000000000000000001", "00000000000000000000000000000002", 1)), 0o600))
	reconcile()
	s, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(board.RecoverCoordinator(context.Background(), root, board.CoordinatorRecover{GroupID: c.GroupID, Member: id, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Decision: "user-decision", Reason: "fixture"}, s.Revision)))
	return id
}

func staleCycleArgs(args []string, id, run string) []string {
	out := append([]string(nil), args...)
	out[2], out[4], out[6] = id, id, run
	return out
}

func TestOldRunCannotReachDoneThroughTheReviewCommand(t *testing.T) {
	h, root, args := archiveHarness(t)
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	id := staleCycleRun(t, h, root, args)
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: project"}
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "stale-plan", Author: "coordinator", Basis: "fixture", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	commandOK(t, "assign", h.repo, dispositionJSON(t, h, "assign", board.ReviewAssignment{RunID: "old-run", BatchID: "batch", Author: "coordinator", Basis: "no findings", Items: map[string][]string{}}))
	v, err := board.ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{"PMQA": {RunID: "old-run", PassedAt: h.head, Basis: "old evidence"}}}
	code, _, stderr := captureRun(t, []string{"close", h.repo, dispositionJSON(t, h, "close", r)})
	testassert.False(t, code == 0 || !strings.Contains(stderr, id) || !strings.Contains(stderr, "PMQA"), "the run of the old cycle closed the batch: %d %s", code, stderr)
	testassert.NotEq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "the run of the old cycle reached done")
	progress := testkit.UnmarshalJSON[board.ReviewProgress](t, []byte(commandOK(t, "progress", h.repo, id)))
	want := "stale-run:batch/PMQA/" + id
	testassert.Contains(t, strings.Join(progress.Pending, " "), want)

	commandOK(t, staleCycleArgs(args, id, "new-run")...)
	commandOK(t, "assign", h.repo, dispositionJSON(t, h, "assign-new", board.ReviewAssignment{RunID: "new-run", BatchID: "batch", Author: "coordinator", Basis: "no findings", Items: map[string][]string{}}))
	v, err = board.ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r.ExpectedRevision, r.ViewHash = v.Batch.Revision, board.ReviewViewDigest(v)
	r.Roles["PMQA"] = board.ReviewRoleConclusion{RunID: "new-run", PassedAt: h.head, Basis: "the new cycle reviewed the delivery"}
	r.SupersededRuns = map[string]board.ReviewSupersededRun{"old-run": {Replacement: "new-run", Basis: "parallel run of the old cycle"}}
	commandOK(t, "close", h.repo, dispositionJSON(t, h, "close", r))
	testassert.Eq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "the real way out failed")
}
