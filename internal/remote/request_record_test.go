package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func TestNewDescriptionFileAndListRequestFlag(t *testing.T) {
	t.Setenv(EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	const name = "requests"
	id := api.ProjectID(name)
	posts := make(chan map[string]json.RawMessage, 4)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
		case r.URL.Path == "/api/v1/projects/"+id+"/tasks" && r.Method == http.MethodPost:
			var body map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			select {
			case posts <- body:
			default:
				t.Error("unexpected repeated creation request")
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.Task{TaskID: "20261126-request-task", State: "backlog", Revision: 1})
		case r.URL.Path == "/api/v1/projects/"+id+"/tasks" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(api.TaskList{Tasks: []api.TaskSummary{{TaskID: "20261126-request-task", Request: true}, {TaskID: "20261126-ordinary-task"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)
	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Server.URL, cfg.Project.Name = hs.URL, name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	run := func(flags ...string) (int, string, string) {
		return commandtest.Capture(func() int {
			return commandtest.Run(NewNewCommand(), append([]string{"feature", "request", "Request", "--json"}, flags...)...)
		})
	}
	readPost := func() map[string]json.RawMessage {
		t.Helper()
		select {
		case body := <-posts:
			return body
		default:
			t.Fatal("creation command did not send a request")
			return nil
		}
	}

	if code, out, stderr := run(); code != 0 {
		t.Fatalf("new without file: exit=%d out=%q stderr=%q", code, out, stderr)
	}
	testassert.NoKey(t, readPost(), "description", "ordinary creation sent the description key")
	path := filepath.Join(t.TempDir(), "description.md")
	const original = " 描述\r\n\tsecond line "
	testassert.NoErr(t, os.WriteFile(path, []byte(original), 0o600))
	if code, out, stderr := run("--description-file", path); code != 0 {
		t.Fatalf("new with file: exit=%d out=%q stderr=%q", code, out, stderr)
	}
	var sent string
	if err := json.Unmarshal(readPost()["description"], &sent); err != nil || sent != original {
		t.Fatalf("description sent = %q, %v", sent, err)
	}

	invalidFile := filepath.Join(t.TempDir(), "input.md")
	for _, tc := range []struct{ name, content string }{
		{"missing", ""},
		{"invalid-utf8", "text\xff"},
		{"empty", ""},
		{"blank", "\t \r\n\u3000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name != "missing" {
				testassert.NoErr(t, os.WriteFile(invalidFile, []byte(tc.content), 0o600))
			}
			code, out, stderr := run("--description-file", invalidFile)
			testassert.False(t, code == 0 || out != "" || stderr == "", "invalid input: exit=%d out=%q stderr=%q", code, out, stderr)
			select {
			case <-posts:
				t.Fatal("invalid input sent a creation request")
			default:
			}
		})
	}

	code, out, stderr := commandtest.Capture(func() int { return commandtest.Run(NewListCommand(nil), "--json") })
	var list struct {
		Tasks []struct {
			TaskID  string `json:"task_id"`
			Request *bool  `json:"request"`
		}
	}
	if err := json.Unmarshal([]byte(out), &list); code != 0 || err != nil || len(list.Tasks) != 2 {
		t.Fatalf("list: exit=%d out=%q stderr=%q err=%v", code, out, stderr, err)
	}
	want := map[string]bool{"20261126-request-task": true, "20261126-ordinary-task": false}
	for _, task := range list.Tasks {
		value, ok := want[task.TaskID]
		testassert.False(t, !ok || task.Request == nil || *task.Request != value, "missing or incorrect request flag: %s", out)
	}
}

type sceneService struct {
	ProjectService
	task api.Task
}

func (s sceneService) Show(context.Context, string) (api.Task, error) { return s.task, nil }
func (s sceneService) List(context.Context, string) (api.TaskList, error) {
	return api.TaskList{Tasks: []api.TaskSummary{{TaskID: s.task.TaskID, State: s.task.State, Claim: s.task.Claim, Session: board.MetadataFrom(s.task.Text, board.FieldSession), Window: board.MetadataFrom(s.task.Text, board.FieldWindow)}}}, nil
}
func TestRecoveredAuditGenerationNeverExposesThePredecessorSceneAsLocal(t *testing.T) {
	connection, err := client.New("http://example.invalid", "host-a")
	testassert.NoErr(t, err)
	session := &Session{Client: connection, ServerURL: "http://example.invalid", Info: api.Project{ID: "project-scene", Name: "scene"}, Home: t.TempDir()}
	task := api.Task{TaskID: "20261112-scene-recovery-task", State: "working", Text: "# Scene\n\n- OWNER: codex\n- WINDOW: tmux:$1:@1:%1\n- SESSION: codex scene\n", Claim: &api.ClaimView{ClientID: "host-a", ExecutionID: "original-execution", Generation: 1, Status: api.ClaimActive}}
	credential := Credential{ServerURL: session.ServerURL, ClientID: connection.ClientID(), ProjectID: session.Info.ID, TaskID: task.TaskID, ExecutionID: task.Claim.ExecutionID, Generation: 1, Token: "private-proof", Window: "tmux:$1:@1:%1", Session: "codex scene"}
	testassert.NoErr(t, session.SaveCredential(credential))
	testassert.True(t, session.SceneIsLocal(task.TaskID, task.Claim, credential.Window, credential.Session), "the actual saved scene was hidden")
	testassert.False(t, session.SceneIsLocal(task.TaskID, task.Claim, "tmux:$9:@9:%9", credential.Session), "changed routing was accepted")
	testassert.NoErr(t, RemoveCredential(session.Home, credential))
	task.Claim.Status = api.ClaimReleased
	testassert.True(t, session.SceneIsLocal(task.TaskID, task.Claim, credential.Window, credential.Session), "normal final cleanup lost its retained scene")
	// Audited recovery retains old card metadata, but creates no new scene.
	task.Claim = &api.ClaimView{ClientID: "host-a", ExecutionID: "released-audit-generation", Generation: 2, Status: api.ClaimReleased}
	session.Project = sceneService{task: task}
	testassert.False(t, session.SceneIsLocal(task.TaskID, task.Claim, credential.Window, credential.Session), "an audit generation borrowed the predecessor scene")
	view, err := session.ListView(t.Context(), false)
	testassert.False(t, err != nil || view.Tasks[0].Window != "" || view.Tasks[0].Session != "", "board exposed an unowned scene: %+v %v", view, err)
	detail, err := session.TaskView(t.Context(), task.TaskID)
	testassert.False(t, err != nil || detail.Window != "" || detail.Session != "", "detail exposed an unowned scene: %+v %v", detail, err)
	list, err := session.Project.List(t.Context(), "")
	testassert.NoErr(t, err)
	machine, err := session.machineList(t.Context(), list, func(context.Context, []board.AgentStatusRequest) []board.ListAgent {
		t.Fatal("unowned scene was probed on this host")
		return nil
	})
	testassert.False(t, err != nil || machine.Tasks[0].Window != "" || machine.Tasks[0].Session != "", "dsh exposed an unowned scene: %+v %v", machine, err)
	testassert.Eq(t, board.MetadataFrom(task.Text, board.FieldWindow), credential.Window, "routing filter changed formal scene evidence")
}

// showDocumentFixture serves one card document and runs RunShow against it.
func showDocumentFixture(t *testing.T) (run func(args ...string) (int, string, string), requested *[]string) {
	t.Helper()
	t.Setenv(EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(EnvExecutionID, "")
	_ = os.Unsetenv(EnvExecutionID)
	t.Setenv(EnvCoordinatorExecutionID, "")
	_ = os.Unsetenv(EnvCoordinatorExecutionID)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())
	paths := []string{}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("doc"), Name: "doc"})
		case strings.Contains(r.URL.Path, "/documents/"):
			paths = append(paths, r.URL.EscapedPath())
			name := r.URL.Path[strings.Index(r.URL.Path, "/documents/")+len("/documents/"):]
			if name != "plan.md" && name != "说明/a b.md" {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: "document " + name + " does not exist"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.Document{Path: name, Text: "# Plan\n\nbody\n", SHA256: "x", ExpectedRevision: 7})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)
	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Server.URL = hs.URL
	cfg.Project.Name = "doc"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	oldOut, oldErr := stdout, stderr
	t.Cleanup(func() { stdout, stderr = oldOut, oldErr })
	return func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		stdout, stderr = &out, &errOut
		// An argument error is reported on the process stderr, not on the command's own stream.
		// With --json the result is written by the command layer to the process stdout.
		code, printed, reported := commandtest.Capture(func() int { return commandtest.Run(NewShowCommand(), args...) })
		return code, out.String() + printed, errOut.String() + reported
	}, &paths
}

