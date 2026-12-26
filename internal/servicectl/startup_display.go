package servicectl

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/dualface/kander/v2/internal/config"
)

const defaultTerminalWidth = 80

type StartupDisplay struct {
	mu              sync.Mutex
	w               io.Writer
	tty             bool
	widthFn         func() int
	interval        time.Duration
	now             func() time.Time
	open            bool
	lastStatus      time.Time
	printedMigrated map[string]bool
}

func NewStartupDisplay(w io.Writer, tty bool) *StartupDisplay {
	d := &StartupDisplay{
		w:               w,
		tty:             tty,
		now:             time.Now,
		printedMigrated: map[string]bool{},
	}
	if tty {
		if f, ok := w.(*os.File); ok {
			fd := int(f.Fd())
			d.widthFn = func() int {
				width, _, err := term.GetSize(fd)
				if err != nil || width <= 0 {
					return defaultTerminalWidth
				}
				return width
			}
		}
	}
	return d
}

func NewStderrStartupDisplay() *StartupDisplay {
	return NewStartupDisplay(os.Stderr, term.IsTerminal(int(os.Stderr.Fd())))
}

func (d *StartupDisplay) SetWidth(fn func() int) {
	d.mu.Lock()
	d.widthFn = fn
	d.mu.Unlock()
}

func (d *StartupDisplay) SetClock(now func() time.Time, interval time.Duration) {
	d.mu.Lock()
	if now != nil {
		d.now = now
	}
	if interval >= 0 {
		d.interval = interval
	}
	d.mu.Unlock()
}

func (d *StartupDisplay) Update(p StartupProgress) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range p.Migrated {
		if d.printedMigrated[m.Project] {
			continue
		}
		d.printedMigrated[m.Project] = true
		d.clearStatusLocked()
		line := config.Text("server.startup_project_migrated", m.Project, formatCount(int64(m.Files)), formatElapsed(time.Duration(m.Seconds)*time.Second))
		fmt.Fprintln(d.w, line)
	}
	if p.IsFinal() {
		d.clearStatusLocked()
		return
	}
	now := d.now()
	if d.interval > 0 && !d.lastStatus.IsZero() && now.Sub(d.lastStatus) < d.interval {
		return
	}
	d.lastStatus = now
	if d.tty {
		width := defaultTerminalWidth
		if d.widthFn != nil {
			if w := d.widthFn(); w > 0 {
				width = w
			}
		}
		line := FormatStartupStatusForWidth(p, now, width)
		fmt.Fprint(d.w, "\r"+line+"\x1b[K")
		d.open = true
		return
	}
	fmt.Fprintln(d.w, FormatStartupStatus(p, now))
}

func (d *StartupDisplay) Finish() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clearStatusLocked()
}

func (d *StartupDisplay) clearStatusLocked() {
	if d.tty && d.open {
		fmt.Fprint(d.w, "\r\x1b[K")
		d.open = false
	}
}

func FormatStartupStatus(p StartupProgress, now time.Time) string {
	return FormatStartupStatusForWidth(p, now, 0)
}

