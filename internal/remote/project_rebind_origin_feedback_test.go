package remote_test

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func extractRecoveryCommand(t *testing.T, text string) string {
	t.Helper()
	const prefix = "kander project rebind --update-origin"
	idx := strings.Index(text, prefix)
	testassert.True(t, idx >= 0, "recovery command not found in %q", text)
	rest := text[idx:]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = rest[:nl]
	}
	for _, stop := range []string{" to ", " again", " if ", "。", "."} {
		if pos := strings.Index(rest, stop); pos >= 0 {
			rest = rest[:pos]
		}
	}
	return strings.TrimSpace(rest)
}

func TestRebindUpdateOriginPostRebindRecheck503(t *testing.T) {
	cases := []struct {
		name      string
		wantCode  string
		respond   func(w http.ResponseWriter)
		jsonMode  bool
		preAlign  bool
		wantMsg   string
		forbidMsg string
	}{
		{
			name:     "aligned origin plain 503 json",
			wantCode: api.CodeInternal,
			respond: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("service unavailable"))
			},
			jsonMode:  true,
			preAlign:  true,
			wantMsg:   "post-rebind verification could not be completed",
			forbidMsg: "updating local Git origin",
		},
		{
			name:     "aligned origin not_ready 503 text",
			wantCode: api.CodeNotReady,
			respond: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotReady, Message: "project reloading"})
			},
			jsonMode:  false,
			preAlign:  true,
			wantMsg:   "post-rebind verification could not be completed",
			forbidMsg: "updating local Git origin",
		},
		{
			name:     "pending origin plain 503 json",
			wantCode: api.CodeInternal,
			respond: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusServiceUnavailable)
			},
			jsonMode:  true,
			preAlign:  false,
			wantMsg:   "pre-write verification could not be completed",
			forbidMsg: "updating local Git origin",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newRebindOriginFixture(t)
			bareOld := f.newBare("old")
			bareNew := f.newBare("new")
			repo := f.newCheckout(bareOld, "golf")
			info := f.bindCheckout(repo, "golf")
			if tc.preAlign {
				testkit.RunGit(t, repo, "remote", "set-url", "origin", bareNew)
			}
			t.Chdir(repo)

			f.resetRequests()
			f.setPostBindGet(func(w http.ResponseWriter, _ *http.Request) bool {
				tc.respond(w)
				return true
			})

			args := []string{"--remote", bareNew, "--update-origin", "--yes"}
			if tc.jsonMode {
				args = append(args, "--json")
			}
			code, out, errOut := runRebindCmd(args...)
			f.setPostBindGet(nil)

			testassert.Eq(t, code, 1, "out=%s err=%s", out, errOut)
			testassert.Eq(t, out, "")
			testassert.NotContains(t, errOut, remote.CodeProjectLocalSyncFailed)
			testassert.NotContains(t, errOut, tc.forbidMsg)

			if tc.jsonMode {
				env := testkit.UnmarshalJSON[struct {
					Error command.Notice `json:"error"`
				}](t, []byte(errOut))
				testassert.Eq(t, env.Error.Code, tc.wantCode)
				testassert.Contains(t, env.Error.Message, "already bound project golf")
				testassert.Contains(t, env.Error.Message, tc.wantMsg)
				testassert.Contains(t, env.Error.Message, "kander project rebind --update-origin")
			} else {
				testassert.Contains(t, errOut, "already bound project golf")
				testassert.Contains(t, errOut, tc.wantMsg)
				testassert.Contains(t, errOut, "kander project rebind --update-origin")
			}

			got, err := f.client.Project(info.ID).Info(t.Context())
			testassert.NoErr(t, err)
			testassert.Eq(t, got.Remote, bareNew)

			f.resetRequests()
			f.setDenied("POST /api/v1/projects/{project}/binding")
			retryArgs := []string{"--update-origin", "--json"}
			if !tc.preAlign {
				retryArgs = append(retryArgs, "--yes")
			}
			code, out, errOut = runRebindCmd(retryArgs...)
			testassert.Eq(t, code, 0, "recovery: %s %s", out, errOut)
			if tc.preAlign {
				testassert.Contains(t, out, `"unchanged":true`)
				testassert.Contains(t, out, `"server_changed":false`)
				testassert.Contains(t, out, `"origin_changed":false`)
			} else {
				testassert.Contains(t, out, `"unchanged":false`)
				testassert.Contains(t, out, `"server_changed":false`)
				testassert.Contains(t, out, `"origin_changed":true`)
			}
			for _, req := range f.snapshotRequests() {
				testassert.False(t, strings.HasPrefix(req, "POST "), "recovery must not resend rebind: %s", req)
			}
			fetch, push, _ := gitOriginURLs(t, repo)
			testassert.Eq(t, fetch, bareNew)
			testassert.Eq(t, push, bareNew)
		})
	}
}