func TestShowDocumentPrintsOnlyTheDocument(t *testing.T) {
	run, requested := showDocumentFixture(t)
	code, out, errOut := run("--document", "plan.md", "20261116-a-task")
	testassert.False(t, code != 0 || out != "# Plan\n\nbody\n", "code=%d out=%q err=%q", code, out, errOut)
	code, out, errOut = run("--json", "--document", "说明/a b.md", "20261116-a-task")
	var doc api.Document
	testassert.False(t, code != 0 || json.Unmarshal([]byte(out), &doc) != nil || doc.Path != "说明/a b.md" || doc.ExpectedRevision != 7 || doc.Text != "# Plan\n\nbody\n", "code=%d out=%q err=%q", code, out, errOut)
	if len(*requested) != 2 || !strings.HasSuffix((*requested)[1], "/documents/%E8%AF%B4%E6%98%8E/a%20b.md") {
		t.Fatalf("requests=%v", *requested)
	}
}

func TestShowDocumentRejections(t *testing.T) {
	run, _ := showDocumentFixture(t)
	for name, args := range map[string][]string{
		"no value":    {"20261116-a-task", "--document"},
		"given twice": {"--document", "plan.md", "--document", "plan.md", "20261116-a-task"},
		"no task":     {"--document", "plan.md"},
	} {
		code, out, errOut := run(args...)
		testassert.False(t, code != 2 || out != "" || errOut == "", "%s: code=%d out=%q err=%q", name, code, out, errOut)
	}
	if code, out, errOut := run("--document", "missing.md", "20261116-a-task"); code == 0 || out != "" || !strings.Contains(errOut, "missing.md") {
		t.Fatalf("missing document: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestReportWorkerEnv(t *testing.T) {
	resolved := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	attempted := resolved.Add(10 * time.Minute)
	for name, tc := range map[string]struct {
		record  WorkerRecord
		ok      bool
		warning string // a substring of the warning; empty means no warning
	}{
		"older worker":        {record: WorkerRecord{Version: "v"}},
		"first resolution":    {record: WorkerRecord{EnvSource: WorkerEnvScanPath}, ok: true},
		"login shell":         {record: WorkerRecord{EnvSource: WorkerEnvLoginShell, EnvResolvedAt: resolved, EnvAttemptedAt: attempted}, ok: true},
		"scan path":           {record: WorkerRecord{EnvSource: WorkerEnvScanPath, EnvAttemptedAt: attempted, EnvError: "shell timed out"}, ok: true, warning: "did not get the user environment"},
		"inherited":           {record: WorkerRecord{EnvSource: WorkerEnvInherited, EnvAttemptedAt: attempted, EnvError: "shell timed out"}, ok: true, warning: "to the scanned PATH once the host scan is written"},
		"refresh failed":      {record: WorkerRecord{EnvSource: WorkerEnvLoginShell, EnvResolvedAt: resolved, EnvAttemptedAt: attempted, EnvError: "exit status 1"}, ok: true, warning: "last refresh"},
		"snapshot":            {record: WorkerRecord{EnvSource: WorkerEnvSnapshot, EnvAttemptedAt: attempted, EnvError: "shell timed out", EnvSnapshotRecordedAt: resolved, EnvSnapshotCommand: "tui"}, ok: true, warning: "interactive snapshot recorded at " + envTime(resolved) + " by kander tui"},
		"registry refresh ok": {record: WorkerRecord{EnvSource: WorkerEnvUserRegistry, EnvResolvedAt: resolved, EnvAttemptedAt: attempted}, ok: true},
	} {
		t.Run(name, func(t *testing.T) {
			report, ok := ReportWorkerEnv(tc.record)
			testassert.Eq(t, ok, tc.ok, "ok=%v report=%+v", ok, report)
			if !ok {
				return
			}
			testassert.False(t, tc.warning == "" && report.Warning != "" || tc.warning != "" && !strings.Contains(report.Warning, tc.warning), "warning %q, want %q", report.Warning, tc.warning)
			testassert.False(t, tc.record.EnvError != "" && !strings.Contains(report.Warning, tc.record.EnvError), "the warning lacks the error: %q", report.Warning)
			if tc.record.EnvAttemptedAt.IsZero() {
				testassert.False(t, !report.Resolving || !strings.Contains(report.Line, "resolving the user environment"), "first resolution: %+v", report)
				return
			}
			for _, want := range []string{tc.record.EnvSource, envTime(tc.record.EnvResolvedAt), envTime(tc.record.EnvAttemptedAt)} {
				testassert.Contains(t, report.Line, want, "line")
			}
			testassert.False(t, tc.record.EnvSource == WorkerEnvLoginShell && tc.record.EnvError != "" && !strings.Contains(report.Warning, envTime(resolved)), "the hint names the time of the kept environment: %q", report.Warning)
		})
	}
}

// The inherited warning must not send the user to kander doctor again: the worker switches by
// itself once the host scan or the interactive snapshot is written, and the text says that the
// snapshot a terminal run records is used. The texts exist in every language.
func TestWorkerEnvTexts(t *testing.T) {
	ids := []string{"service.worker_env", "service.worker_env_resolving", "service.worker_env_never", "service.worker_env_scan_path",
		"service.worker_env_inherited", "service.worker_env_refresh_failed", "service.worker_env_error", "service.worker_env_snapshot"}
	snapshotWord := map[string]string{"cn": "快照", "en": "snapshot", "ja": "スナップショット"}
	for _, lang := range []string{"cn", "en", "ja"} {
		for _, id := range ids {
			text := i18n.Text(lang, id, "a", "b", "c")
			testassert.CheckFalse(t, text == id || text == "", "%s/%s is missing", lang, id)
		}
		inherited := i18n.Text(lang, "service.worker_env_inherited")
		testassert.CheckFalse(t, strings.Contains(strings.ToLower(inherited), "run kander doctor") || strings.Contains(inherited, "请运行"), "%s inherited text sends the user to doctor: %q", lang, inherited)
		testassert.CheckContains(t, inherited, snapshotWord[lang])
	}
}

func TestDetachedWorkerExecutableHonorsHostHomebrewPolicy(t *testing.T) {
	install.RestoreHostInstallPolicyForTest(t)
	brew := install.BrewKander{Link: "/test-brew/bin/kander"}
	install.SetBrewKanderForTest(t, brew, true)
	got, err := detachedWorkerExecutable()
	testassert.False(t, err != nil || got != brew.Link, "default executable=%q %v", got, err)
	install.SetHostInstallPolicy(install.HostInstallPolicy{IgnoreHomebrewKander: true})
	want, err := os.Executable()
	testassert.NoErr(t, err)
	if got, err := detachedWorkerExecutable(); err != nil || got != want {
		t.Fatalf("host executable=%q %v, want %s", got, err, want)
	}
}

// Without a Homebrew kander, a detached worker runs the package executable of a WinGet kander
// rather than the running binary, as the worker service would.
func TestDetachedWorkerExecutablePrefersWingetKander(t *testing.T) {
	install.RestoreHostInstallPolicyForTest(t)
	install.SetBrewKanderForTest(t, install.BrewKander{}, false)
	root := t.TempDir()
	dir := filepath.Join(root, install.WingetPackageStable+"_Microsoft.Winget.Source_8wekyb3d8bbwe")
	testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	name := "kander"
	if runtime.GOOS == "windows" {
		name = "kander.exe"
	}
	exe := filepath.Join(dir, name)
	testassert.NoErr(t, os.WriteFile(exe, []byte("fake"), 0o755))
	running, err := os.Executable()
	testassert.NoErr(t, err)
	if got, err := detachedWorkerExecutable(); err != nil || got != running {
		t.Fatalf("without WinGet: %q %v, want %s", got, err, running)
	}
	install.SetWingetPackageRootsForTest(t, root)
	if got, err := detachedWorkerExecutable(); err != nil || got != exe {
		t.Fatalf("with WinGet: %q %v, want %s", got, err, exe)
	}
}

func TestWorkerRecordRoundTrips(t *testing.T) {
	home := t.TempDir()
	started := time.Date(2026, 11, 19, 8, 30, 0, 0, time.FixedZone("east", 8*3600))
	want := WorkerRecord{Version: "v2.0.0-dev+abc1234", PID: 4242, Executable: "/usr/local/bin/kander", Handover: true, Managed: true, StartedAt: started}
	testassert.NoErr(t, WriteWorkerRecord(home, want))
	got, state, err := ReadWorkerRecord(home)
	testassert.False(t, err != nil || state != WorkerRecordRecorded, "state %v, error %v", state, err)
	want.Schema, want.StartedAt = 1, started.UTC()
	testassert.DeepEq(t, got, want, "record")
	data := []byte(testkit.ReadFile(t, filepath.Join(home, WorkerRecordName)))
	const text = `{"schema":1,"version":"v2.0.0-dev+abc1234","pid":4242,"executable":"/usr/local/bin/kander","handover":true,"managed":true,"started_at":"2026-11-19T00:30:00Z"}` + "\n"
	testassert.Eq(t, string(data), text, "the file has the seven documented fields in UTC")
}

func TestWorkerRecordReadRules(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		write         bool
		want          WorkerRecordState
		wantVersion   string
	}{
		{name: "no file", want: WorkerRecordMissing},
		{name: "unknown fields are accepted", write: true,
			content: `{"schema":1,"version":"v1","pid":1,"executable":"","handover":false,"started_at":"2026-11-19T00:00:00Z","added_later":{"x":1}}`,
			want:    WorkerRecordRecorded, wantVersion: "v1"},
		{name: "another schema", write: true, content: `{"schema":2,"version":"v1"}`, want: WorkerRecordUnknown},
		{name: "no schema", write: true, content: `{"version":"v1"}`, want: WorkerRecordUnknown},
		{name: "invalid JSON", write: true, content: `{"schema":1,`, want: WorkerRecordUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.write {
				testassert.NoErr(t, os.WriteFile(filepath.Join(home, WorkerRecordName), []byte(tc.content), 0o600))
			}
			got, state, err := ReadWorkerRecord(home)
			testassert.False(t, err != nil || state != tc.want || got.Version != tc.wantVersion, "state %v version %q error %v, want state %v version %q", state, got.Version, err, tc.want, tc.wantVersion)
		})
	}
}