func FormatStartupStatusForWidth(p StartupProgress, now time.Time, width int) string {
	var totalElapsed time.Duration
	if started, ok := p.StartedTime(); ok {
		totalElapsed = max(now.Sub(started), time.Duration(0))
	}
	var projElapsed time.Duration
	if pStarted, ok := p.ProjectStartedTime(); ok {
		projElapsed = max(now.Sub(pStarted), time.Duration(0))
	}
	fits := func(line string) bool {
		return width <= 0 || ansi.StringWidth(line) <= width
	}
	clamp := func(line string) string {
		if width > 0 && ansi.StringWidth(line) > width {
			return ansi.Truncate(line, width, "")
		}
		return line
	}
	tryFitProject := func(format func(project string) string, minBudget int) (string, bool) {
		line := format(p.Project)
		if fits(line) {
			return line, true
		}
		overhead := ansi.StringWidth(format(""))
		budget := width - overhead
		if budget >= minBudget {
			short := ansi.Truncate(p.Project, budget, "…")
			candidate := format(short)
			if fits(candidate) {
				return candidate, true
			}
		}
		return "", false
	}
	switch p.Step {
	case StartupStepEvents:
		return clamp(config.Text("server.startup_step_events", formatElapsed(totalElapsed)))
	case StartupStepRecovery:
		return clamp(config.Text("server.startup_step_recovery", formatElapsed(totalElapsed)))
	case StartupStepProjects:
		if p.Project == "" {
			return clamp(config.Text("server.startup_step_projects", formatElapsed(totalElapsed)))
		}
		projStr := formatElapsed(projElapsed)
		totalStr := formatElapsed(totalElapsed)
		if p.Migration != nil {
			m := p.Migration
			phase := migrationPhaseLabel(m.Phase)
			pct := 0
			if m.FilesTotal > 0 {
				pct = min(100, int(m.FilesDone*100/m.FilesTotal))
			}
			if m.BytesTotal > 0 {
				full := config.Text(
					"server.startup_project_migrating",
					p.ProjectIndex, p.ProjectTotal, p.Project, phase,
					formatCount(m.FilesDone), formatCount(m.FilesTotal), pct,
					formatBinaryBytes(m.BytesDone), formatBinaryBytes(m.BytesTotal),
					projStr, totalStr,
				)
				if fits(full) {
					return full
				}
			}
			noBytes := config.Text(
				"server.startup_project_migrating_no_bytes",
				p.ProjectIndex, p.ProjectTotal, p.Project, phase,
				formatCount(m.FilesDone), formatCount(m.FilesTotal), pct,
				projStr, totalStr,
			)
			if fits(noBytes) {
				return noBytes
			}
			compact := func(project string) string {
				return config.Text(
					"server.startup_project_migrating_compact",
					p.ProjectIndex, p.ProjectTotal, project, phase,
					formatCount(m.FilesDone), formatCount(m.FilesTotal), pct, projStr, totalStr,
				)
			}
			if width > 0 && width < 60 {
				if line, ok := tryFitProject(compact, 3); ok {
					return line
				}
				narrow := func(project string) string {
					return config.Text(
						"server.startup_project_migrating_narrow",
						p.ProjectIndex, p.ProjectTotal, project, pct, projStr, totalStr,
					)
				}
				if line, ok := tryFitProject(narrow, 2); ok {
					return line
				}
				return clamp(narrow(p.Project))
			}
			if line, ok := tryFitProject(compact, 2); ok {
				return line
			}
			return clamp(compact(p.Project))
		}
		if p.StoreBytes > 0 {
			sized := config.Text(
				"server.startup_project_opening_sized",
				p.ProjectIndex, p.ProjectTotal, p.Project,
				formatBinaryBytes(p.StoreBytes),
				projStr, totalStr,
			)
			if fits(sized) {
				return sized
			}
		}
		plain := config.Text(
			"server.startup_project_opening",
			p.ProjectIndex, p.ProjectTotal, p.Project,
			projStr, totalStr,
		)
		if fits(plain) {
			return plain
		}
		opening := func(project string) string {
			return config.Text(
				"server.startup_project_opening_compact",
				p.ProjectIndex, p.ProjectTotal, project, projStr, totalStr,
			)
		}
		if line, ok := tryFitProject(opening, 2); ok {
			return line
		}
		return clamp(opening(p.Project))
	default:
		return clamp(config.Text("server.startup_step_projects", formatElapsed(totalElapsed)))
	}
}

func migrationPhaseLabel(phase string) string {
	switch phase {
	case MigrationPhaseScanning:
		return config.Text("server.startup_phase_scanning")
	case MigrationPhaseWriting:
		return config.Text("server.startup_phase_writing")
	case MigrationPhaseChecking:
		return config.Text("server.startup_phase_checking")
	case MigrationPhaseFinishing:
		return config.Text("server.startup_phase_finishing")
	default:
		return phase
	}
}

func formatCount(n int64) string {
	if n < 0 {
		return "-" + formatCount(-n)
	}
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func formatBinaryBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	for i, u := range units {
		value /= unit
		if value < unit || i == len(units)-1 {
			return fmt.Sprintf("%.1f %s", value, u)
		}
	}
	return ""
}

func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int64(d / time.Second)
	hours := total / 3600
	mins := (total % 3600) / 60
	secs := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, mins, secs)
	}
	return fmt.Sprintf("%d:%02d", mins, secs)
}