func TestRebindUpdateOriginLocalRecheck503(t *testing.T) {
	f := newRebindOriginFixture(t)
	oldRemote, newRemote := f.newBare("old"), f.newBare("new")
	repo := f.newCheckout(oldRemote, "golf")
	info := f.bindCheckout(repo, "golf")
	t.Chdir(repo)

	var reads atomic.Int32
	f.setPostBindGet(func(w http.ResponseWriter, _ *http.Request) bool {
		if reads.Add(1) == 1 {
			return false
		}
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return true
	})
	_, err := f.client.Project(info.ID).Rebind(t.Context(), client.NewKey(), api.ProjectBindingUpdate{ExpectedRemote: oldRemote, Remote: newRemote})
	testassert.NoErr(t, err)
	f.resetRequests()

	for _, jsonMode := range []bool{false, true} {
		reads.Store(0)
		args := []string{"--update-origin", "--yes"}
		if jsonMode {
			args = append(args, "--json")
		}
		code, out, msg := runRebindCmd(args...)
		testassert.Eq(t, code, 1, "out=%s err=%s", out, msg)
		testassert.Eq(t, out, "")
		if jsonMode {
			env := testkit.UnmarshalJSON[struct {
				Error command.Notice `json:"error"`
			}](t, []byte(msg))
			testassert.Eq(t, env.Error.Code, api.CodeInternal)
			msg = env.Error.Message
		}
		testassert.Contains(t, msg, "service unavailable")
		testassert.Contains(t, msg, "local Git origin was not modified")
		testassert.Contains(t, msg, "kander project rebind --update-origin")
		testassert.NotContains(t, msg, "already bound project")
		fetch, push, _ := gitOriginURLs(t, repo)
		testassert.Eq(t, fetch, oldRemote)
		testassert.Eq(t, push, oldRemote)
	}

	f.setPostBindGet(nil)
	code, _, errOut := runRebindCmd("--update-origin", "--yes")
	testassert.Eq(t, code, 0, errOut)
	fetch, push, _ := gitOriginURLs(t, repo)
	testassert.Eq(t, fetch, newRemote)
	testassert.Eq(t, push, newRemote)
	for _, req := range f.snapshotRequests() {
		testassert.False(t, strings.HasPrefix(req, "POST "), "unexpected server write: %s", req)
	}
}

func TestRebindUpdateOriginRecoveryCommandPathQuoting(t *testing.T) {
	f := newRebindOriginFixture(t)
	bareOld := f.newBare("old")
	bareNew := f.newBare("new")

	spacedDir := filepath.Join(t.TempDir(), "two words", "golf repo")
	testkit.InitGitRepo(t, testkit.WithDir(spacedDir), testkit.WithBranch("main"), testkit.WithInitialCommit("initial"))
	testkit.RunGit(t, spacedDir, "remote", "add", "origin", bareOld)
	testkit.RunGit(t, spacedDir, "push", "-u", "origin", "main")
	f.bindCheckout(spacedDir, "golf")

	outside := t.TempDir()
	t.Chdir(outside)

	lockPath := filepath.Join(spacedDir, ".git", "config.lock")
	f.setOnBinding(func() {
		testkit.WriteFile(t, lockPath, "held")
	})
	code, _, errOut := runRebindCmd("--remote", bareNew, "--update-origin", "--yes", "--json", spacedDir)
	f.setOnBinding(nil)
	testassert.Eq(t, code, 1, errOut)

	env := testkit.UnmarshalJSON[struct {
		Error command.Notice `json:"error"`
	}](t, []byte(errOut))
	testassert.Eq(t, env.Error.Code, remote.CodeProjectLocalSyncFailed)

	recovery := extractRecoveryCommand(t, env.Error.Message)
	if runtime.GOOS == "windows" {
		testassert.Contains(t, recovery, `"`+spacedDir+`"`)
	} else {
		testassert.Contains(t, recovery, "'"+spacedDir+"'")
		argsCmd := strings.TrimPrefix(recovery, "kander ")
		out, err := exec.Command("sh", "-c", `for a in `+argsCmd+`; do printf '%s\0' "$a"; done`).Output()
		testassert.NoErr(t, err, "shell parse %q", recovery)
		tokens := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
		testassert.Len(t, tokens, 4, "tokens=%q", tokens)
		testassert.Eq(t, tokens[0], "project")
		testassert.Eq(t, tokens[1], "rebind")
		testassert.Eq(t, tokens[2], "--update-origin")
		testassert.True(t, remote.SameFilePathTest(tokens[3], spacedDir), "got %q want %q", tokens[3], spacedDir)

		testassert.NoErr(t, os.Remove(lockPath))
		code, outStr, errStr := runRebindCmd("--update-origin", "--yes", "--json", tokens[3])
		testassert.Eq(t, code, 0, "copy-paste recovery failed: %s %s", outStr, errStr)
		fetch, _, _ := gitOriginURLs(t, spacedDir)
		testassert.Eq(t, fetch, bareNew)
	}

	bareThird := f.newBare("third")
	t.Chdir(spacedDir)
	f.setOnBinding(func() {
		testkit.WriteFile(t, lockPath, "held")
	})
	code, _, errOut = runRebindCmd("--remote", bareThird, "--update-origin", "--yes", "--json")
	f.setOnBinding(nil)
	testassert.Eq(t, code, 1, errOut)
	envNoPath := testkit.UnmarshalJSON[struct {
		Error command.Notice `json:"error"`
	}](t, []byte(errOut))
	recoveryNoPath := extractRecoveryCommand(t, envNoPath.Error.Message)
	testassert.Eq(t, recoveryNoPath, "kander project rebind --update-origin")
}

func TestRebindUpdateOriginUnreachableDoesNotAutoStart(t *testing.T) {
	f := newRebindOriginFixture(t)
	bareOld := f.newBare("old")
	repo := f.newUnpushedCheckout(bareOld, "golf")
	testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"http://127.0.0.1:1"},"project":{"name":"golf","id":"`+api.ProjectID("golf")+`"}}`)
	t.Chdir(repo)

	code, _, errOut := runRebindCmd("--update-origin", "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, remote.CodeUnreachable)
}