// A worker started at a handover gets the environment of its predecessor's process, never the
// base environment the predecessor resolved: it resolves on its own.
func TestStartedWorkerEnvironmentIsNotTheBaseEnvironment(t *testing.T) {
	process.SetBaseEnvironment([]string{"PATH=/login/bin", "KANDER_UNIQUE_LOGIN_VALUE=login"})
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	for _, entry := range workerCommand(t.TempDir(), "/kander").Env {
		testassert.False(t, strings.HasPrefix(entry, "KANDER_UNIQUE_LOGIN_VALUE=") || entry == "PATH=/login/bin", "%s reached the successor", entry)
	}
}

// takeWorkerLock takes worker.lock of home the way a running worker does and returns its release.
func takeWorkerLock(t *testing.T, home string) func() {
	t.Helper()
	file, err := fs.OpenLockFile(home, filepath.Join(home, WorkerLockName))
	testassert.NoErr(t, err)
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	return func() {
		_ = lock.Unlock()
		_ = file.Close()
	}
}

func TestStopWorkerWithoutAWorkerWritesNothing(t *testing.T) {
	home := t.TempDir()
	stopped, err := StopWorker(t.Context(), home, time.Millisecond, time.Second)
	testassert.False(t, err != nil || stopped, "stopped=%t err=%v", stopped, err)
	for _, name := range []string{WorkerStopName, WorkerLockName} {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(filepath.Join(home, name)))), "%s was created", name)
	}
}

