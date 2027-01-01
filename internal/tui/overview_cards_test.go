package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestOverviewGridColumnsAtWidths98_80_44(t *testing.T) {
	testassert.Eq(t, overviewGridColumns(98), 3, "width 98 must fit 3 cards per row")
	testassert.Eq(t, overviewGridColumns(80), 2, "width 80 must fit 2 cards per row")
	testassert.Eq(t, overviewGridColumns(44), 1, "width 44 must fit 1 card per row")
	testassert.Eq(t, overviewGridColumns(20), 1, "narrow width must still fit at least 1 card per row")

	projects := []OverviewProject{
		{ID: "p1", Name: "alpha"},
		{ID: "p2", Name: "beta"},
		{ID: "p3", Name: "gamma"},
		{ID: "p4", Name: "delta"},
	}
	for _, tc := range []struct {
		width int
		cols  int
	}{
		{98, 3},
		{80, 2},
		{44, 1},
	} {
		grid := buildOverviewGrid(projects, defaultOverviewPrefs(), tc.width)
		testassert.Eq(t, grid.cols, tc.cols)
		testassert.Eq(t, len(grid.cardRows[0]), tc.cols)
		for _, card := range grid.cards {
			testassert.True(t, card.width >= overviewCardMinWidth, "width=%d card width=%d < %d", tc.width, card.width, overviewCardMinWidth)
			testassert.Eq(t, card.height, overviewCardHeight)
		}
		if tc.cols > 1 {
			testassert.Eq(t, grid.cards[1].x-(grid.cards[0].x+grid.cards[0].width), 1, "adjacent cards must have 1-col gap")
		}
	}
}

func TestOverviewCard32ColThreeDigitCountsAcrossFiveLocales(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt:  time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		BacklogCount: 999,
		TodoCount:    888,
		WorkingCount: 777,
		ReviewCount:  666,
		Projects: []OverviewProject{
			{
				ID:           "p1",
				Name:         "demo-proj",
				Current:      true,
				BacklogCount: 999,
				TodoCount:    888,
				WorkingCount: 777,
				ReviewCount:  666,
				BlockedCount: 12,
			},
		},
	}

	for _, lang := range []string{"en", "cn", "tw", "ja", "ko"} {
		app := newOverviewTestApp(t, nil)
		config.BindConfigLanguage(&config.Config{Language: lang})
		app.Context = tuiPageContext()
		app.Width, app.Height = 32, 16
		app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }
		app.HandleKey("p")
		app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)

		rendered := app.View()
		for _, line := range strings.Split(rendered, "\n") {
			testassert.True(t, ansi.StringWidth(line) <= 32, "lang=%s line overflowed 32 cols: %q", lang, ansi.Strip(line))
		}
		plain := ansi.Strip(rendered)
		testassert.Contains(t, plain, "999", "lang=%s must display full 3-digit backlog count", lang)
		testassert.Contains(t, plain, "888", "lang=%s must display full 3-digit todo count", lang)
		testassert.Contains(t, plain, "777", "lang=%s must display full 3-digit working count", lang)
		testassert.Contains(t, plain, "666", "lang=%s must display full 3-digit review count", lang)
		testassert.Contains(t, plain, "!12", "lang=%s must display blocked count", lang)
	}
}

