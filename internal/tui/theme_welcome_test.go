package tui

import (
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	glamstyles "github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/muesli/termenv"
)

var hexColorPattern = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func TestThemePaletteAnchorsAndHex(t *testing.T) {
	dark := themePalette("dark")
	light := themePalette("light")
	testassert.Eq(t, dark.Bg, "#16181d", "dark Bg=%q", dark.Bg)
	testassert.Eq(t, light.Bg, "#fafafa", "light Bg=%q", light.Bg)
	for _, name := range namedThemeNames() {
		p := themePalette(name)
		assertHexColor(t, name+".Base", p.Base)
		assertHexColor(t, name+".Bg", p.Bg)
		assertHexColor(t, name+".Dim", p.Dim)
		assertHexColor(t, name+".Separator", p.Separator)
		assertHexColor(t, name+".Accent", p.Accent)
		assertHexColor(t, name+".Bar", p.Bar)
		assertHexColor(t, name+".ChromeFg", p.ChromeFg)
		assertHexColor(t, name+".ChromeBg", p.ChromeBg)
		assertHexColor(t, name+".PopupFg", p.PopupFg)
		assertHexColor(t, name+".PopupEdge", p.PopupEdge)
		assertHexColor(t, name+".Warn", p.Warn)
		assertHexColor(t, name+".OK", p.OK)
		testassert.MapLen(t, p.Headings, len(allStates), "%s headings", name)
		for _, state := range allStates {
			color := testassert.HasKey(t, p.Headings, state, "%s missing heading %s", name, state)
			assertHexColor(t, name+".Headings."+state, color)
		}
	}
	testassert.False(t, dark.Base == light.Base || dark.Dim == light.Dim || dark.Accent == light.Accent, "light and dark should not share one foreground set")
}

func TestThemePaletteGoldenLightAndDark(t *testing.T) {
	wantLight := palette{
		Base:      "#16181d",
		Bg:        "#fafafa",
		Dim:       "#6b7280",
		Separator: "#828892",
		Accent:    "#9d2ec5",
		Bar:       "#1d4ed8",
		ChromeFg:  "#f7f7fb",
		ChromeBg:  "#6b21a8",
		PopupFg:   "#16181d",
		PopupEdge: "#9d2ec5",
		Warn:      "#c62828",
		OK:        "#2e7d32",
		Headings: map[string]lipgloss.Color{
			"backlog":  "#0e7490",
			"todo":     "#a16207",
			"working":  "#1d4ed8",
			"review":   "#9d2ec5",
			"done":     "#15803d",
			"archived": "#7e22ce",
			"trash":    "#b91c1c",
		},
	}
	wantDark := palette{
		Base:      "#e6e8eb",
		Bg:        "#16181d",
		Dim:       "#8b919a",
		Separator: "#6a7078",
		Accent:    "#d670d6",
		Bar:       "#6ea8fe",
		ChromeFg:  "#f7f7fb",
		ChromeBg:  "#6b21a8",
		PopupFg:   "#e6e8eb",
		PopupEdge: "#d670d6",
		Warn:      "#f07178",
		OK:        "#7fd17f",
		Headings: map[string]lipgloss.Color{
			"backlog":  "#4dd0e1",
			"todo":     "#e6c35c",
			"working":  "#6ea8fe",
			"review":   "#d670d6",
			"done":     "#7fd17f",
			"archived": "#c084d0",
			"trash":    "#f07178",
		},
	}
	testassert.DeepEq(t, themePalette("light"), wantLight, "light")
	testassert.DeepEq(t, themePalette("dark"), wantDark, "dark")
}

func themeBodyContrastMin(name string) float64 {
	if strings.HasSuffix(name, "-contrast") {
		return 7
	}
	return 4.5
}

