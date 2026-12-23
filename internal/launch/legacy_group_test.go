package launch

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func setupLegacyGroupCLIEnv(t *testing.T) (*server.Server, *httptest.Server, *client.Project, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	dataDir := filepath.Join(t.TempDir(), "data")
	s, err := server.Open(server.Options{DataDir: dataDir})
	testassert.NoErr(t, err)
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); testassert.NoErr(t, s.Close()) })

	c, err := client.New(h.URL, "cli-test-host")
	testassert.NoErr(t, err)
	info, err := c.Register(t.Context(), "demo", "")
	testassert.NoErr(t, err)

	repo := t.TempDir()
	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	testassert.NoErr(t, testassert.ErrOf(config.UpdateAt(cfgPath, func(cfg *config.Config) error {
		cfg.WelcomeComplete = true
		cfg.Server.URL = h.URL
		return nil
	})))
	t.Setenv(config.EnvConfig, cfgPath)
	overlay := filepath.Join(repo, ".kander-config.json")
	testassert.NoErr(t, os.WriteFile(overlay, []byte(`{"server":{"url":"`+h.URL+`"},"project":{"id":"`+info.ID+`","name":"demo"}}`+"\n"), 0o600))
	t.Chdir(repo)
	return s, h, c.Project(info.ID), dataDir
}

func seedV1Board(t *testing.T, s *server.Server, files map[string]string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "kanban")
	for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(src, state), 0o700))
	}
	for rel, body := range files {
		p := filepath.Join(src, filepath.FromSlash(rel))
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(p), 0o700))
		testassert.NoErr(t, os.WriteFile(p, []byte(body), 0o600))
	}
	_, err := s.Import("demo", "", src)
	testassert.NoErr(t, err)
}

func legacyCLISpec(title, group, state, result, prereq string) string {
	var b strings.Builder
	b.WriteString("# " + title + "\n\n- TYPE: Feature\n- SIZE: small\n")
	if group != "" {
		b.WriteString("- TASK_GROUP: " + group + "\n")
	} else {
		b.WriteString("- TASK_GROUP:\n")
	}
	b.WriteString("- LANGUAGE: en\n- CREATED_AT: 2026-12-19 10:00\n- OWNER: codex\n- SESSION:\n- WINDOW:\n- STARTED_AT:\n- FINISHED_AT:\n- TASK_BRANCH:\n- RESULT: " + result + "\n\n")
	b.WriteString("## GOAL\n\nGoal.\n\n## USER_DECISIONS\n\nN/A\n\n## EXPECTED_OUTCOME\n\nDone.\n\n## ACCEPTANCE_CRITERIA\n\n")
	if state == "done" {
		b.WriteString("- [x] Done\n\n")
	} else {
		b.WriteString("- [ ] Done\n\n")
	}
	b.WriteString("## THREAT_MODEL\n\nN/A\n\n## OUT_OF_SCOPE\n\nNone.\n\n## DISCUSSION\n\n")
	if prereq != "" {
		b.WriteString("```text\nPREREQUISITES: " + prereq + "\n```\n\n")
	}
	b.WriteString("SELF_REVIEW: passed\n")
	if group != "" {
		b.WriteString("CARD_REVIEW: passed\n")
	}
	b.WriteString("\n## IMPLEMENTATION\n\nRecorded.\n\n## SUMMARY\n\nDone.\n")
	return b.String()
}

func TestStartAndPickLegacyGroupCardSharePromptWithoutMutating(t *testing.T) {
	s, _, proj, _ := setupLegacyGroupCLIEnv(t)
	group := "20261219-cli-legacy-group"
	backlogID := "20261219-cli-backlog-task"
	todoID := "20261219-cli-todo-task"
	seedV1Board(t, s, map[string]string{
		"backlog/" + backlogID + "/spec.md": legacyCLISpec("Backlog member", group, "backlog", "", ""),
		"todo/" + todoID + "/spec.md":       legacyCLISpec("Todo member", group, "todo", "", ""),
	})

	wantPrompt := config.LegacyGroupConversionPrompt("", "demo", []string{group})

	beforeBacklog, err := proj.Show(t.Context(), backlogID)
	testassert.NoErr(t, err)
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(remote.NewPickCommand(), backlogID)
	})
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, stderr, wantPrompt)
	afterBacklog, err := proj.Show(t.Context(), backlogID)
	testassert.NoErr(t, err)
	testassert.Eq(t, afterBacklog.State, beforeBacklog.State)
	testassert.Eq(t, afterBacklog.Revision, beforeBacklog.Revision)

	beforeTodo, err := proj.Show(t.Context(), todoID)
	testassert.NoErr(t, err)
	code, _, stderr = commandtest.Capture(func() int {
		return commandtest.Run(NewStartCommand(), todoID)
	})
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, stderr, wantPrompt)
	afterTodo, err := proj.Show(t.Context(), todoID)
	testassert.NoErr(t, err)
	testassert.Eq(t, afterTodo.State, beforeTodo.State)
	testassert.Eq(t, afterTodo.Revision, beforeTodo.Revision)
}

func TestStartOrdinaryCardWithCompletedAndUnfinishedGroupPrerequisite(t *testing.T) {
	s, _, proj, _ := setupLegacyGroupCLIEnv(t)
	doneGroup := "20261219-cli-done-group"
	openGroup := "20261219-cli-open-group"
	openMember := "20261219-open-m1-task"
	ordDoneRef := "20261219-ord-done-ref-task"
	ordOpenRef := "20261219-ord-open-ref-task"

	seedV1Board(t, s, map[string]string{
		"done/20261219-done-m1-task/spec.md": legacyCLISpec("Done m1", doneGroup, "done", "completed", ""),
		"todo/" + openMember + "/spec.md":    legacyCLISpec("Open m1", openGroup, "todo", "", ""),
		"todo/" + ordDoneRef + "/spec.md":    legacyCLISpec("Ord done ref", "", "todo", "", doneGroup),
		"todo/" + ordOpenRef + "/spec.md":    legacyCLISpec("Ord open ref", "", "todo", "", openGroup),
	})

	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	session, err := remote.OpenWith(t.Context(), cfg, cwd, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)

	doneTask, err := proj.Show(t.Context(), ordDoneRef)
	testassert.NoErr(t, err)
	_, err = session.VerifyStandalonePrerequisites(t.Context(), cwd, cfg, doneTask)
	testassert.NoErr(t, err, "completed group prerequisite should pass verification")

	openTask, err := proj.Show(t.Context(), ordOpenRef)
	testassert.NoErr(t, err)
	_, err = session.VerifyStandalonePrerequisites(t.Context(), cwd, cfg, openTask)
	testassert.Err(t, err)
	wantPrompt := config.LegacyGroupConversionPrompt("", "demo", []string{openGroup})
	testassert.Contains(t, err.Error(), openMember)
	testassert.Contains(t, err.Error(), wantPrompt)
	testassert.True(t, board.IsLegacyGroupCard(legacyCLISpec("Open m1", openGroup, "todo", "", "")))
}
