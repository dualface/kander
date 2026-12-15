package tui

import (
	"hash/fnv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/dualface/kander/v2/internal/config"
)

var detectDarkBackground = lipgloss.HasDarkBackground

// palette is one resolved theme. Light and dark both fill the whole screen background
// instead of leaving it to the terminal, so a light theme is not reduced to black text in a dark terminal.
type palette struct {
	Base      lipgloss.Color
	Bg        lipgloss.Color
	Dim       lipgloss.Color
	Separator lipgloss.Color
	Accent    lipgloss.Color
	Bar       lipgloss.Color
	ChromeFg  lipgloss.Color
	ChromeBg  lipgloss.Color
	PopupFg   lipgloss.Color
	PopupEdge lipgloss.Color
	Warn      lipgloss.Color
	OK        lipgloss.Color
	// Optional surface colors keep legacy themes using their inverted selection.
	SelectionBg lipgloss.Color
	PanelEdge   lipgloss.Color
	Headings    map[string]lipgloss.Color
}

// themeDef is one named theme. Adding a theme means adding a table row;
// themePalette and the light/dark classifiers only look this table up.
type themeDef struct {
	name    string
	dark    bool
	palette palette
}

type themeSpec struct {
	name string
	dark bool
	// base, bg, dim, sep, accent, bar, chromeFg, chromeBg, warn, ok, selBg, panelEdge
	c [12]string
	// backlog, todo, working, review, done, archived, trash
	h [7]string
}

func makeTheme(s themeSpec) themeDef {
	return themeDef{
		name: s.name,
		dark: s.dark,
		palette: palette{
			Base:        lipgloss.Color(s.c[0]),
			Bg:          lipgloss.Color(s.c[1]),
			Dim:         lipgloss.Color(s.c[2]),
			Separator:   lipgloss.Color(s.c[3]),
			Accent:      lipgloss.Color(s.c[4]),
			Bar:         lipgloss.Color(s.c[5]),
			ChromeFg:    lipgloss.Color(s.c[6]),
			ChromeBg:    lipgloss.Color(s.c[7]),
			PopupFg:     lipgloss.Color(s.c[0]),
			PopupEdge:   lipgloss.Color(s.c[4]),
			Warn:        lipgloss.Color(s.c[8]),
			OK:          lipgloss.Color(s.c[9]),
			SelectionBg: lipgloss.Color(s.c[10]),
			PanelEdge:   lipgloss.Color(s.c[11]),
			Headings: map[string]lipgloss.Color{
				"backlog":  lipgloss.Color(s.h[0]),
				"todo":     lipgloss.Color(s.h[1]),
				"working":  lipgloss.Color(s.h[2]),
				"review":   lipgloss.Color(s.h[3]),
				"done":     lipgloss.Color(s.h[4]),
				"archived": lipgloss.Color(s.h[5]),
				"trash":    lipgloss.Color(s.h[6]),
			},
		},
	}
}