func TestThemePaletteContrast(t *testing.T) {
	for _, name := range namedThemeNames() {
		p := themePalette(name)
		bg := string(p.Bg)
		minRatio := themeBodyContrastMin(name)
		baseRatio := contrastRatio(string(p.Base), bg)
		body := []struct {
			label string
			color lipgloss.Color
		}{
			{"Base", p.Base},
			{"Accent", p.Accent},
			{"Bar", p.Bar},
			{"Warn", p.Warn},
			{"OK", p.OK},
			{"PopupFg", p.PopupFg},
			{"PopupEdge", p.PopupEdge},
		}
		for _, item := range body {
			ratio := contrastRatio(string(item.color), bg)
			testassert.False(t, ratio < minRatio, "%s %s on Bg = %.3f, want >= %.1f", name, item.label, ratio, minRatio)
		}
		for _, state := range allStates {
			ratio := contrastRatio(string(p.Headings[state]), bg)
			testassert.False(t, ratio < minRatio, "%s heading %s on Bg = %.3f, want >= %.1f", name, state, ratio, minRatio)
		}
		dimRatio := contrastRatio(string(p.Dim), bg)
		sepRatio := contrastRatio(string(p.Separator), bg)
		testassert.False(t, dimRatio < 3, "%s Dim on Bg = %.3f, want >= 3", name, dimRatio)
		testassert.False(t, sepRatio < 3, "%s Separator on Bg = %.3f, want >= 3", name, sepRatio)
		testassert.False(t, dimRatio >= baseRatio, "%s Dim contrast %.3f should be below Base %.3f", name, dimRatio, baseRatio)
		testassert.False(t, sepRatio >= baseRatio, "%s Separator contrast %.3f should be below Base %.3f", name, sepRatio, baseRatio)
		chromeRatio := contrastRatio(string(p.ChromeFg), string(p.ChromeBg))
		testassert.False(t, chromeRatio < minRatio, "%s ChromeFg on ChromeBg = %.3f, want >= %.1f", name, chromeRatio, minRatio)
	}
}

func TestThemePaletteTrueColorSequences(t *testing.T) {
	useTrueColor(t)
	light := themePalette("light")
	dark := themePalette("dark")
	testassert.Contains(t, light.fillLine(2), "48;2;250;250;250", "light canvas should paint #fafafa")
	testassert.Contains(t, dark.fillLine(2), "48;2;22;24;29", "dark canvas should paint #16181d")
	testassert.Contains(t, light.ink(light.Base).Render("x"), "38;2;22;24;29", "light ink should paint #16181d")
	testassert.Contains(t, dark.ink(dark.Base).Render("x"), "38;2;230;232;235", "dark ink should paint #e6e8eb")
	seen := map[string]string{}
	for _, name := range namedThemeNames() {
		line := themePalette(name).fillLine(2)
		testassert.Contains(t, line, "48;2;", "%s canvas missing truecolor bg", name)
		testassert.NoKey(t, seen, line, "%s painted the same canvas as another theme", name)
		seen[line] = name
	}
}

func TestMarkdownRenderFollowsColorProfile(t *testing.T) {
	doc := "body text for the theme canvas"
	for _, tc := range []struct {
		profile termenv.Profile
		theme   string
	}{
		{termenv.TrueColor, "light"},
		{termenv.ANSI256, "light"},
	} {
		t.Run(tc.profile.Name(), func(t *testing.T) {
			useColorProfile(t, tc.profile)
			joined := strings.Join(renderMarkdown(doc, 40, tc.theme), "\n")
			wantBG := tc.profile.Color(string(themePalette(tc.theme).Bg)).Sequence(true)
			testassert.False(t, wantBG == "" || !strings.Contains(joined, wantBG), "markdown missing profile bg %q: %q", wantBG, joined)
			testassert.False(t, tc.profile == termenv.ANSI256 && strings.Contains(joined, "48;2;250;250;250"), "ANSI256 markdown still emitted truecolor canvas: %q", joined)
		})
	}
}

func TestThemePaletteProfileDowngrade(t *testing.T) {
	tags := []string{"", "title", "separator", "heading-backlog", "popup-warn"}
	for _, name := range namedThemeNames() {
		p := themePalette(name)
		for _, profile := range []termenv.Profile{termenv.ANSI256, termenv.ANSI} {
			t.Run(name+"/"+profile.Name(), func(t *testing.T) {
				useColorProfile(t, profile)
				for _, tag := range tags {
					_ = styleFor(tag, p).Render("x")
				}
				_ = p.fillLine(4)
				fg := profile.Color(string(p.Base))
				bg := profile.Color(string(p.Bg))
				testassert.NotNil(t, fg, "resolved fg color")
				testassert.NotNil(t, bg, "resolved bg color")
				testassert.NotEq(t, fg.Sequence(false), bg.Sequence(false), "foreground and background collapsed")
			})
		}
	}
}

func assertHexColor(t *testing.T, label string, color lipgloss.Color) {
	t.Helper()
	value := string(color)
	testassert.True(t, hexColorPattern.MatchString(value), "%s = %q, want #rrggbb", label, value)
}