func TestStopWorkerWaitsForTheLock(t *testing.T) {
	home := t.TempDir()
	release := takeWorkerLock(t, home)
	// The holder answers the request the way a worker does: it releases the lock.
	go func() {
		for {
			if _, found, _ := ReadWorkerStopRequest(home); found {
				release()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	stopped, err := StopWorker(t.Context(), home, 5*time.Millisecond, 5*time.Second)
	testassert.False(t, err != nil || !stopped, "stopped=%t err=%v", stopped, err)
	if _, found, err := ReadWorkerStopRequest(home); err != nil || found {
		t.Fatalf("the request stays after the lock was freed: found=%t err=%v", found, err)
	}
}

func TestStopWorkerTimesOutAndKeepsTheRequest(t *testing.T) {
	home := t.TempDir()
	release := takeWorkerLock(t, home)
	defer release()
	_, err := StopWorker(t.Context(), home, 5*time.Millisecond, 50*time.Millisecond)
	testassert.ErrIs(t, err, ErrWorkerStopTimeout)
	_, found, err := ReadWorkerStopRequest(home)
	testassert.False(t, err != nil || !found, "the request is gone after a timeout: found=%t err=%v", found, err)
}

// holdWorkerLock stands in for a running worker: it holds worker.lock until
// the test ends.
func holdWorkerLock(t *testing.T, home string) {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(home, 0o700))
	file, err := fs.OpenLockFile(home, filepath.Join(home, WorkerLockName))
	testassert.NoErr(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lock, err := fs.LockExclusiveContext(ctx, file)
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = lock.Unlock(); _ = file.Close() })
}

func englishText(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
}

func writeRecord(t *testing.T, home string, r WorkerRecord) {
	t.Helper()
	if r.StartedAt.IsZero() {
		r.StartedAt = time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)
	}
	testassert.NoErr(t, WriteWorkerRecord(home, r))
}