var themeTable = func() []themeDef {
	specs := []themeSpec{
		{"light", false,
			[12]string{"#16181d", "#fafafa", "#6b7280", "#828892", "#9d2ec5", "#1d4ed8", "#f7f7fb", "#6b21a8", "#c62828", "#2e7d32"},
			[7]string{"#0e7490", "#a16207", "#1d4ed8", "#9d2ec5", "#15803d", "#7e22ce", "#b91c1c"}},
		{"light-warm", false,
			[12]string{"#3d3428", "#f3ead8", "#7a6d5a", "#8a7d6a", "#8b3d1f", "#3a5278", "#f7f3ea", "#6b4423", "#9b2c2c", "#3d6b38"},
			[7]string{"#0e5f73", "#8a5500", "#3a5278", "#7a3d8a", "#2f6b38", "#6b3480", "#9b2c2c"}},
		{"light-contrast", false,
			[12]string{"#000000", "#ffffff", "#5c5c5c", "#6e6e6e", "#5a007a", "#003399", "#ffffff", "#3d0066", "#8b0000", "#004d00"},
			[7]string{"#005266", "#6b4500", "#003399", "#5a007a", "#004d00", "#4a0066", "#8b0000"}},
		{"dark", true,
			[12]string{"#e6e8eb", "#16181d", "#8b919a", "#6a7078", "#d670d6", "#6ea8fe", "#f7f7fb", "#6b21a8", "#f07178", "#7fd17f"},
			[7]string{"#4dd0e1", "#e6c35c", "#6ea8fe", "#d670d6", "#7fd17f", "#c084d0", "#f07178"}},
		{"dark-soft", true,
			[12]string{"#c5ccd8", "#1c2230", "#8a929e", "#6e7684", "#c090c8", "#7aa3e0", "#e8eef6", "#4a3a6a", "#e08080", "#80c080"},
			[7]string{"#6ec8d4", "#d4b86a", "#7aa3e0", "#c090c8", "#80c080", "#b088c0", "#e08080"}},
		{"dark-contrast", true,
			[12]string{"#ffffff", "#000000", "#a3a3a3", "#8a8a8a", "#f0a0ff", "#8cb4ff", "#ffffff", "#4a0080", "#ff8080", "#66e066"},
			[7]string{"#5ce1f0", "#ffd24d", "#8cb4ff", "#f0a0ff", "#66e066", "#e0a0ff", "#ff8080"}},
		{"tide", true,
			[12]string{"#dce7e8", "#101719", "#8a9ea3", "#74878d", "#69c7b5", "#83b2d0", "#dce7e8", "#19272b", "#e39797", "#9abd9f", "#203b38", "#304349"},
			[7]string{"#8faebd", "#c8aa70", "#83b2d0", "#69c7b5", "#9abd9f", "#a2aebb", "#e39797"}},
		{"dusk", true,
			[12]string{"#dfe7f0", "#101722", "#93a5ba", "#75869a", "#8db8e5", "#8db8e5", "#dfe7f0", "#1b293b", "#df9b9b", "#a1c0a5", "#233951", "#304157"},
			[7]string{"#a2b2cc", "#c9ae7d", "#8db8e5", "#83bdaf", "#a1c0a5", "#a5afc0", "#df9b9b"}},
		{"slate-dark", true,
			[12]string{"#cdd3de", "#0d1117", "#8790a1", "#737f90", "#86a9dd", "#86a9dd", "#cdd3de", "#1b2029", "#d49393", "#a1b6a4", "#202c3e", "#2b303b"},
			[7]string{"#98a5b8", "#b9a273", "#86a9dd", "#99abc6", "#a1b6a4", "#98a5b8", "#d49393"}},
		{"slate-light", false,
			[12]string{"#283345", "#e6eaf0", "#566579", "#7a8696", "#46688f", "#46688f", "#34445a", "#cdd5e0", "#9a4145", "#46684f", "#d0dceb", "#bbc5d2"},
			[7]string{"#526782", "#805e24", "#46688f", "#586a86", "#46684f", "#586a86", "#9a4145"}},
		{"matcha-zen", false,
			[12]string{"#354029", "#f5f7ea", "#6b7752", "#7d8a66", "#427727", "#2e7c78", "#f5f7ea", "#41662a", "#c2452a", "#467e29", "#dde7cc", "#c9d4ae"},
			[7]string{"#277c7c", "#8d6c00", "#2e7c78", "#7e5ba6", "#467e29", "#667656", "#c2452a"}},
		{"bamboo-multiplex", true,
			[12]string{"#ece1c0", "#232923", "#8a8d74", "#7d8069", "#81af58", "#409cdc", "#ece1c0", "#3a4436", "#e37281", "#81af58", "#5a5e5a", "#3d4634"},
			[7]string{"#68baae", "#ceba49", "#409cdc", "#a09af8", "#81af58", "#9c9e9c", "#e37281"}},
	}
	out := make([]themeDef, len(specs))
	for i, spec := range specs {
		out[i] = makeTheme(spec)
	}
	return out
}()

func themeDefByName(name string) (themeDef, bool) {
	for _, def := range themeTable {
		if def.name == name {
			return def, true
		}
	}
	return themeDef{}, false
}

func namedThemeNames() []string {
	out := make([]string, len(themeTable))
	for i, def := range themeTable {
		out[i] = def.name
	}
	return out
}

func themePalette(name string) palette {
	def, _ := themeDefByName(resolveTheme(name))
	return def.palette
}

// themeIsDark reports the light/dark family of a theme from the table.
// auto and unknown names go through resolveTheme first.
func themeIsDark(name string) bool {
	def, _ := themeDefByName(resolveTheme(name))
	return def.dark
}

// groupRailSlots is the fixed rail palette size. A column does not promise
// a unique color per group: a cluster only moves off the previous cluster's slot.
const groupRailSlots = 8

// groupRailLight is for themes with dark == false. groupRailDark is for dark == true.
// Each color clears 3:1 against every background in that family.
var groupRailLight = [groupRailSlots]lipgloss.Color{
	"#9b1c3a", "#0b5f4e", "#1d4e89", "#6b3fa0",
	"#8a4b08", "#0e6b78", "#7a2f6e", "#3f6212",
}

var groupRailDark = [groupRailSlots]lipgloss.Color{
	"#ff8aa3", "#5eecc8", "#8ec5ff", "#d2a6ff",
	"#ffc36b", "#7ee0ea", "#ff9ad5", "#c6e37a",
}

