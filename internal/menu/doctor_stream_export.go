package menu

import (
	"context"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/internal/config"
)

const (
	DoctorSectionHeader = "header"
	DoctorSectionResult = "result"
	DoctorSectionFiles  = sectionFiles
)

type DoctorStreamOutcome struct {
	Healthy  bool
	Canceled bool
}

var doctorStreamMu sync.Mutex

var doctorStreamRun = func(show func(ReportLine)) bool {
	run := directDoctorRun(CheckTerminalTools(), pathKanderBinaries(), false)
	run.ReadOnly = true
	return runDoctor(run, reportStyle{Symbols: true}, show).Healthy
}

func StreamDoctorReadOnly(ctx context.Context, show func(ReportLine)) DoctorStreamOutcome {
	doctorStreamMu.Lock()
	defer doctorStreamMu.Unlock()
	if ctx.Err() != nil {
		return DoctorStreamOutcome{Canceled: true}
	}
	tracker := doctorSectionTracker{current: DoctorSectionHeader}
	forward := func(line ReportLine) {
		if ctx.Err() != nil {
			return
		}
		line.Section = tracker.sectionOf(line)
		if show != nil {
			show(line)
		}
	}
	healthy := doctorStreamRun(forward)
	return DoctorStreamOutcome{Healthy: healthy, Canceled: ctx.Err() != nil}
}

type doctorSectionTracker struct {
	current string
}

func (t *doctorSectionTracker) sectionOf(line ReportLine) string {
	switch {
	case line.Level == LevelInfo && line.Text == strings.Repeat("─", reportWidth):
		if t.current != DoctorSectionHeader {
			t.current = DoctorSectionResult
		}
	case line.Level == LevelNote:
		for _, section := range append(append([]string{}, doctorSections...), sectionFiles) {
			title := sectionTitle(section)
			if section == sectionFiles {
				title = config.Text("setup.section_files")
			}
			if title != "" && strings.HasPrefix(line.Text, title) {
				t.current = section
				break
			}
		}
	}
	return t.current
}