func TestEnsureWorkerStartsNoticeFreeWhenNoWorkerHoldsTheLock(t *testing.T) {
	englishText(t)
	home := t.TempDir()
	// A record that an earlier worker left must not be read: the worker that
	// starts now is this binary.
	writeRecord(t, home, WorkerRecord{Version: "v-stale", PID: 9, Handover: true})
	self, err := os.Executable()
	testassert.NoErr(t, err)
	var started []string
	notice, err := ensureWorker(home, func(h, executable string) error {
		started = append(started, h, executable)
		return nil
	})
	testassert.False(t, err != nil || notice != "", "notice %q, error %v", notice, err)
	testassert.False(t, len(started) != 2 || started[0] != home || started[1] != self, "one start of this binary for the home: %v", started)
}

// A command that claims inside a test binary reaches EnsureWorkerChecked with
// no injected starter: it must not start the test binary as a worker.
func TestEnsureWorkerStartsNothingInATestBinary(t *testing.T) {
	testassert.False(t, workerStarterInjected.Load(), "another test left the worker starter injected")
	home := filepath.Join(t.TempDir(), "client")
	testassert.NoErr(t, ensureHome(home))
	notice, err := EnsureWorkerChecked(home)
	testassert.False(t, err != nil || notice != "", "notice %q, error %v", notice, err)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(home, "worker.log")))), "worker.log")
	held, err := WorkerHeld(home)
	testassert.False(t, err != nil || held, "held %v, error %v", held, err)
}