func TestOverviewFourSortModesWithTiesFailuresAndEmpty(t *testing.T) {
	tOld := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	tMid := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	tNew := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	base := []OverviewProject{
		{ID: "p-empty", Name: "aaa-empty"},
		{ID: "p-fail", Name: "bbb-fail", Err: "timeout"},
		{ID: "p-unstarted", Name: "ccc-unstarted", BacklogCount: 5, TodoCount: 2, LastActivity: tNew},
		{ID: "p-tie-b", Name: "ddd-tie-b", WorkingCount: 2, BacklogCount: 1, LastActivity: tOld},
		{ID: "p-tie-a", Name: "ddd-tie-a", WorkingCount: 2, BacklogCount: 1, LastActivity: tOld},
		{ID: "p-in-flight-more-unstarted", Name: "eee-more-unstarted", WorkingCount: 1, ReviewCount: 1, BacklogCount: 4, LastActivity: tMid},
		{ID: "p-top-flight", Name: "fff-top", WorkingCount: 3, LastActivity: tMid},
	}

	orderFor := func(mode overviewSortMode) []string {
		items := append([]OverviewProject(nil), base...)
		sortOverviewProjects(items, overviewPrefs{Sort: mode})
		ids := make([]string, len(items))
		for i, p := range items {
			ids[i] = p.ID
		}
		return ids
	}

	testassert.DeepEq(t, orderFor(overviewSortInFlight), []string{
		"p-top-flight",
		"p-in-flight-more-unstarted",
		"p-tie-a",
		"p-tie-b",
		"p-unstarted",
		"p-fail",
		"p-empty",
	}, "in_flight sort order mismatch")

	testassert.DeepEq(t, orderFor(overviewSortUnstarted), []string{
		"p-unstarted",
		"p-in-flight-more-unstarted",
		"p-tie-a",
		"p-tie-b",
		"p-top-flight",
		"p-fail",
		"p-empty",
	}, "unstarted sort order mismatch")

	testassert.DeepEq(t, orderFor(overviewSortRecent), []string{
		"p-unstarted",
		"p-in-flight-more-unstarted",
		"p-top-flight",
		"p-tie-a",
		"p-tie-b",
		"p-fail",
		"p-empty",
	}, "recent sort order mismatch")

	testassert.DeepEq(t, orderFor(overviewSortName), []string{
		"p-empty",
		"p-fail",
		"p-unstarted",
		"p-tie-a",
		"p-tie-b",
		"p-in-flight-more-unstarted",
		"p-top-flight",
	}, "name sort order mismatch")
}

func TestOverviewRecentActivityUsesAllTaskTimestamps(t *testing.T) {
	now := time.Date(2027, 1, 1, 15, 0, 0, 0, time.UTC)
	src := &stubOverviewSource{
		projects: []api.Project{
			{ID: "p-done-recent", Name: "done-recent"},
			{ID: "p-older-working", Name: "older-working"},
		},
		pages: map[string][]api.TaskList{
			"p-done-recent": {{
				ObservedAt: now,
				Tasks: []api.TaskSummary{
					{TaskID: "t1", State: "done", CreatedAt: "2027-01-01 09:00", CompletedAt: "2027-01-01 14:30"},
				},
			}},
			"p-older-working": {{
				ObservedAt: now,
				Tasks: []api.TaskSummary{
					{TaskID: "t2", State: "working", CreatedAt: "2027-01-01 08:00", StartedAt: "2027-01-01 11:00"},
				},
			}},
		},
	}

	snap, err := loadServerOverview(t.Context(), src, "", "http://127.0.0.1:7979", func() time.Time { return now })
	testassert.NoErr(t, err)
	sortOverviewProjects(snap.Projects, overviewPrefs{Sort: overviewSortRecent})
	testassert.Eq(t, snap.Projects[0].ID, "p-done-recent", "recent activity must consider completed_at of done tasks too")
	testassert.Eq(t, snap.Projects[0].WorkingCount, 0)
	testassert.Eq(t, len(snap.Projects[0].Tasks), 0)
}

func TestOverviewPinGroupsSortCycleAndSortBarClick(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-1", Name: "alpha", WorkingCount: 3},
			{ID: "p-2", Name: "beta", BacklogCount: 5},
			{ID: "p-3", Name: "gamma"},
		},
	}

	app := openOverviewWithSnapshot(t, 98, 24, snap)
	plain := ansi.Strip(app.View())
	testassert.NotContains(t, plain, "Pinned", "no group headers when nothing is pinned")
	testassert.NotContains(t, plain, "Other", "no group headers when nothing is pinned")

	app.HandleKey("right")
	app.HandleKey("right")
	sel, _ := app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p-3")

	app.HandleKey(" ")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p-3", "Space pin must keep the same project selected")
	testassert.Eq(t, app.Overview.selected, 0, "pinned project must move to pinned group at front")

	plain = ansi.Strip(app.View())
	testassert.Contains(t, plain, "Pinned 1")
	testassert.Contains(t, plain, "Other 2")
	testassert.Contains(t, plain, overviewPinnedMarker)

	app.HandleKey(" ")
	sel, _ = app.overviewSelectedProject()
	testassert.Eq(t, sel.ID, "p-3", "Space unpin must keep the same project selected")
	plain = ansi.Strip(app.View())
	testassert.NotContains(t, plain, "Pinned 1")

	app.HandleKey("s")
	testassert.Eq(t, app.overviewPrefs.Sort, overviewSortUnstarted)
	app.HandleKey("s")
	testassert.Eq(t, app.overviewPrefs.Sort, overviewSortRecent)
	app.HandleKey("s")
	testassert.Eq(t, app.overviewPrefs.Sort, overviewSortName)
	app.HandleKey("s")
	testassert.Eq(t, app.overviewPrefs.Sort, overviewSortInFlight)

	_, hits := layoutOverviewSortBar(98, app.overviewPrefs.Sort)
	testassert.Eq(t, len(hits), 4)
	nameHit := hits[3]
	app.HandleMouse(nameHit.start+1, overviewSortRow, mouseBtn1Pressed)
	app.HandleMouse(nameHit.start+1, overviewSortRow, mouseBtn1Released)
	testassert.Eq(t, app.overviewPrefs.Sort, overviewSortName, "clicking sort mode label must select it directly")
}