func contrastRatio(a, b string) float64 {
	l1, l2 := relativeLuminance(a), relativeLuminance(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func relativeLuminance(hex string) float64 {
	if len(hex) != 7 || hex[0] != '#' {
		return 0
	}
	r := linearizeChannel(hexByte(hex[1], hex[2]))
	g := linearizeChannel(hexByte(hex[3], hex[4]))
	b := linearizeChannel(hexByte(hex[5], hex[6]))
	return 0.2126*r + 0.7152*g + 0.0722*b
}

func linearizeChannel(value float64) float64 {
	c := value / 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func hexByte(hi, lo byte) float64 {
	return float64(hexNibble(hi)<<4 | hexNibble(lo))
}

func hexNibble(b byte) int {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0')
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10
	case b >= 'A' && b <= 'F':
		return int(b-'A') + 10
	}
	return 0
}

// trueColorSeq asks termenv for the emitted bytes instead of recomputing them:
// the renderer drops a channel by one for values like #232923, where the
// float round trip through colorful.Hex ends below the integer.
func trueColorSeq(hex string, foreground bool) string {
	return termenv.TrueColor.Color(hex).Sequence(!foreground)
}

func TestResolveThemeNamedAndAuto(t *testing.T) {
	originalDetector := detectDarkBackground
	t.Cleanup(func() { detectDarkBackground = originalDetector })
	detections, dark := 0, true
	detectDarkBackground = func() bool { detections++; return dark }
	for _, name := range namedThemeNames() {
		testassert.Eq(t, resolveTheme(name), name, "named %s", name)
	}
	testassert.Eq(t, detections, 0, "named themes should not probe")
	testassert.Eq(t, resolveTheme("auto"), "dark", "auto dark")
	testassert.Eq(t, detections, 1, "auto dark detections")
	dark = false
	testassert.Eq(t, resolveTheme("auto"), "light", "auto light")
	testassert.Eq(t, detections, 2, "auto light detections")
}

func TestThemeIsDarkClassifiesFamilies(t *testing.T) {
	for _, name := range []string{"light", "light-warm", "light-contrast", "slate-light", "matcha-zen"} {
		testassert.False(t, themeIsDark(name), "%s should be light", name)
	}
	for _, name := range []string{"dark", "dark-soft", "dark-contrast", "tide", "dusk", "slate-dark", "bamboo-multiplex"} {
		testassert.True(t, themeIsDark(name), "%s should be dark", name)
	}
}

func TestMarkdownCanvasStyleOwnBackgroundAndFamily(t *testing.T) {
	for _, name := range namedThemeNames() {
		got := markdownCanvasStyle(name)
		wantBG := string(themePalette(name).Bg)
		testassert.False(t, got.Document.BackgroundColor == nil || *got.Document.BackgroundColor != wantBG, "%s document bg=%v want %s", name, got.Document.BackgroundColor, wantBG)
		key := glamstyles.LightStyle
		if themeIsDark(name) {
			key = glamstyles.DarkStyle
		}
		src := glamstyles.DefaultStyles[key]
		testassert.NotNil(t, src, "missing glamour style %s", key)
		want := *src
		want.Document.BackgroundColor = &wantBG
		testassert.DeepEq(t, got, want, "%s base style is not %s", name, key)
	}
}

// TestThemeSurfacesPaintOwnBackground checks that in-process TrueColor
// frames contain each theme's canvas sequence. It does not close the
// live-terminal walkthrough; that record is testdata/theme-live-walkthrough.md.
func TestThemeSurfacesPaintOwnBackground(t *testing.T) {
	useTrueColor(t)
	for _, name := range namedThemeNames() {
		app := newApp(true, 30, tuiPageContext(),
			func() (BoardPayload, error) {
				return BoardPayload{Tasks: []Task{{
					TaskID: "20260909-demo-task", Title: "Demo", State: "todo", Type: "Feature", Kind: "small",
				}}}, nil
			},
			func(id string) (Task, error) {
				return Task{TaskID: id, Title: "Demo", State: "todo", Document: "# Hi\nbody"}, nil
			},
			name, 40, nil, func(string) (bool, string) { return true, "" })
		app.Width, app.Height = 120, 32
		board, err := app.GetBoard()
		testassert.NoErr(t, err)
		app.Model.SetBoard(board)

		bg := trueColorSeq(string(themePalette(name).Bg), false)
		surfaces := map[string]string{"board": app.renderBoardView()}
		task, err := app.GetTask("20260909-demo-task")
		testassert.NoErr(t, err)
		app.Detail = &task
		surfaces["detail"] = app.renderDetailView()
		app.Detail = nil
		_, help := app.renderHelp()
		surfaces["help"] = help
		app.StartConfirmation = &startDialog{
			confirmDialog: confirmDialog{phase: confirmReady},
			startRequest: startRequest{StartPreview: launch.StartPreview{
				TaskID: "20260909-demo-task", State: "todo", Agent: "cursor", Launcher: "herdr",
			}},
		}
		_, start := app.renderStartConfirmation()
		surfaces["start"] = start
		app.StartConfirmation = nil
		for label, out := range surfaces {
			testassert.Contains(t, out, bg, "%s %s missing canvas %s", name, label, bg)
		}
	}
}

// The new themes separate selection surfaces from decorative panel outlines.
func TestSurfaceThemeSelectionAndFocus(t *testing.T) {
	for _, name := range []string{"tide", "dusk", "slate-dark", "slate-light", "matcha-zen", "bamboo-multiplex"} {
		t.Run(name, func(t *testing.T) {
			p := themePalette(name)
			assertHexColor(t, name+".SelectionBg", p.SelectionBg)
			assertHexColor(t, name+".PanelEdge", p.PanelEdge)
			testassert.False(t, contrastRatio(string(p.Base), string(p.SelectionBg)) < 4.5, "selected text must remain readable")
			for _, state := range allStates {
				for line := 0; line < 3; line++ {
					style := cardStyle(p, state, line, true)
					testassert.False(t, style.GetReverse() || style.GetBackground() != p.SelectionBg || style.GetForeground() != p.Base, "%s line %d lost the selection surface", state, line)
				}
				testassert.Eq[lipgloss.TerminalColor](t, panelBorderStyle(p, state, true).GetForeground(), p.Accent, "%s focus should use the theme accent", state)
				testassert.Eq[lipgloss.TerminalColor](t, panelBorderStyle(p, state, false).GetForeground(), p.PanelEdge, "%s inactive border should use the quiet edge", state)
				testassert.Eq(t, headingStyle(p, state, true).GetForeground(), badgeStyle(p, state, true).GetForeground(), "focused title and count must join")
			}
			for _, tag := range []string{"selected", "select", "popup-sel"} {
				testassert.Eq[lipgloss.TerminalColor](t, styleFor(tag, p).GetBackground(), p.SelectionBg, "%s lost the selection surface", tag)
			}
		})
	}
}

// stubStartupBackground pins the one-time startup probe and clears any runtime
// classification for the duration of a test.
func stubStartupBackground(t *testing.T, dark bool) {
	t.Helper()
	resetAutoBackground()
	t.Cleanup(resetAutoBackground)
	original := detectDarkBackground
	t.Cleanup(func() { detectDarkBackground = original })
	detectDarkBackground = func() bool { return dark }
}

func TestResolveThemeWithUsesConfiguredVariants(t *testing.T) {
	stubStartupBackground(t, false)
	variants := autoThemes{Light: "slate-light", Dark: "tide"}
	testassert.Eq(t, resolveThemeWith("auto", variants), "slate-light", "light startup background")
	autoBackground.Store(2<<1 | 1)
	testassert.Eq(t, resolveThemeWith("auto", variants), "tide", "runtime dark background")
	autoBackground.Store(3 << 1)
	testassert.Eq(t, resolveThemeWith("auto", variants), "slate-light", "runtime light background")
	testassert.Eq(t, resolveThemeWith("dusk", variants), "dusk", "named theme")
	testassert.Eq(t, resolveThemeWith("auto", autoThemes{Light: "auto", Dark: "tide"}), config.DefaultTUIThemeLight, "invalid light variant")
}

func TestProbeTickSwitchesToConfiguredDarkVariant(t *testing.T) {
	stubStartupBackground(t, false)
	app := newApp(false, 30, tuiPageContext(), nil, nil, "auto", 3, nil, nil)
	app.AutoThemes = autoThemes{Light: "light-warm", Dark: "dusk"}
	app.resolvedTheme = app.themeName()
	testassert.Eq(t, app.resolvedTheme, "light-warm", "startup resolved")
	bp, qr, _ := testProbe(t, time.Millisecond, 5*time.Second)
	app.probe = bp
	app.probeTick()
	testassert.Eq(t, drainQueries(qr, backgroundOSCQuery), backgroundOSCQuery, "auto theme must probe")
	bp.capture(true, true)
	app.probeTick()
	testassert.Eq(t, app.resolvedTheme, "dusk", "resolved theme must switch to the dark variant")
}

func TestAutoThemeOptionsListOneFamilyAndKeepCrossFamilyValue(t *testing.T) {
	_, panel := openPanel(t)
	values := func(current string, dark bool) []string {
		var out []string
		for _, option := range panel.autoThemeChoices(current, dark) {
			out = append(out, option.Value)
		}
		return out
	}
	light := values("light", false)
	testassert.False(t, !slices.Equal(light, familyThemeNames(false)) || slices.Contains(light, "auto"), "light options=%v", light)
	for _, name := range light {
		testassert.False(t, themeIsDark(name), "light options include dark theme %q", name)
	}
	testassert.True(t, slices.Equal(values("dark", true), familyThemeNames(true)), "dark options")
	crossed := values("tide", false)
	testassert.False(t, len(crossed) != len(light)+1 || crossed[len(crossed)-1] != "tide", "cross-family value not kept: %v", crossed)
}

func TestOptionsAutoThemeEditPreviewsOnlyEffectiveFamily(t *testing.T) {
	stubStartupBackground(t, true)
	app, panel := openPanel(t)
	app.Theme = "auto"
	pumpPanel(panel, panel.dispatch(sectionInterface))
	setFieldValue(t, panel, interfaceFocusKey("theme"), "auto")
	setFieldValue(t, panel, interfaceFocusKey("theme_dark"), "tide")
	testassert.Eq(t, app.AutoThemes.Dark, "tide", "dark variant edit")
	testassert.Eq(t, app.themeName(), "tide", "dark variant preview")
	testassert.Eq(t, focusedKey(panel), interfaceFocusKey("theme_dark"), "focus")
	setFieldValue(t, panel, interfaceFocusKey("theme_light"), "slate-light")
	testassert.Eq(t, app.AutoThemes.Light, "slate-light", "light variant edit")
	testassert.Eq(t, app.themeName(), "tide", "light variant edit on a dark background changed display")
	testassert.NoErr(t, panel.persistNow())
	prefs := loadPrefs()
	testassert.Eq(t, prefs.ThemeLight, "slate-light", "saved light variant")
	testassert.Eq(t, prefs.ThemeDark, "tide", "saved dark variant")
}

func TestOptionsAutoThemeKeyboardEditsLightVariant(t *testing.T) {
	stubStartupBackground(t, false)
	app, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	for range 3 {
		drivePanel(panel, keyMsg("down"))
	}
	drivePanel(panel, keyMsg("right"))
	want := familyThemeNames(false)[1]
	testassert.False(t, rowByKey(panel, interfaceFocusKey("theme_light")).selected != want || app.AutoThemes.Light != want || panel.session.Config.TUI.ThemeLight != want, "row=%q app=%q session=%q want %q", rowByKey(panel, interfaceFocusKey("theme_light")).selected, app.AutoThemes.Light, panel.session.Config.TUI.ThemeLight, want)
}

func TestOptionsKeepUneditedCrossFamilyVariant(t *testing.T) {
	_, panel := openPanel(t, welcomeConfig(func(c *config.Config) { c.TUI.ThemeLight = "tide" }))
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.Eq(t, rowByKey(panel, interfaceFocusKey("theme_light")).selected, "tide", "theme_light row")
	setFieldValue(t, panel, interfaceFocusKey("refresh"), "60")
	testassert.NoErr(t, panel.persistNow())
	prefs := loadPrefs()
	testassert.False(t, prefs.ThemeLight != "tide" || prefs.Refresh != 60, "saved prefs=%+v", prefs)
}

func TestPrefsConfigResetsInvalidAutoVariants(t *testing.T) {
	got := prefsConfig(uiPrefs{Columns: 3, MinColumnWidth: 40, Theme: "auto", Refresh: 30, ThemeLight: "auto", ThemeDark: "slate-light"})
	testassert.False(t, got.ThemeLight != config.DefaultTUIThemeLight || got.ThemeDark != "slate-light", "variants=%q/%q", got.ThemeLight, got.ThemeDark)
}

// bareSpaces matches padding that no style covers — the start of a line, or anything right after a
// reset. Such spaces are drawn in the raw terminal color and punch holes in the theme background.
var bareSpaces = regexp.MustCompile(`(\x1b\[0m|^) +`)

func expectFilled(t *testing.T, name, screen string) {
	t.Helper()
	for i, line := range strings.Split(screen, "\n") {
		if match := bareSpaces.FindStringSubmatch(line); match != nil {
			t.Errorf("%s line %d has unpainted spaces: %q", name, i, line)
			return
		}
	}
}

func fillProbeApp(t *testing.T, theme string, width, height int) *App {
	t.Helper()
	board := BoardPayload{GeneratedAt: "t", Tasks: []Task{
		{TaskID: "20260821-one-task", Title: "一号任务", State: "backlog", Type: "Feature", Kind: "small", Time: "-"},
		{TaskID: "20260821-two-task", Title: "two", State: "working", Type: "Bug", Kind: "large", Time: "-"},
		{TaskID: "20260821-rev-task", Title: "review", State: "review", Type: "Bug", Kind: "large", Time: "-"},
	}}
	ctx := pageContext{
		StateLabels: map[string]string{"backlog": "backlog", "todo": "todo", "working": "working", "review": "review", "done": "done"},
		QuitHelp:    "q quit",
		StatusHelp:  "? help",
		TooSmall:    "too small",
	}
	app := newApp(false, 30, ctx,
		func() (BoardPayload, error) { return board, nil },
		func(id string) (Task, error) {
			return Task{TaskID: id, Title: id, Document: strings.Repeat("some line of text\n", 40)}, nil
		}, theme, 5, nil, func(string) (bool, string) { return true, "" })
	app.Width, app.Height = width, height
	app.Model.SetBoard(board)
	return app
}

// Every screen has to paint its whole rectangle with the theme background. Lip Gloss joins, the
// viewport and Glamour all pad with bare spaces, which show the terminal background instead —
// glaring when the theme and the terminal disagree, such as the light theme in a dark terminal.
func TestScreensFillBackground(t *testing.T) {
	useTrueColor(t)
	// The narrowest size drops the board to its "too small" notice and the help overlay to one column.
	sizes := [][2]int{{200, 50}, {120, 30}, {60, 20}, {40, 8}}
	for _, theme := range []string{"light", "dark"} {
		for _, size := range sizes {
			width, height := size[0], size[1]
			app := fillProbeApp(t, theme, width, height)
			expectFilled(t, "board", app.View())

			app.Searching = true
			app.Model.Query = "one"
			expectFilled(t, "board with search", app.View())
			app.Searching, app.Model.Query = false, ""

			app.Help = true
			expectFilled(t, "help overlay", app.View())
			app.Help = false

			app.openDetail()
			finishQueuedWork(t, app)
			expectFilled(t, "detail", app.View())

			app.DetailSearching, app.DetailQuery = true, "line"
			expectFilled(t, "detail with search", app.View())
			app.DetailSearching = false

			app.DetailSelectMode, app.DetailAnchor, app.DetailCursor = "line", &[2]int{1, 0}, [2]int{3, 4}
			expectFilled(t, "detail with selection", app.View())
			app.DetailSelectMode, app.DetailAnchor = "", nil

			app.Detail, app.detailCache = &Task{TaskID: "20260821-one-task", Title: "empty"}, detailRender{}
			expectFilled(t, "detail with an empty document", app.View())
			app.Detail = nil

			for _, phase := range []confirmPhase{confirmLoading, confirmReady, confirmRunning, confirmFinished} {
				dialog := fillProbeApp(t, theme, width, height)
				dialog.confirmSelectedStart()
				if dialog.StartConfirmation == nil {
					break
				}
				dialog.StartConfirmation.phase = phase
				dialog.StartConfirmation.message = "started\n" + strings.Repeat("result line\n", 6)
				dialog.StartConfirmation.Warnings = []string{"short warning", "a warning long enough to wrap on a narrow screen"}
				expectFilled(t, "start dialog", dialog.View())
			}

			actions := fillProbeApp(t, theme, width, height)
			source := actionTestSource(t, "backlog", true)
			actions.TaskActions = &taskActions{id: source.snapshot.Entry.TaskID, source: source, items: availableTaskActions("backlog", "window", false)}
			expectFilled(t, "task action menu", actions.View())
			pumpActionForm(actions, actions.openTaskActionForm(actionArchive))
			expectFilled(t, "task action form", actions.View())

			notice := fillProbeApp(t, theme, width, height)
			_, popup := notice.renderStartPopup([]string{"copied a fairly long notice line", "second line"})
			expectFilled(t, "start notice", popup)

			options := fillProbeApp(t, theme, width, height)
			options.openOptions()
			if options.Options != nil {
				expectFilled(t, "options panel", options.View())
			}
		}
	}
}

func emptyBoardApp(t *testing.T) *App {
	t.Helper()
	app := newApp(true, 30, tuiPageContext(),
		func() (BoardPayload, error) { return BoardPayload{}, nil },
		func(string) (Task, error) { return Task{}, errors.New("no detail") },
		"dark", 1, nil, nil)
	app.Width, app.Height = 120, 28
	app.StartChat = func(string) (launch.ChatResult, error) {
		return launch.ChatResult{Agent: "codex", Launcher: "tmux", Address: "tmux:a"}, nil
	}
	return app
}

func TestEmptyBoardShowsWelcome(t *testing.T) {
	app := emptyBoardApp(t)
	testassert.True(t, app.shouldShowWelcome(), "empty board should show welcome")
	view := appView(app)
	for _, want := range []string{
		config.Text("tui.welcome_title"),
		config.Text("tui.welcome_tip_title"),
		config.Text("tui.welcome_hint"),
		prefixRunes(config.Text("tui.welcome_intro"), 16),
		prefixRunes(config.Text("tui.welcome_item_chat"), 16),
		prefixRunes(config.Text("tui.welcome_item_issues"), 16),
		prefixRunes(config.Text("tui.welcome_item_help"), 16),
		prefixRunes(config.Text("tui.welcome_item_options"), 16),
		prefixRunes(config.Text("tui.welcome_tip"), 16),
	} {
		testassert.Contains(t, view, want, "welcome missing %q", want)
	}
}

func prefixRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n])
}