// Without a worker service, the detached worker runs the Homebrew link when this host has a
// Homebrew kander, never the other binary that asked for it.
func TestEnsureWorkerStartsTheHomebrewKander(t *testing.T) {
	englishText(t)
	home := t.TempDir()
	const link = "/home/linuxbrew/.linuxbrew/bin/kander"
	install.SetBrewKanderForTest(t, install.BrewKander{Link: link, Formula: install.BrewFormulaBeta, Version: "2.0.0-beta.4"}, true)
	var started []string
	testassert.NoErr(t, testassert.ErrOf(ensureWorker(home, func(h, executable string) error { started = append(started, executable); return nil })))
	testassert.False(t, len(started) != 1 || started[0] != link, "started %v, want %s", started, link)
}

func TestEnsureWorkerNoticeForARunningWorker(t *testing.T) {
	englishText(t)
	self, err := os.Executable()
	testassert.NoErr(t, err)
	const other = "/elsewhere/kander"
	for _, tc := range []struct {
		name     string
		record   *WorkerRecord
		raw      string
		contains []string
		absent   []string
	}{
		{name: "the same version", record: &WorkerRecord{Version: version.String(), PID: 11, Executable: other, Handover: true}},
		{name: "another version at this path with handover",
			record: &WorkerRecord{Version: "v9.9.9", PID: 4711, Executable: self, Handover: true},
			contains: []string{"kander v9.9.9", "kander " + version.String(), "pid 4711", self,
				"hands over to this binary on its next round", "after a minute, stop process 4711", "Until the next kander start, server claim or kander coordinator claim starts a worker"},
			absent: []string{"does not hand over"}},
		{name: "another version at another path",
			record: &WorkerRecord{Version: "v9.9.9", PID: 4711, Executable: other, Handover: true},
			contains: []string{"kander v9.9.9", "kander " + version.String(), "pid 4711", other, self,
				"does not hand over to this binary", "Stop process 4711", "the worker started next runs this binary", "Until the next kander start, server claim or kander coordinator claim starts a worker"},
			absent: []string{"on its next round"}},
		{name: "another version without handover at this path",
			record:   &WorkerRecord{Version: "v9.9.9", PID: 4711, Executable: self, Handover: false},
			contains: []string{"does not hand over to this binary", "Stop process 4711", "Until the next kander start, server claim or kander coordinator claim starts a worker"},
			absent:   []string{"on its next round"}},
		{name: "no record", contains: []string{"no version record", "older worker", "Until the next kander start, server claim or kander coordinator claim starts a worker"}},
		{name: "a record of another schema", raw: `{"schema":2,"version":"v9"}`},
		{name: "a record that is not JSON", raw: `not json`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			holdWorkerLock(t, home)
			switch {
			case tc.record != nil:
				writeRecord(t, home, *tc.record)
			case tc.raw != "":
				testassert.NoErr(t, os.WriteFile(filepath.Join(home, WorkerRecordName), []byte(tc.raw), 0o600))
			}
			notice, err := ensureWorker(home, func(string, string) error {
				t.Fatal("a running worker is not started again")
				return nil
			})
			testassert.NoErr(t, err)
			testassert.False(t, len(tc.contains) == 0 && notice != "", "no notice expected, got %q", notice)
			for _, want := range tc.contains {
				testassert.CheckContains(t, notice, want, "notice lacks")
			}
			for _, bad := range tc.absent {
				testassert.CheckNotContains(t, notice, bad, "notice must not contain")
			}
		})
	}
}