func TestOverviewGrid2DNavigationShorterRowClamping(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p0", Name: "p0", WorkingCount: 5},
			{ID: "p1", Name: "p1", WorkingCount: 4},
			{ID: "p2", Name: "p2", WorkingCount: 3},
			{ID: "p3", Name: "p3", WorkingCount: 2},
			{ID: "p4", Name: "p4", WorkingCount: 1},
		},
	}

	app := openOverviewWithSnapshot(t, 98, 24, snap)
	grid := app.currentOverviewGrid()
	testassert.Eq(t, grid.cols, 3)
	testassert.Eq(t, len(grid.cardRows), 2)
	testassert.Eq(t, len(grid.cardRows[0]), 3)
	testassert.Eq(t, len(grid.cardRows[1]), 2)

	app.HandleKey("right")
	app.HandleKey("right")
	testassert.Eq(t, app.Overview.selected, 2)

	app.HandleKey("down")
	testassert.Eq(t, app.Overview.selected, 4, "moving down from col 2 to shorter 2-card row must clamp to last card")

	app.HandleKey("down")
	testassert.Eq(t, app.Overview.selected, 4, "down at last row must not wrap")

	app.HandleKey("up")
	testassert.Eq(t, app.Overview.selected, 1, "moving up from col 1 must land on col 1 of upper row")

	app.HandleKey("up")
	testassert.Eq(t, app.Overview.selected, 1, "up at first row must not wrap")

	app.HandleKey("l")
	testassert.Eq(t, app.Overview.selected, 2)
	app.HandleKey("h")
	testassert.Eq(t, app.Overview.selected, 1)
	app.HandleKey("j")
	testassert.Eq(t, app.Overview.selected, 4)
	app.HandleKey("k")
	testassert.Eq(t, app.Overview.selected, 1)
}

func TestOverviewNarrow32ColSortBarClickableAndVisible(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects:    []OverviewProject{{ID: "p1", Name: "alpha"}},
	}

	for _, lang := range []string{"en", "cn", "tw", "ja", "ko"} {
		app := newOverviewTestApp(t, nil)
		config.BindConfigLanguage(&config.Config{Language: lang})
		app.Context = tuiPageContext()
		app.Width, app.Height = 32, 16
		app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snap, nil }
		app.HandleKey("p")
		app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)

		_, hits := layoutOverviewSortBar(32, app.overviewPrefs.Sort)
		testassert.Eq(t, len(hits), 4, "lang=%s must expose all 4 clickable sort options at 32 cols", lang)
		nameHit := hits[3]
		app.HandleMouse(nameHit.start, overviewSortRow, mouseBtn1Pressed)
		app.HandleMouse(nameHit.start, overviewSortRow, mouseBtn1Released)
		testassert.Eq(t, app.overviewPrefs.Sort, overviewSortName, "lang=%s clicking 4th sort option must select name sort", lang)

		sortLine := strings.Split(ansi.Strip(app.View()), "\n")[overviewSortRow]
		testassert.True(t, ansi.StringWidth(sortLine) <= 32, "lang=%s sort line overflowed 32 cols: %q", lang, sortLine)
		testassert.Contains(t, sortLine, "["+overviewSortModeLabel(overviewSortName, true)+"]", "lang=%s active name sort must be highlighted at 32 cols: %q", lang, sortLine)
	}
}

