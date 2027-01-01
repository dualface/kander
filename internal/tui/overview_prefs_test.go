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

func TestOverviewPrefsIOFailureWithAutoRestartBanner(t *testing.T) {
	preserveLanguageSelection(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})

	home := t.TempDir()
	prefsPath := filepath.Join(home, overviewPrefsFileName)
	testassert.NoErr(t, os.WriteFile(prefsPath, []byte(`{"schema":1,"sort":"in_flight","pinned":[]}`+"\n"), 0o600))

	app, _ := newAutoRestartTestApp(t, autoRestartConfig{
		ClientHome:     home,
		RunningVersion: "2.1.0",
		Mode:           autoRestartModeExec,
	})
	app.autoRestart.ready = &readyRestart{
		Executable:    filepath.Join(home, "kander"),
		TargetVersion: "2.1.1",
	}
	failWrite := true
	app.ReadOverviewPrefs = func() ([]byte, bool, error) {
		return fs.ReadRegularFileIfExists(home, prefsPath)
	}
	app.WriteOverviewPrefs = func(data []byte) error {
		if failWrite {
			return &os.PathError{
				Op:   "write",
				Path: "/home/alice/.config/kander/tui-projects.json.tmp",
				Err:  errors.New("no space left on device"),
			}
		}
		return fs.WriteBytesAtomicInherited(home, prefsPath, data, true)
	}
	app.openOverview()
	app.Overview.hasSnapshot = true
	app.Overview.loading = false
	app.Overview.snapshot = OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-1", Name: "alpha", Current: true},
			{ID: "p-2", Name: "beta"},
		},
	}
	app.Overview.selected = 0
	app.Overview.selectedID = "p-1"

	app.HandleKey("s")

	app.Width, app.Height = 52, 16
	footer52 := lastViewLine(app.View())
	testassert.Eq(t, displayWidth(footer52), 52, "width=52 footer=%q", footer52)
	testassert.Contains(t, footer52, "Save failed: no space left on device", "width=52 footer=%q", footer52)
	testassert.Contains(t, footer52, "↻ v2.1.1", "width=52 footer=%q", footer52)

	app.Width, app.Height = 32, 16
	footer32 := lastViewLine(app.View())
	testassert.Eq(t, displayWidth(footer32), 32, "width=32 footer=%q", footer32)
	testassert.Contains(t, footer32, "no space left on device", "width=32 footer=%q", footer32)
	testassert.NotContains(t, footer32, "↻ v2.1.1", "width=32 footer=%q", footer32)

	app.Width, app.Height = 20, 16
	footer20 := lastViewLine(app.View())
	testassert.Eq(t, displayWidth(footer20), 20, "width=20 footer=%q", footer20)
	testassert.NotContains(t, footer20, "↻ v2.1.1", "width=20 footer=%q", footer20)
	testassert.Contains(t, footer20, "no space", "width=20 footer=%q", footer20)

	failWrite = false
	app.HandleKey("s")
	app.Width, app.Height = 52, 16
	footerCleared := lastViewLine(app.View())
	testassert.Eq(t, displayWidth(footerCleared), 52, "cleared footer=%q", footerCleared)
	testassert.Contains(t, footerCleared, "↻ v2.1.1", "banner must return once notice clears: %q", footerCleared)
}

func TestOverviewOtherNoticesWithAutoRestartBanner(t *testing.T) {
	preserveLanguageSelection(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})

	home := t.TempDir()
	app, _ := newAutoRestartTestApp(t, autoRestartConfig{
		ClientHome:     home,
		RunningVersion: "2.1.0",
		Mode:           autoRestartModeExec,
	})
	app.autoRestart.ready = &readyRestart{
		Executable:    filepath.Join(home, "kander"),
		TargetVersion: "2.1.1",
	}
	app.openOverview()
	app.Overview.hasSnapshot = true
	app.Overview.loading = false
	app.Overview.snapshot = OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects:    []OverviewProject{{ID: "p-1", Name: "alpha", Current: true}},
	}
	app.Overview.selected = 0
	app.Overview.selectedID = "p-1"

	app.applyOverviewPrefsSaveError(errOverviewPrefsSchemaUnsupported)
	app.Width, app.Height = 40, 16
	schemaFooter := lastViewLine(app.View())
	testassert.Eq(t, displayWidth(schemaFooter), 40, "schema footer=%q", schemaFooter)
	testassert.Contains(t, schemaFooter, config.Text("tui.overview_prefs_schema_unsupported_short"), "schema footer=%q", schemaFooter)
	testassert.Contains(t, schemaFooter, "↻ v2.1.1", "schema footer=%q", schemaFooter)
	testassert.NotContains(t, schemaFooter, "Save failed:", "schema footer must not add save-failed prefix: %q", schemaFooter)

	app.setOverviewNotice("Project beta is no longer in the server project list.", "")
	app.Width, app.Height = 66, 16
	plainWithShort := lastViewLine(app.View())
	testassert.Eq(t, displayWidth(plainWithShort), 66, "plain notice with short banner=%q", plainWithShort)
	testassert.Contains(t, plainWithShort, "Project beta is no longer in the server project list.", "footer=%q", plainWithShort)
	testassert.Contains(t, plainWithShort, "↻ v2.1.1", "footer=%q", plainWithShort)

	app.Width, app.Height = 56, 16
	plainOnly := lastViewLine(app.View())
	testassert.Eq(t, displayWidth(plainOnly), 56, "plain notice only=%q", plainOnly)
	testassert.Contains(t, plainOnly, "Project beta is no longer in the server project list.", "footer=%q", plainOnly)
	testassert.NotContains(t, plainOnly, "↻ v2.1.1", "footer=%q", plainOnly)
}
