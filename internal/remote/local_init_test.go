package remote_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/spf13/cobra"
)

func localInitService(t *testing.T) string {
	t.Helper()
	service, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	httpServer := httptest.NewServer(service.Handler())
	t.Cleanup(httpServer.Close)
	return httpServer.URL
}

func TestLocalInitModes(t *testing.T) {
	for _, tc := range []struct {
		name             string
		origin, explicit bool
	}{{"automatic", false, false}, {"explicit", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			localInitIsolation(t)
			url := localInitService(t)
			localInitClient(t, url, nil)
			repo := localInitRepository(t)
			if !tc.origin {
				localInitGit(t, "-C", repo, "remote", "remove", "origin")
			}
			before := localInitRead(t, filepath.Join(repo, ".git", "config"))
			t.Chdir(repo)
			args := []string{"--json"}
			if tc.explicit {
				args = append(args, "--local")
			}
			code, out, errOut := localInitCommand(remote.NewInitCommand, args...)
			if code != 0 {
				t.Fatalf("init: %d %s %s", code, out, errOut)
			}
			var result struct {
				Binding string `json:"binding"`
				Notices []struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"notices"`
			}
			if err := json.Unmarshal([]byte(out), &result); err != nil || result.Binding != "local" {
				t.Fatalf("result %s: %v", out, err)
			}
			hint := false
			for _, notice := range result.Notices {
				if notice.Code == "project_rules_commit" {
					hint = notice.Message == config.Text("projectrules.init_commit_hint_local")
				}
			}
			if !hint {
				t.Fatalf("local commit notice: %s", out)
			}
			c, _ := client.New(url, "reader")
			info, err := c.ProjectByName(t.Context(), "golf")
			if err != nil || !api.IsLocalRemote(info.Remote) {
				t.Fatalf("project: %+v %v", info, err)
			}
			if before != localInitRead(t, filepath.Join(repo, ".git", "config")) {
				t.Fatal("init edited Git config")
			}
			if !tc.origin {
				localInitGit(t, "-C", repo, "remote", "add", "origin", "https://example.invalid/added.git")
				configWithOrigin := localInitRead(t, filepath.Join(repo, ".git", "config"))
				code, out, errOut = localInitCommand(remote.NewInitCommand, "--json")
				if code != 0 {
					t.Fatalf("init after adding origin: %d %s %s", code, out, errOut)
				}
				after, err := c.ProjectByName(t.Context(), "golf")
				if err != nil || after.Remote != info.Remote {
					t.Fatalf("adding origin changed binding: %+v %v", after, err)
				}
				if localInitRead(t, filepath.Join(repo, ".git", "config")) != configWithOrigin {
					t.Fatal("repeated init edited Git config")
				}
			}
			cfg, err := config.Load(false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := remote.OpenReadOnly(t.Context(), cfg, repo); err != nil {
				t.Fatalf("read-only local: %v", err)
			}
			copy := filepath.Join(t.TempDir(), "copy")
			localInitGit(t, "clone", "-q", repo, copy)
			if _, err := remote.OpenReadOnly(t.Context(), cfg, copy); !api.IsCode(err, api.CodeProjectMismatch) {
				t.Fatalf("read-only copy: %v", err)
			}
		})
	}
}

func TestLocalInitRejectsNonCheckouts(t *testing.T) {
	for _, bare := range []bool{false, true} {
		t.Run(map[bool]string{false: "not-git", true: "bare"}[bare], func(t *testing.T) {
			localInitIsolation(t)
			localInitClient(t, localInitService(t), nil)
			dir := t.TempDir()
			if bare {
				localInitGit(t, "init", "-q", "--bare", dir)
			}
			t.Chdir(dir)
			code, out, errOut := localInitCommand(remote.NewInitCommand, "--local")
			if code != 1 || !strings.Contains(out+errOut, config.Text("remote.local_requires_checkout")) {
				t.Fatalf("init: %d %s %s", code, out, errOut)
			}
		})
	}
}

func TestLocalInitProtocolFive(t *testing.T) {
	localInitIsolation(t)
	posts := 0
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 5, MinProtocol: 5, ServerVersion: version.String()})
			return
		}
		if r.Header.Get(api.HeaderProtocol) != "5" {
			t.Errorf("old server received protocol header %q", r.Header.Get(api.HeaderProtocol))
		}
		if r.Method == http.MethodPost {
			posts++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, key := range []string{"local", "mode"} {
				if _, found := body[key]; found {
					t.Errorf("protocol 5 received %s", key)
				}
			}
		}
		_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("golf"), Name: "golf"})
	}))
	defer old.Close()
	localInitClient(t, old.URL, func(cfg *config.Config) { cfg.Language = "cn" })
	repo := localInitRepository(t)
	localInitGit(t, "-C", repo, "remote", "remove", "origin")
	t.Chdir(repo)
	code, out, errOut := localInitCommand(remote.NewInitCommand, "--local")
	if code != 1 || !strings.Contains(out+errOut, "服务端版本过旧") || posts != 0 {
		t.Fatalf("old explicit: %d %s %s posts=%d", code, out, errOut, posts)
	}
	code, out, errOut = localInitCommand(remote.NewInitCommand)
	if code != 0 || posts != 1 || strings.Contains(out+errOut, config.Text("remote.local_binding_deferred")) {
		t.Fatalf("old implicit: %d %s %s posts=%d", code, out, errOut, posts)
	}
}

func TestLocalInitDeferredAndBindingMismatch(t *testing.T) {
	localInitIsolation(t)
	url := localInitService(t)
	localInitClient(t, url, func(cfg *config.Config) { cfg.Language = "cn" })
	repo := localInitRepository(t)
	localInitGit(t, "-C", repo, "remote", "remove", "origin")
	t.Chdir(repo)
	c, _ := client.New(url, "setup")
	info, err := c.Register(t.Context(), "golf", "")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "busy", Title: "Busy", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\nSELF_REVIEW: PASS\n", 1)
	task, err = p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{ClientID: "setup", ExecutionID: "busy-exec", Owner: "codex", BranchMode: "main-only"}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := localInitCommand(remote.NewInitCommand)
	if code != 0 || !strings.Contains(out+errOut, "暂不绑定") {
		t.Fatalf("deferred: %d %s %s", code, out, errOut)
	}
	if !strings.Contains(errOut, config.Text("projectrules.init_commit_hint_local")) || !strings.Contains(out, config.Text("remote.project_repository_binding", config.Text("remote.rebind_unbound"))) {
		t.Fatalf("deferred hints: %s %s", out, errOut)
	}
	if info, err := c.ProjectByName(t.Context(), "golf"); err != nil || info.Remote != "" {
		t.Fatalf("busy binding changed: %+v %v", info, err)
	}
	// Only init reports automatic deferral.
	cfg, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Open(t.Context(), cfg, repo); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"origin", "local"} {
		name := "bound-" + kind
		req := api.RegisterProject{Name: name, Remote: "https://example.invalid/repo"}
		if kind == "local" {
			req.Remote = ""
			req.Local = api.LocalRemote("other", strings.Repeat("a", 64))
		}
		if _, err := c.RegisterBinding(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		args := []string{"--project", name}
		if kind == "origin" {
			args = append(args, "--local")
		}
		code, out, errOut := localInitCommand(remote.NewInitCommand, args...)
		if code != 1 || !strings.Contains(out+errOut, config.Text("remote.binding_mismatch_"+kind, name)) {
			t.Fatalf("mismatch %s: %d %s %s", kind, code, out, errOut)
		}
	}
}

func TestLocalReadOnlyWithoutClientHome(t *testing.T) {
	localInitIsolation(t)
	url := localInitService(t)
	pc := localInitClient(t, url, nil)
	repo := localInitRepository(t)
	c, _ := client.New(url, "setup")
	if _, err := c.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: api.LocalRemote("setup", strings.Repeat("a", 64))}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := remote.OpenReadOnly(t.Context(), cfg, repo); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pc.home); !os.IsNotExist(err) {
		t.Fatalf("read-only created client home: %v", err)
	}
}

func localInitIsolation(t *testing.T) {
	t.Helper()
	langtest.Preserve(t)
	previousLanguage := config.CLILanguage()
	t.Cleanup(func() {
		if previousLanguage == "" {
			config.ApplyLanguageArgument(nil)
		} else {
			config.ApplyLanguageArgument([]string{"--lang", previousLanguage})
		}
	})
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(config.EnvLang, "en")
	t.Chdir(t.TempDir())
}

func localInitClient(t *testing.T, url string, adjust func(*config.Config)) struct{ home string } {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "client")
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(root, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = url
	cfg.Project.Name = "golf"
	if adjust != nil {
		adjust(cfg)
	}
	t.Setenv(config.EnvLang, cfg.Language)
	config.ApplyLanguageArgument([]string{"--lang", cfg.Language})
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	return struct{ home string }{home}
}

func localInitRepository(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "app")
	localInitGit(t, "init", "-q", repo)
	localInitGit(t, "-C", repo, "remote", "add", "origin", "https://example.invalid/app.git")
	localInitGit(t, "-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "Initial")
	return repo
}

func localInitGit(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func localInitRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func localInitCommand(build func() *cobra.Command, args ...string) (int, string, string) {
	return commandtest.Capture(func() int { return commandtest.Run(build(), args...) })
}