func TestOverviewNarrow32ColSummaryShowsAllCountsAndFailed(t *testing.T) {
	appEn := newOverviewTestApp(t, nil)
	config.BindConfigLanguage(&config.Config{Language: "en"})
	appEn.Context = tuiPageContext()
	appEn.Width, appEn.Height = 32, 16
	appEn.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		return OverviewSnapshot{
			GeneratedAt:  time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
			BacklogCount: 100,
			TodoCount:    100,
			WorkingCount: 100,
			ReviewCount:  100,
			FailedCount:  1,
			Projects: []OverviewProject{
				{ID: "p1", Name: "alpha", BacklogCount: 100, TodoCount: 100, WorkingCount: 100, ReviewCount: 100},
				{ID: "p2", Name: "broken", Err: "timeout"},
			},
		}, nil
	}
	appEn.HandleKey("p")
	appEn.applyWork(runSingleCmd(t, appEn.takePending()).(workMsg).payload)
	summaryEn := strings.Split(ansi.Strip(appEn.View()), "\n")[1]
	testassert.Contains(t, summaryEn, "P2")
	testassert.Contains(t, summaryEn, "B100")
	testassert.Contains(t, summaryEn, "T100")
	testassert.Contains(t, summaryEn, "W100")
	testassert.Contains(t, summaryEn, "R100")
	testassert.Contains(t, summaryEn, "!1")

	appJa := newOverviewTestApp(t, nil)
	config.BindConfigLanguage(&config.Config{Language: "ja"})
	appJa.Context = tuiPageContext()
	appJa.Width, appJa.Height = 32, 16
	appJa.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		return OverviewSnapshot{
			GeneratedAt:  time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
			BacklogCount: 100,
			TodoCount:    100,
			WorkingCount: 100,
			ReviewCount:  100,
			Projects: []OverviewProject{
				{ID: "p1", Name: "alpha", BacklogCount: 100, TodoCount: 100, WorkingCount: 100, ReviewCount: 100},
			},
		}, nil
	}
	appJa.HandleKey("p")
	appJa.applyWork(runSingleCmd(t, appJa.takePending()).(workMsg).payload)
	summaryJa := strings.Split(ansi.Strip(appJa.View()), "\n")[1]
	testassert.Contains(t, summaryJa, "1件")
	testassert.Contains(t, summaryJa, "バ100")
	testassert.Contains(t, summaryJa, "未100")
	testassert.Contains(t, summaryJa, "作100")
	testassert.Contains(t, summaryJa, "レ100")

	projects25 := make([]OverviewProject, 0, 25)
	for i := range 15 {
		projects25 = append(projects25, OverviewProject{
			ID: "p-ok-" + itoa(i), Name: "ok-" + itoa(i),
			BacklogCount: 100, TodoCount: 100, WorkingCount: 100, ReviewCount: 100,
		})
	}
	for i := range 10 {
		projects25 = append(projects25, OverviewProject{
			ID: "p-fail-" + itoa(i), Name: "fail-" + itoa(i), Err: "timeout",
		})
	}
	appJa25 := newOverviewTestApp(t, nil)
	config.BindConfigLanguage(&config.Config{Language: "ja"})
	appJa25.Context = tuiPageContext()
	appJa25.Width, appJa25.Height = 32, 16
	appJa25.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		return OverviewSnapshot{
			GeneratedAt:  time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
			BacklogCount: 1500,
			TodoCount:    1500,
			WorkingCount: 1500,
			ReviewCount:  1500,
			FailedCount:  10,
			Projects:     projects25,
		}, nil
	}
	appJa25.HandleKey("p")
	appJa25.applyWork(runSingleCmd(t, appJa25.takePending()).(workMsg).payload)
	summaryJa25 := strings.Split(ansi.Strip(appJa25.View()), "\n")[1]
	testassert.Contains(t, summaryJa25, "25")
	testassert.Eq(t, strings.Count(summaryJa25, "1500"), 4, "32-col Japanese summary must display all four 1500 totals: %q", summaryJa25)
	testassert.Contains(t, summaryJa25, "!10", "32-col Japanese summary must display failed count !10: %q", summaryJa25)
}

