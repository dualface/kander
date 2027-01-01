package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func bindTempOverviewPrefs(app *App, dir string) string {
	path := filepath.Join(dir, overviewPrefsFileName)
	app.ReadOverviewPrefs = func() ([]byte, bool, error) {
		return fs.ReadRegularFileIfExists(dir, path)
	}
	app.WriteOverviewPrefs = func(data []byte) error {
		return fs.WriteBytesAtomicInherited(dir, path, data, true)
	}
	return path
}

func TestOverviewPrefsPersistAcrossReopenAndProjectSwitch(t *testing.T) {
	dir := t.TempDir()
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-a", Name: "alpha", Current: true, WorkingCount: 1},
			{ID: "p-b", Name: "beta", LocalRoot: t.TempDir(), BacklogCount: 3},
		},
	}

	app1 := newOverviewTestApp(t, nil)
	prefsPath := bindTempOverviewPrefs(app1, dir)
	app1.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }
	app1.HandleKey("p")
	app1.applyWork(runSingleCmd(t, app1.takePending()).(workMsg).payload)

	app1.HandleKey("s")
	testassert.Eq(t, app1.overviewPrefs.Sort, overviewSortUnstarted)
	app1.HandleKey(" ")
	testassert.True(t, app1.overviewPrefs.isPinned("p-a"))

	raw, err := os.ReadFile(prefsPath)
	testassert.NoErr(t, err)
	var rec overviewPrefsRecord
	testassert.NoErr(t, json.Unmarshal(raw, &rec))
	testassert.Eq(t, rec.Schema, overviewPrefsSchema)
	testassert.Eq(t, rec.Sort, overviewSortUnstarted)
	testassert.DeepEq(t, rec.Pinned, []string{"p-a"})

	app2 := newOverviewTestApp(t, nil)
	bindTempOverviewPrefs(app2, dir)
	app2.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }
	app2.HandleKey("p")
	app2.applyWork(runSingleCmd(t, app2.takePending()).(workMsg).payload)
	testassert.Eq(t, app2.overviewPrefs.Sort, overviewSortUnstarted)
	testassert.True(t, app2.overviewPrefs.isPinned("p-a"))

	app2.resetBoardForProjectSwitch()
	testassert.Eq(t, app2.overviewPrefs.Sort, overviewSortUnstarted, "project switch must keep sort mode")
	testassert.True(t, app2.overviewPrefs.isPinned("p-a"), "project switch must keep pinned projects")
}

func TestOverviewPrefsPreservesUnknownPinnedAndMergesAcrossTerminals(t *testing.T) {
	dir := t.TempDir()
	prefsPath := filepath.Join(dir, overviewPrefsFileName)
	initial := `{"schema":1,"sort":"in_flight","pinned":["p-other-server"]}` + "\n"
	testassert.NoErr(t, os.WriteFile(prefsPath, []byte(initial), 0o600))

	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-1", Name: "alpha"},
			{ID: "p-2", Name: "beta"},
		},
	}

	termA := newOverviewTestApp(t, nil)
	bindTempOverviewPrefs(termA, dir)
	termA.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }
	termA.HandleKey("p")
	termA.applyWork(runSingleCmd(t, termA.takePending()).(workMsg).payload)

	termB := newOverviewTestApp(t, nil)
	bindTempOverviewPrefs(termB, dir)
	termB.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }
	termB.HandleKey("p")
	termB.applyWork(runSingleCmd(t, termB.takePending()).(workMsg).payload)

	termA.HandleKey(" ")
	testassert.True(t, termA.overviewPrefs.isPinned("p-1"))

	termB.HandleKey("right")
	termB.HandleKey(" ")

	raw, err := os.ReadFile(prefsPath)
	testassert.NoErr(t, err)
	var rec overviewPrefsRecord
	testassert.NoErr(t, json.Unmarshal(raw, &rec))
	testassert.DeepEq(t, rec.Pinned, []string{"p-other-server", "p-1", "p-2"}, "merge-on-save must keep unlisted pins and pins saved by another terminal")
}

