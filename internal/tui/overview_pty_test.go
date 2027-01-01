//go:build linux

package tui

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func TestServerInFlightOverviewOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := isolatedHome(t)
	workDir := t.TempDir()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{Version: version.String(), DataDir: t.TempDir(), TTL: 10 * time.Second, RenewInterval: time.Second, Logger: logger})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })

	conn, err := client.New(httpServer.URL, "c-0123456789ab-ptyhost")
	testassert.NoErr(t, err)
	_, err = conn.Register(t.Context(), "pty-empty-current", "")
	testassert.NoErr(t, err)
	alphaProj, err := conn.Register(t.Context(), "pty-remote-alpha", "")
	testassert.NoErr(t, err)
	_, err = conn.Register(t.Context(), "pty-remote-idle", "")
	testassert.NoErr(t, err)

	ap := conn.Project(alphaProj.ID)
	createCard := func(slug, title, state string) {
		created, err := ap.NewTask(t.Context(), client.NewKey(), api.NewTask{
			Type: "feature", Slug: slug, Title: title, Language: "en", Difficulty: "standard", Risk: "low", Scale: "S",
		})
		testassert.NoErr(t, err)
		body := strings.ReplaceAll(created.Text, "<FILL_IN>", "Complete contract")
		body = strings.Replace(body, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: pass\n", 1)
		if state == "review" {
			body = strings.Replace(body, "- TASK_BRANCH:", "- TASK_BRANCH: kander-task/"+alphaProj.ID+"/"+created.TaskID+"/g1", 1)
		}
		updated, err := ap.PutDocument(t.Context(), client.NewKey(), created.TaskID, api.Document{
			Path: "spec.md", Text: body, ExpectedRevision: created.Revision,
		}, nil)
		testassert.NoErr(t, err)
		rev := updated.Revision
		todoCard, err := ap.Move(t.Context(), client.NewKey(), created.TaskID, api.Move{State: "todo", ExpectedRevision: &rev}, nil)
		testassert.NoErr(t, err)
		if state == "todo" {
			return
		}
		grant, err := ap.Claim(t.Context(), client.NewKey(), created.TaskID, api.ClaimRequest{ClientID: conn.ClientID(), Owner: "codex", ExecutionID: "pty-exec-" + slug, ExpectedRevision: todoCard.Revision, BranchMode: "main-only"})
		testassert.NoErr(t, err)
		if state == "working" {
			return
		}
		workRev := grant.Task.Revision
		_, err = ap.Move(t.Context(), client.NewKey(), created.TaskID, api.Move{State: "review", ExpectedRevision: &workRev}, &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})
		testassert.NoErr(t, err)
	}
	createCard("pty-work", "PTY remote working item", "working")
	createCard("pty-rev", "PTY remote review item", "review")
	createCard("pty-todo", "PTY remote todo item", "todo")

	cfg := welcomeConfig(func(c *config.Config) {
		c.Language = "en"
		c.Server.URL = httpServer.URL
		c.Project.Name = "pty-empty-current"
	})
	testkit.WriteConfig(t, configPathFromEnv(t, env), cfg)

	session := startPTYAtReply(t, workDir, bin, env, "\x1b]11;rgb:0000/0000/0000\x1b\\", "--lang", "en")
	session.mustWaitForPlain("Welcome to Kander", 12*time.Second, "empty board welcome did not render")

	offset := session.size()
	session.send("p")
	session.mustWaitFrom(offset, "Project Overview", true, 8*time.Second, "overview did not open from empty board")
	session.mustWaitFrom(offset, "pty-remote-alpha", true, 8*time.Second, "remote active project missing")
	session.mustWaitFrom(offset, "pty-remote-idle", true, 8*time.Second, "remote idle project missing")
	session.mustWaitFrom(offset, overviewCurrentMarker+" pty-empty-current", true, 8*time.Second, "current project marker missing")
	session.mustWaitFrom(offset, "[In flight]", true, 8*time.Second, "sort bar missing")

	selectOffset := session.size()
	session.send("l")
	session.mustWaitFrom(selectOffset, "pty-remote-idle", true, 8*time.Second, "selecting next project with l did not re-render")

	narrowOffset := session.size()
	session.resize(16, 48)
	if session.cmd.Process != nil {
		_ = session.cmd.Process.Signal(unix.SIGWINCH)
	}
	createCard("pty-live", "Live refreshed task", "working")
	session.send("r")
	session.mustWaitFrom(narrowOffset, "pty-remote-alpha", true, 8*time.Second, "narrow resized overview did not render")
	session.mustWaitFrom(narrowOffset, "W2", true, 8*time.Second, "manual refresh did not pick up new working count")

	backOffset := session.size()
	session.send("\x1b")
	session.mustWaitFrom(backOffset, "Task Board", true, 8*time.Second, "Esc did not return to board")

	reopenOffset := session.size()
	session.send("p")
	session.mustWaitFrom(reopenOffset, "Project Overview", true, 8*time.Second, "reopening overview failed")
	closeOffset := session.size()
	session.send("p")
	session.mustWaitFrom(closeOffset, "Task Board", true, 8*time.Second, "p did not close overview")

	session.quit(1)
}