func TestOverviewResizeKeepsSelectedCardVisible(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p1", Name: "first-proj", WorkingCount: 3},
			{ID: "p2", Name: "second-proj", WorkingCount: 2},
			{ID: "p3", Name: "third-proj", WorkingCount: 1},
		},
	}

	app := openOverviewWithSnapshot(t, 98, 10, snap)
	app.HandleKey("right")
	app.HandleKey("right")
	sel, ok := app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.ID, "p3")

	p := program{app: app}
	_, _ = p.Update(tea.WindowSizeMsg{Width: 44, Height: 10})

	sel, ok = app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.Eq(t, sel.ID, "p3", "selected project must remain p3 after shrink")
	grid := app.currentOverviewGrid()
	card := grid.cards[app.Overview.selected]
	bodyH := app.overviewBodyHeight()
	testassert.True(t, card.y >= app.Overview.scroll && card.end() < app.Overview.scroll+bodyH, "selected card must stay fully visible after resize")
	testassert.Contains(t, ansi.Strip(app.View()), "third-proj")
}

func TestOverviewCaseInsensitiveNameTieBreaksDirectlyByID(t *testing.T) {
	ts := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	base := []OverviewProject{
		{ID: "p-0000000000000002", Name: "Golf", BacklogCount: 1, WorkingCount: 1, LastActivity: ts},
		{ID: "p-0000000000000001", Name: "golf", BacklogCount: 1, WorkingCount: 1, LastActivity: ts},
	}

	for _, mode := range overviewSortModes {
		items := append([]OverviewProject(nil), base...)
		sortOverviewProjects(items, overviewPrefs{Sort: mode})
		testassert.Eq(t, items[0].ID, "p-0000000000000001", "mode=%s must break case-folded tie directly by project ID", mode)
		testassert.Eq(t, items[1].ID, "p-0000000000000002", "mode=%s second item mismatch", mode)
	}
}

func TestOverviewFooterNarrowHintsAcrossFiveLocales(t *testing.T) {
	preserveLanguageSelection(t)

	sevenProjects := make([]OverviewProject, 7)
	for i := range sevenProjects {
		sevenProjects[i] = OverviewProject{
			ID:           "p-" + itoa(i+1),
			Name:         "proj-" + itoa(i+1),
			WorkingCount: 7 - i,
		}
	}
	snapMany := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects:    sevenProjects,
	}
	snapOne := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects:    []OverviewProject{{ID: "p-1", Name: "solo", Current: true, WorkingCount: 1}},
	}

	locales := []struct {
		lang    string
		minHint string
	}{
		{lang: "en", minHint: "Enter tasks · p/Esc back"},
		{lang: "cn", minHint: "Enter 任务 · p/Esc 返回"},
		{lang: "tw", minHint: "Enter 任務 · p/Esc 返回"},
		{lang: "ja", minHint: "Enter タスク · p/Esc 戻る"},
		{lang: "ko", minHint: "Enter 작업 · p/Esc 뒤로"},
	}

	for _, loc := range locales {
		t.Run(loc.lang, func(t *testing.T) {
			app44 := openOverviewWithSnapshot(t, 44, 20, snapMany)
			config.BindConfigLanguage(&config.Config{Language: loc.lang})
			app44.Context = tuiPageContext()
			testassert.Eq(t, config.Text("tui.overview_footer_hint_min"), loc.minHint)

			footer44 := lastViewLine(app44.View())
			testassert.Eq(t, displayWidth(footer44), 44, "lang=%s width=44 footer=%q", loc.lang, footer44)
			testassert.Contains(t, footer44, "KANDER", "lang=%s width=44 footer=%q", loc.lang, footer44)
			testassert.Contains(t, footer44, "1-4/7", "lang=%s width=44 footer=%q", loc.lang, footer44)
			testassert.Contains(t, footer44, loc.minHint, "lang=%s width=44 footer=%q", loc.lang, footer44)

			for _, tc := range []struct {
				name string
				snap OverviewSnapshot
			}{
				{name: "with-range", snap: snapMany},
				{name: "no-range", snap: snapOne},
			} {
				app32 := openOverviewWithSnapshot(t, 32, 20, tc.snap)
				config.BindConfigLanguage(&config.Config{Language: loc.lang})
				app32.Context = tuiPageContext()
				footer32 := lastViewLine(app32.View())
				testassert.Eq(t, displayWidth(footer32), 32, "lang=%s %s width=32 footer=%q", loc.lang, tc.name, footer32)
				testassert.Contains(t, footer32, loc.minHint, "lang=%s %s width=32 footer=%q", loc.lang, tc.name, footer32)
			}

			for _, width := range []int{98, 80} {
				appWide := openOverviewWithSnapshot(t, width, 10, snapMany)
				config.BindConfigLanguage(&config.Config{Language: loc.lang})
				appWide.Context = tuiPageContext()
				footerWide := lastViewLine(appWide.View())
				testassert.Eq(t, displayWidth(footerWide), width, "lang=%s width=%d footer=%q", loc.lang, width, footerWide)

				grid := appWide.currentOverviewGrid()
				first, last, ok := grid.visibleCardRange(appWide.Overview.scroll, appWide.overviewBodyHeight())
				testassert.True(t, ok)
				left := " KANDER  " + appWide.Glyphs["vbar"] + "  " + itoa(first) + "-" + itoa(last) + "/7"
				shortRight := config.Text("tui.overview_footer_hint_short") + " "
				want := left + strings.Repeat(" ", width-displayWidth(left)-displayWidth(shortRight)) + shortRight
				testassert.Eq(t, footerWide, want, "lang=%s width=%d must match baseline footer", loc.lang, width)
			}
		})
	}
}