func TestOverviewPrefsIOFailureKeepsInSessionChangeAndLeavesFileIntact(t *testing.T) {
	dir := t.TempDir()
	prefsPath := filepath.Join(dir, overviewPrefsFileName)
	original := `{"schema":1,"sort":"in_flight","pinned":["p-1"]}` + "\n"
	testassert.NoErr(t, os.WriteFile(prefsPath, []byte(original), 0o600))

	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-1", Name: "alpha"},
			{ID: "p-2", Name: "beta"},
		},
	}

	app := newOverviewTestApp(t, nil)
	app.ReadOverviewPrefs = func() ([]byte, bool, error) {
		return fs.ReadRegularFileIfExists(dir, prefsPath)
	}
	app.WriteOverviewPrefs = func([]byte) error {
		return &os.PathError{
			Op:   "write",
			Path: "/home/alice/.config/kander/tui-projects.json.tmp",
			Err:  errors.New("no space left on device"),
		}
	}
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }

	app.Width, app.Height = 32, 16
	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	app.HandleKey("s")

	testassert.Eq(t, app.overviewPrefs.Sort, overviewSortUnstarted, "in-session sort change must stay active on write failure")
	testassert.Contains(t, ansi.Strip(app.View()), "no space left on device", "32-col footer must display unwrapped OS write failure reason")

	after, err := os.ReadFile(prefsPath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(after), original, "original file must remain unchanged on write failure")

	app.HandleKey("esc")
	app.HandleKey("p")
	testassert.Eq(t, app.overviewPrefs.Sort, overviewSortUnstarted, "reopening overview in same session must keep dirty in-session change")
}

func TestOverviewPrefsInvalidJSONRecoversOnNextSave(t *testing.T) {
	dir := t.TempDir()
	prefsPath := filepath.Join(dir, overviewPrefsFileName)
	testassert.NoErr(t, os.WriteFile(prefsPath, []byte("{not valid json"), 0o600))

	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects:    []OverviewProject{{ID: "p-1", Name: "alpha"}},
	}

	app := newOverviewTestApp(t, nil)
	bindTempOverviewPrefs(app, dir)
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }

	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	testassert.Eq(t, app.overviewPrefs.Sort, overviewSortInFlight)
	testassert.Eq(t, len(app.overviewPrefs.Pinned), 0)

	app.HandleKey("s")
	raw, err := os.ReadFile(prefsPath)
	testassert.NoErr(t, err)
	var rec overviewPrefsRecord
	testassert.NoErr(t, json.Unmarshal(raw, &rec))
	testassert.Eq(t, rec.Schema, overviewPrefsSchema)
	testassert.Eq(t, rec.Sort, overviewSortUnstarted)
}

func TestOverviewPrefsVersionSkewHigherSchemaAndUnknownSort(t *testing.T) {
	dir := t.TempDir()
	prefsPath := filepath.Join(dir, overviewPrefsFileName)
	future := `{"schema":2,"sort":"name","pinned":{"p-0123456789abcdef":true}}` + "\n"
	testassert.NoErr(t, os.WriteFile(prefsPath, []byte(future), 0o600))

	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-1", Name: "alpha"},
			{ID: "p-2", Name: "beta"},
		},
	}

	app := newOverviewTestApp(t, nil)
	bindTempOverviewPrefs(app, dir)
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }

	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	testassert.Eq(t, app.overviewPrefs.Sort, overviewSortInFlight, "unsupported schema must fall back to default sort")
	testassert.Eq(t, len(app.overviewPrefs.Pinned), 0, "unsupported schema must fall back to no pinned projects")

	app.HandleKey("s")
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_prefs_schema_unsupported"))
	after, err := os.ReadFile(prefsPath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(after), future, "unsupported schema file must remain untouched")

	app.Width, app.Height = 32, 16
	app.HandleKey("enter")
	testassert.NotContains(t, ansi.Strip(app.View()), config.Text("tui.overview_prefs_schema_unsupported_short"), "newer unregistered notice must replace old short prefs notice")

	unknownSort := `{"schema":1,"sort":"future_sort","pinned":["p-2"]}` + "\n"
	testassert.NoErr(t, os.WriteFile(prefsPath, []byte(unknownSort), 0o600))

	app2 := newOverviewTestApp(t, nil)
	bindTempOverviewPrefs(app2, dir)
	app2.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }
	app2.HandleKey("p")
	app2.applyWork(runSingleCmd(t, app2.takePending()).(workMsg).payload)
	testassert.Eq(t, app2.overviewPrefs.Sort, overviewSortInFlight, "unknown sort with valid schema must fall back to in_flight")
	testassert.True(t, app2.overviewPrefs.isPinned("p-2"), "unknown sort with valid schema must keep pinned projects")
}