func TestWelcomeVisibilityAndDismissal(t *testing.T) {
	t.Run("hidden when board has cards", func(t *testing.T) {
		app := emptyBoardApp(t)
		for _, state := range []string{"todo", "archived", "trash"} {
			app.Model.SetBoard(BoardPayload{Tasks: []Task{{TaskID: "card-" + state, State: state}}})
			testassert.False(t, app.shouldShowWelcome(), "welcome must stay closed when a %s card exists", state)
			testassert.NotContains(t, appView(app), config.Text("tui.welcome_title"), "welcome title shown with %s card", state)
		}
	})
	t.Run("waits until options close", func(t *testing.T) {
		app := emptyBoardApp(t)
		app.Options = &optionsPanel{app: app}
		testassert.False(t, app.shouldShowWelcome(), "options must cover welcome")
		app.Options.close()
		testassert.True(t, app.shouldShowWelcome(), "welcome should open after options close on an empty board")
	})
	t.Run("dismiss stays closed until restart", func(t *testing.T) {
		app := emptyBoardApp(t)
		app.HandleKey("esc")
		testassert.False(t, app.shouldShowWelcome() || !app.welcomeDismissed, "Esc should dismiss welcome for this process")
		pressKeys(app, "?", "x")
		testassert.False(t, app.shouldShowWelcome(), "dismissed welcome must not return after help")

		clicked := emptyBoardApp(t)
		clicked.HandleMouse(10, 10, mouseBtn1Clicked)
		testassert.False(t, clicked.shouldShowWelcome(), "click should dismiss welcome")
	})
	t.Run("hides after refresh adds cards", func(t *testing.T) {
		app := emptyBoardApp(t)
		app.GetBoard = func() (BoardPayload, error) {
			return BoardPayload{Tasks: []Task{{TaskID: "new-card", State: "todo"}}}, nil
		}
		testassert.True(t, app.refreshBoard(), "refresh should load the new card")
		testassert.False(t, app.shouldShowWelcome(), "welcome must hide after cards appear")
	})
	t.Run("follows UI language not agent language", func(t *testing.T) {
		t.Cleanup(func() { config.BindConfigLanguage(nil) })
		app := emptyBoardApp(t)
		config.BindConfigLanguage(&config.Config{Language: "en", AgentLanguage: "ja"})
		view := appView(app)
		testassert.Contains(t, view, "Welcome to Kander", "UI language en should win over agent language ja")
		testassert.NotContains(t, view, "Kander へようこそ", "agent language ja leaked into welcome")
		config.BindConfigLanguage(&config.Config{Language: "ja", AgentLanguage: "en"})
		testassert.Contains(t, appView(app), "Kander へようこそ", "UI language ja missing")
	})
	t.Run("overlay fills background", func(t *testing.T) {
		useTrueColor(t)
		for _, theme := range []string{"light", "dark"} {
			app := emptyBoardApp(t)
			app.Theme = theme
			app.Width, app.Height = 80, 24
			expectFilled(t, theme+" welcome", app.View())
		}
	})
}