func TestOverviewFooterHintFallbackOrder(t *testing.T) {
	preserveLanguageSelection(t)

	sevenProjects := make([]OverviewProject, 7)
	for i := range sevenProjects {
		sevenProjects[i] = OverviewProject{
			ID:           "p-" + itoa(i+1),
			Name:         "proj-" + itoa(i+1),
			WorkingCount: 7 - i,
		}
	}
	snapMany := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects:    sevenProjects,
	}
	snapOne := OverviewSnapshot{
		GeneratedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Projects:    []OverviewProject{{ID: "p-1", Name: "solo", Current: true, WorkingCount: 1}},
	}

	app := openOverviewWithSnapshot(t, 120, 10, snapMany)
	fullHint := config.Text("tui.overview_footer_hint")
	shortHint := config.Text("tui.overview_footer_hint_short")
	minHint := config.Text("tui.overview_footer_hint_min")

	footer := lastViewLine(app.View())
	testassert.Eq(t, displayWidth(footer), 120)
	testassert.Contains(t, footer, "KANDER")
	testassert.Contains(t, footer, "1-6/7")
	testassert.Contains(t, footer, fullHint)

	app.Width, app.Height = 55, 20
	footer = lastViewLine(app.View())
	testassert.Eq(t, displayWidth(footer), 55)
	testassert.NotContains(t, footer, "KANDER")
	testassert.Contains(t, footer, "1-4/7")
	testassert.Contains(t, footer, shortHint)

	app.Width = 32
	footer = lastViewLine(app.View())
	testassert.Eq(t, displayWidth(footer), 32)
	testassert.NotContains(t, footer, "KANDER")
	testassert.Contains(t, footer, "1-4/7")
	testassert.Contains(t, footer, minHint)

	app.Width = 20
	footer = lastViewLine(app.View())
	testassert.Eq(t, displayWidth(footer), 20)
	testassert.Contains(t, footer, "KANDER")

	appNoRange := openOverviewWithSnapshot(t, 50, 20, snapOne)
	footerNoRange := lastViewLine(appNoRange.View())
	testassert.Eq(t, displayWidth(footerNoRange), 50)
	testassert.NotContains(t, footerNoRange, "KANDER")
	testassert.Contains(t, footerNoRange, shortHint)

	appNoRange.Width = 28
	footerNoRange = lastViewLine(appNoRange.View())
	testassert.Eq(t, displayWidth(footerNoRange), 28)
	testassert.NotContains(t, footerNoRange, "KANDER")
	testassert.Contains(t, footerNoRange, minHint)
}