// groupRail is the indented rail paint for one card in clustered column order.
// Member is false for an ungrouped card and for a group with one visible card.
// ContinueAfter is the gap under this card when the next card is the same cluster.
type groupRail struct {
	color         lipgloss.Color
	member        bool
	continueAfter bool
}

func groupRailPalette(dark bool) [groupRailSlots]lipgloss.Color {
	if dark {
		return groupRailDark
	}
	return groupRailLight
}

// groupRailSlot is FNV-1a 32-bit of the raw group ID, modulo the palette size.
func groupRailSlot(group string) int {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(group))
	return int(hash.Sum32() % uint32(groupRailSlots))
}

// columnGroupRails assigns slots on already clustered column order.
// A run of two or more cards with the same non-empty group is one cluster.
// The displayed slot is the base slot unless that equals the previous cluster's
// displayed slot, in which case it is the next slot. Three base-0 clusters
// therefore use slots 0, 1, 0.
func columnGroupRails(tasks []Task, dark bool) []groupRail {
	out := make([]groupRail, len(tasks))
	palette := groupRailPalette(dark)
	previous := -1
	for i := 0; i < len(tasks); {
		group := tasks[i].TaskGroup
		j := i + 1
		if group != "" {
			for j < len(tasks) && tasks[j].TaskGroup == group {
				j++
			}
		}
		if group == "" || j-i < 2 {
			i = j
			continue
		}
		slot := groupRailSlot(group)
		if previous >= 0 && slot == previous {
			slot = (slot + 1) % groupRailSlots
		}
		previous = slot
		for k := i; k < j; k++ {
			out[k] = groupRail{
				color:         palette[slot],
				member:        true,
				continueAfter: k+1 < j,
			}
		}
		i = j
	}
	return out
}

func (p palette) ink(color lipgloss.Color) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(color).Background(p.Bg)
}

func (p palette) fillLine(width int) string {
	if width < 1 {
		return ""
	}
	return p.ink(p.Base).Render(strings.Repeat(" ", width))
}