func TestWelcomeShortcutsStillWork(t *testing.T) {
	app := emptyBoardApp(t)
	app.HandleKey("c")
	testassert.NotNil(t, app.Chat, "c should open chat")
	testassert.False(t, app.shouldShowWelcome(), "chat should cover welcome")
	app.Chat = nil

	app.HandleKey("g")
	testassert.NotNil(t, app.Issues, "g should open issues")
	app.closeIssues()
	testassert.True(t, app.shouldShowWelcome(), "welcome should return after issues close")

	app.HandleKey("?")
	testassert.False(t, !app.Help || app.shouldShowWelcome(), "? should open help over welcome")
	app.HandleKey("x")
	testassert.False(t, app.Help || !app.shouldShowWelcome(), "closing help should restore welcome")

	app.HandleKey("o")
	testassert.False(t, app.Options == nil || app.shouldShowWelcome(), "o should open options over welcome")
	app.Options.close()
	testassert.True(t, app.shouldShowWelcome(), "welcome should return after options close")

	app.HandleKey("/")
	testassert.False(t, app.Searching, "unlisted keys must not reach the board while welcome is open")
}

func TestWelcomeCopyMatchesLockedCopy(t *testing.T) {
	want := map[string]map[string]string{
		"cn": {
			"tui.welcome_title":        "欢迎使用 Kander",
			"tui.welcome_intro":        "用看板调度多个 AI Agent。当前还没有任务卡，用以下方式开始：",
			"tui.welcome_item_chat":    "1. 按 `c` 打开对话：开始与 Agent 讨论要处理的任务",
			"tui.welcome_item_issues":  "2. 按 `g` 浏览 GitHub Issue，查看需要处理的 Issue",
			"tui.welcome_item_help":    "3. 按 `?` 查看可用的快捷键",
			"tui.welcome_item_options": "4. 按 `o` 打开选项对话框",
			"tui.welcome_tip_title":    "提示",
			"tui.welcome_tip":          "首次使用前建议先配置要使用的 Agent",
		},
		"en": {
			"tui.welcome_title":        "Welcome to Kander",
			"tui.welcome_intro":        "Coordinate multiple AI agents on one board. There are no task cards yet. Start here:",
			"tui.welcome_item_chat":    "1. Press `c` to open chat and discuss the work with an agent",
			"tui.welcome_item_issues":  "2. Press `g` to browse GitHub issues and see what needs attention",
			"tui.welcome_item_help":    "3. Press `?` to view available shortcuts",
			"tui.welcome_item_options": "4. Press `o` to open the options panel",
			"tui.welcome_tip_title":    "Tip",
			"tui.welcome_tip":          "Before your first run, configure the agent you want to use",
		},
		"ja": {
			"tui.welcome_title":        "Kander へようこそ",
			"tui.welcome_intro":        "カンバンで複数の AI Agent をまとめて進めます。まだタスクカードはありません。次の方法で始められます：",
			"tui.welcome_item_chat":    "1. `c` でチャットを開き、Agent とこれから扱うタスクを相談する",
			"tui.welcome_item_issues":  "2. `g` で GitHub Issue を閲覧し、対応が必要な Issue を確認する",
			"tui.welcome_item_help":    "3. `?` で利用可能なショートカットを表示する",
			"tui.welcome_item_options": "4. `o` でオプションを開く",
			"tui.welcome_tip_title":    "ヒント",
			"tui.welcome_tip":          "初めて使う前に、利用する Agent を設定することをおすすめします",
		},
	}
	for lang, keys := range want {
		for id, text := range keys {
			testassert.CheckEq(t, i18n.Text(lang, id), text, "%s %s", lang, id)
		}
	}
}