func TestInspectWorkerReadsWithoutCreatingAnything(t *testing.T) {
	t.Run("no client directory", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "client")
		status, err := InspectWorker(home)
		testassert.False(t, err != nil || status.Run != WorkerNoHome, "status %+v, error %v", status, err)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(home))), "the client directory must not be created")
	})
	t.Run("no lock file", func(t *testing.T) {
		home := t.TempDir()
		status, err := InspectWorker(home)
		testassert.False(t, err != nil || status.Run != WorkerStopped, "status %+v, error %v", status, err)
		entries, _ := os.ReadDir(home)
		testassert.False(t, len(entries) != 0, "the client directory stays empty: %v", entries)
	})
	t.Run("lock file without a holder", func(t *testing.T) {
		home := t.TempDir()
		writeRecord(t, home, WorkerRecord{Version: "v-stale", PID: 5})
		testassert.NoErr(t, os.WriteFile(filepath.Join(home, WorkerLockName), nil, 0o600))
		status, err := InspectWorker(home)
		testassert.False(t, err != nil || status.Run != WorkerStopped || status.Record.Version != "", "a record is only read while a worker holds the lock: %+v, error %v", status, err)
	})
	t.Run("held", func(t *testing.T) {
		home := t.TempDir()
		holdWorkerLock(t, home)
		writeRecord(t, home, WorkerRecord{Version: "v9.9.9", PID: 77})
		status, err := InspectWorker(home)
		testassert.False(t, err != nil || status.Run != WorkerRunning || status.RecordState != WorkerRecordRecorded || status.Record.PID != 77, "status %+v, error %v", status, err)
		testassert.Eq(t, status.Finding("v9.9.9"), WorkerFindingNone, "the same version has no finding")
		testassert.Eq(t, status.Finding("v1"), WorkerFindingMismatch, "another version is a mismatch")
	})
}