func (p palette) fillColumn(width, height int) string {
	if height < 1 {
		return ""
	}
	line := p.fillLine(width)
	lines := make([]string, height)
	for i := range lines {
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

func (p palette) paint(style lipgloss.Style) lipgloss.Style {
	return style.Background(p.Bg)
}

// paintScreen lays the content on a canvas of fixed width and height, with line ends and blank lines carrying the theme background too.
func paintScreen(content string, width, height int, p palette) string {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	lines := strings.Split(content, "\n")
	out := make([]string, height)
	for i := 0; i < height; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out[i] = padLineFill(line, width, p)
	}
	return strings.Join(out, "\n")
}

// styleFor maps a screenBuffer cell tag to a lipgloss style.
func styleFor(tag string, p palette) lipgloss.Style {
	style := p.ink(p.Base)
	switch {
	case tag == "title" || tag == "footer":
		return lipgloss.NewStyle().Foreground(p.ChromeFg).Background(p.ChromeBg).Bold(true)
	case tag == "search":
		return p.ink(p.Accent).Bold(true)
	case tag == "selected" || tag == "select":
		return p.selection(p.Base).Bold(true)
	case tag == "bar":
		return p.ink(p.Bar).Bold(true)
	case tag == "match" || tag == "caret":
		return p.ink(p.Base).Reverse(true)
	case tag == "dim":
		return p.ink(p.Dim)
	case tag == "separator":
		return p.ink(p.Separator)
	case tag == "bold":
		return style.Bold(true)
	case tag == "popup-title":
		return p.ink(p.PopupEdge).Bold(true)
	case tag == "popup-edge":
		return p.ink(p.PopupEdge)
	case tag == "popup-sel":
		return p.selection(p.PopupFg).Bold(true)
	case tag == "popup-dim":
		return p.ink(p.Dim)
	case tag == "popup-group":
		return p.ink(p.Accent).Bold(true)
	case tag == "popup-warn":
		return p.ink(p.Warn).Bold(true)
	case tag == "popup-ok":
		return p.ink(p.OK)
	case tag == "popup":
		return p.ink(p.PopupFg)
	case strings.HasPrefix(tag, "heading-"):
		state := strings.TrimPrefix(tag, "heading-")
		if color, ok := p.Headings[state]; ok {
			return p.ink(color).Bold(true)
		}
		return style.Bold(true)
	}
	return style
}

// selection keeps text light on dark surface themes and dark on light ones.
// An empty SelectionBg preserves the original inverted-color behavior.
func (p palette) selection(legacyColor lipgloss.Color) lipgloss.Style {
	if p.SelectionBg != "" {
		return lipgloss.NewStyle().Foreground(p.Base).Background(p.SelectionBg)
	}
	return p.ink(legacyColor).Reverse(true)
}

// headingStyle marks focus even when the column has no selected card.
// Surface themes use the shared accent; legacy themes invert their state color.
func headingStyle(p palette, state string, focused bool) lipgloss.Style {
	style := styleFor("heading-"+state, p)
	if focused {
		if p.SelectionBg != "" {
			return p.ink(p.Accent).Reverse(true).Bold(true)
		}
		return style.Reverse(true)
	}
	return style
}

// columnStripStyle paints the selected tab in the column's color. Idle tabs stay unfilled.
func columnStripStyle(p palette, state string, focused bool) lipgloss.Style {
	if focused {
		return headingStyle(p, state, true)
	}
	return styleFor("dim", p)
}

// headingRuleStyle is the rule below the title. The selected column uses its column color as a focus hint,
// while the others take the same low-contrast separator as the vertical dividers and do not compete with the content.
func headingRuleStyle(p palette, state string, focused bool) lipgloss.Style {
	if focused {
		return styleFor("heading-"+state, p)
	}
	return styleFor("separator", p)
}

// stateColor is the theme color of one column, falling back to the base foreground for an unknown column.
func stateColor(p palette, state string) lipgloss.Color {
	if color, ok := p.Headings[state]; ok {
		return color
	}
	return p.Base
}

// cardStyle is the style of one line of a task card. Line 0 is the title and takes the color of its column,
// staying in the same family as the column title; the remaining lines are the task ID and metadata and keep the base color.
// A selected card uses the theme selection surface, or the legacy inverted state color.
func cardStyle(p palette, state string, line int, selected bool) lipgloss.Style {
	color := stateColor(p, state)
	if selected {
		style := p.selection(color)
		if line == 0 {
			return style.Bold(true)
		}
		return style
	}
	if line == 0 {
		return p.ink(color)
	}
	return p.ink(p.Base)
}

// panelBorderStyle uses quiet panel edges and a shared focus accent for surface
// themes; legacy themes retain their separator and state colors.
func panelBorderStyle(p palette, state string, focused bool) lipgloss.Style {
	if focused {
		if p.SelectionBg != "" {
			return p.ink(p.Accent)
		}
		return p.ink(stateColor(p, state))
	}
	if p.PanelEdge != "" {
		return p.ink(p.PanelEdge)
	}
	return styleFor("separator", p)
}

// badgeStyle is the task count badge after a column title. It is an inverted little block rather than a bare number:
// the selected count joins its title; unfocused counts stay subdued.
func badgeStyle(p palette, state string, focused bool) lipgloss.Style {
	if focused {
		return headingStyle(p, state, true)
	}
	return p.ink(p.Dim).Reverse(true)
}

// autoThemes names the concrete themes "auto" uses for each terminal
// background family; it mirrors tui.theme_light and tui.theme_dark.
type autoThemes struct {
	Light string
	Dark  string
}

func defaultAutoThemes() autoThemes {
	return autoThemes{Light: config.DefaultTUIThemeLight, Dark: config.DefaultTUIThemeDark}
}

// resolveTheme resolves with the built-in auto variants. App code resolves
// through App.themeName so the configured variants apply.
func resolveTheme(name string) string {
	return resolveThemeWith(name, defaultAutoThemes())
}

// resolveThemeWith only normalizes auto: a named theme is returned as itself.
// auto (or any name not in the table) picks the variant for the latest runtime
// background classification once the TUI probe has applied one, and the
// one-time startup probe before that or when probing is unsupported. A variant
// that is not a known theme falls back to the built-in one for its family.
func resolveThemeWith(name string, variants autoThemes) string {
	if _, ok := themeDefByName(name); ok {
		return name
	}
	dark, ok := runtimeBackground()
	if !ok {
		dark = detectDarkBackground()
	}
	pick, fallback := variants.Light, config.DefaultTUIThemeLight
	if dark {
		pick, fallback = variants.Dark, config.DefaultTUIThemeDark
	}
	if _, ok := themeDefByName(pick); ok {
		return pick
	}
	return fallback
}

// themeName is the concrete theme this App renders with: tui.theme, or for
// auto the configured variant of the current background family.
func (a *App) themeName() string {
	return resolveThemeWith(a.Theme, a.AutoThemes)
}

// familyThemeNames lists the named themes of one background family, in table
// order, for the auto variant selectors.
func familyThemeNames(dark bool) []string {
	var out []string
	for _, def := range themeTable {
		if def.dark == dark {
			out = append(out, def.name)
		}
	}
	return out
}