func TestServerInFlightOverviewSwitchOnPTY(t *testing.T) {
	bin := buildKander(t)
	home, env := isolatedHome(t)
	clientHome := filepath.Join(home, ".local", "share", "kander", "client")
	env = append(env, remote.EnvClientHome+"="+clientHome)

	dirA := t.TempDir()
	dirB := t.TempDir()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{Version: version.String(), DataDir: t.TempDir(), TTL: 10 * time.Second, RenewInterval: time.Second, Logger: logger})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })

	conn, err := client.New(httpServer.URL, "c-0123456789ab-ptyswitch")
	testassert.NoErr(t, err)
	projA, err := conn.Register(t.Context(), "pty-switch-alpha", "")
	testassert.NoErr(t, err)
	projB, err := conn.Register(t.Context(), "pty-switch-beta", "")
	testassert.NoErr(t, err)
	_, err = conn.Register(t.Context(), "pty-switch-unreg", "")
	testassert.NoErr(t, err)

	_, err = conn.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "alpha-item", Title: "Alpha Board Task", Language: "en", Difficulty: "standard", Risk: "low", Scale: "S",
	})
	testassert.NoErr(t, err)
	_, err = conn.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "beta-backlog", Title: "Beta Backlog Task", Language: "en", Difficulty: "standard", Risk: "low", Scale: "S",
	})
	testassert.NoErr(t, err)
	createdB, err := conn.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "beta-target", Title: "Beta Target Todo", Language: "en", Difficulty: "standard", Risk: "low", Scale: "S",
	})
	testassert.NoErr(t, err)
	bodyB := strings.ReplaceAll(createdB.Text, "<FILL_IN>", "Complete contract")
	bodyB = strings.Replace(bodyB, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: pass\n", 1)
	updatedB, err := conn.Project(projB.ID).PutDocument(t.Context(), client.NewKey(), createdB.TaskID, api.Document{
		Path: "spec.md", Text: bodyB, ExpectedRevision: createdB.Revision,
	}, nil)
	testassert.NoErr(t, err)
	revB := updatedB.Revision
	_, err = conn.Project(projB.ID).Move(t.Context(), client.NewKey(), createdB.TaskID, api.Move{State: "todo", ExpectedRevision: &revB}, nil)
	testassert.NoErr(t, err)

	overlayA := `{"server":{"url":"` + httpServer.URL + `"},"project":{"name":"` + projA.Name + `"}}`
	overlayB := `{"server":{"url":"` + httpServer.URL + `"},"project":{"name":"` + projB.Name + `"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(dirA, config.OverlayFilename), []byte(overlayA), 0o600))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dirB, config.OverlayFilename), []byte(overlayB), 0o600))

	err = remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: httpServer.URL, Project: projA.Name, Root: dirA, RegisteredAt: time.Now().UTC()},
			{ServerURL: httpServer.URL, Project: projB.Name, Root: dirB, RegisteredAt: time.Now().UTC()},
		}
		return nil
	})
	testassert.NoErr(t, err)

	cfg := welcomeConfig(func(c *config.Config) {
		c.Language = "en"
		c.Server.URL = httpServer.URL
		c.Project.Name = projA.Name
	})
	testkit.WriteConfig(t, configPathFromEnv(t, env), cfg)

	session := startPTYAtReply(t, dirA, bin, env, "\x1b]11;rgb:0000/0000/0000\x1b\\", "--lang", "en")
	session.mustWaitForPlain("Alpha Board Task", 12*time.Second, "alpha board did not load")
	session.mustWaitForPlain(projA.Name, 8*time.Second, "alpha project name missing in header")

	overviewOffset := session.size()
	session.send("p")
	session.mustWaitFrom(overviewOffset, "Project Overview", true, 8*time.Second, "overview did not open")
	session.mustWaitFrom(overviewOffset, overviewCurrentMarker+" "+projA.Name, true, 8*time.Second, "alpha current marker missing")
	session.mustWaitFrom(overviewOffset, projB.Name, true, 8*time.Second, "beta panel missing")
	session.mustWaitFrom(overviewOffset, "[Unregistered]", true, 8*time.Second, "unregistered badge missing")

	unregDialogOffset := session.size()
	session.send("l")
	time.Sleep(50 * time.Millisecond)
	session.send("\r")
	session.mustWaitFrom(unregDialogOffset, "pty-switch-unreg · Tasks", true, 8*time.Second, "unregistered project dialog did not open")
	unregHintOffset := session.size()
	session.send("\r")
	session.mustWaitFrom(unregHintOffset, "No local checkout registered for pty-switch-unreg", true, 8*time.Second, "unregistered hint missing on Enter in dialog")

	backToCardsOffset := session.size()
	session.send("\x1b")
	time.Sleep(100 * time.Millisecond)
	session.send("h")
	session.mustWaitFrom(backToCardsOffset, projA.Name, true, 8*time.Second, "Esc did not return from dialog to project cards")

	backToBoardOffset := session.size()
	session.send("\x1b")
	session.mustWaitFrom(backToBoardOffset, "Alpha Board Task", true, 8*time.Second, "second Esc did not return to alpha board")

	reopenOffset := session.size()
	session.send("p")
	session.mustWaitFrom(reopenOffset, "Project Overview", true, 8*time.Second, "reopening overview failed")
	betaDialogOffset := session.size()
	session.send("h")
	time.Sleep(50 * time.Millisecond)
	session.send("\r")
	session.mustWaitFrom(betaDialogOffset, projB.Name+" · Tasks", true, 8*time.Second, "beta task dialog did not open")
	session.mustWaitFrom(betaDialogOffset, "Beta Target Todo", true, 8*time.Second, "beta target task missing in dialog")

	switchOffset := session.size()
	session.send("\r")
	session.mustWaitFrom(switchOffset, "Beta Target Todo", true, 12*time.Second, "Enter in dialog did not switch to beta project board")
	session.mustWaitFrom(switchOffset, projB.Name, true, 8*time.Second, "beta project name missing in header after switch")

	detailOffset := session.size()
	session.send("\r")
	session.mustWaitFrom(detailOffset, createdB.TaskID, true, 8*time.Second, "Enter on switched board did not open focused beta target task detail")

	session.send("q")
	session.quit(1)
}