// The window between "the lock file exists" and "the lock file is opened" is
// microseconds wide, so this test covers it only by chance. The deterministic
// evidence is that InspectWorker has no path that creates the lock file.
func TestInspectWorkerNeverCreatesTheLockFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("a Windows handle does not share DELETE, so the concurrent remove fails by design")
	}
	home := t.TempDir()
	lockPath := filepath.Join(home, WorkerLockName)
	testassert.NoErr(t, os.WriteFile(lockPath, nil, 0o600))
	stop := make(chan struct{})
	inspected := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				inspected <- nil
				return
			default:
			}
			if status, err := InspectWorker(home); err != nil || status.Run != WorkerStopped {
				inspected <- fmt.Errorf("status %+v, error %v", status, err)
				return
			}
		}
	}()
	time.Sleep(5 * time.Millisecond)
	testassert.NoErr(t, os.Remove(lockPath))
	time.Sleep(20 * time.Millisecond)
	close(stop)
	testassert.NoErr(t, <-inspected)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(lockPath))), "the probe must not bring the lock file back")
}

// Runs on every platform; the name keeps it in the Windows CI step that runs
// only TestWindows* of this package.
func TestWindowsInspectWorkerSeesAHeldLock(t *testing.T) {
	home := t.TempDir()
	file, err := fs.OpenLockFile(home, filepath.Join(home, WorkerLockName))
	testassert.NoErr(t, err)
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	writeRecord(t, home, WorkerRecord{Version: "v9.9.9", PID: 41})
	status, err := InspectWorker(home)
	testassert.False(t, err != nil || status.Run != WorkerRunning || status.RecordState != WorkerRecordRecorded || status.Record.PID != 41, "a held lock is a running worker with its record: %+v, error %v", status, err)
	testassert.NoErr(t, lock.Unlock())
	status, err = InspectWorker(home)
	testassert.False(t, err != nil || status.Run != WorkerStopped, "a released lock is a stopped worker: %+v, error %v", status, err)
}

func TestSamePathCleansAndRejectsEmptyPaths(t *testing.T) {
	testassert.True(t, samePath("/a/b/../kander", "/a/kander"), "paths are cleaned before the comparison")
	testassert.False(t, samePath("/a/kander", "/b/kander"), "different paths do not match")
	got, want := samePath("/Opt/Kander", "/opt/kander"), runtime.GOOS == "windows"
	testassert.False(t, got != want, "paths that differ only in case match on Windows only: got %v", got)
	testassert.False(t, samePath("", "") || samePath("", "/a"), "an empty path never matches")
}
