package server

import (
	"errors"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRemovalRegistryBoundary(t *testing.T) {
	dir := FastTempDir(t)
	s, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)
	testassert.NoErr(t, s.Close())
	_, sealed, err := readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.True(t, sealed)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{"projects":[]}`), 0600))
	upgraded, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)
	testassert.NoErr(t, upgraded.Close())
	_, sealed, err = readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.True(t, sealed)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{"projects":[],"unknown":1}`), 0600))
	if old, err := Open(Options{DataDir: dir}); err == nil {
		old.Close()
		t.Fatal("sealed an unreadable registry")
	}
	report, err := runRetirement(t.Context(), dir, false, false)
	testassert.Err(t, err)
	testassert.False(t, report.Sealed)
	testassert.NoErr(t, writeRegistryState(dir, registry{}, true))
	testassert.NoErr(t, os.Remove(filepath.Join(dir, "projects.json")))
	if old, err := Open(Options{DataDir: dir}); err == nil {
		old.Close()
		t.Fatal("reinitialized existing server without a registry")
	}
}

func TestAutoSealKeepsAnUnreadableProjectIsolated(t *testing.T) {
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	prepareTodo(t, h.URL)
	h.Close()
	testassert.NoErr(t, s.Close())
	reg, sealed, err := readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.True(t, sealed && len(reg.Projects) == 1)
	testassert.NoErr(t, writeRegistryState(dir, reg, false))
	store := projectBoardPath(dir, reg.Projects[0].Name)
	testassert.NoErr(t, os.WriteFile(store, []byte("not a database"), 0o600))
	opened, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)
	defer opened.Close()
	_, sealed, err = readRegistryState(dir)
	testassert.NoErr(t, err)
	testassert.True(t, sealed)
	_, err = opened.project(reg.Projects[0].ID)
	testassert.True(t, api.IsCode(err, api.CodeNotReady), "unreadable project: %v", err)
}

func TestUnopenedProjectErrorNamesTheCauseAndTheNextSteps(t *testing.T) {
	retired := &unopenedProject{info: api.Project{Name: "qp"}, err: errors.New("board_rejected: 20261217-qp-port-audio-task: " + config.Text("board.groups_retired"))}
	got := unopenedProjectError(retired).Message
	for _, want := range []string{"card 20261217-qp-port-audio-task", "kander server restart", "kander show 20261217-qp-port-audio-task"} {
		testassert.True(t, strings.Contains(got, want), "missing %q in %q", want, got)
	}
	other := &unopenedProject{info: api.Project{Name: "qp"}, err: errors.New("disk I/O error")}
	got = unopenedProjectError(other).Message
	for _, want := range []string{"disk I/O error", "kander server status", "server.log", "kander server restart"} {
		testassert.True(t, strings.Contains(got, want), "missing %q in %q", want, got)
	}
}
