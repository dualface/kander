package menu

import (
	"context"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestStreamDoctorSectionsFollowTitles(t *testing.T) {
	useEnglish(t)
	old := doctorStreamRun
	t.Cleanup(func() { doctorStreamRun = old })
	separator := strings.Repeat("─", reportWidth)
	doctorStreamRun = func(show func(ReportLine)) bool {
		for _, line := range []ReportLine{
			{Level: LevelNote, Text: "kander doctor  x"},
			{Level: LevelInfo, Text: separator},
			{Level: LevelInfo},
			{Level: LevelNote, Text: config.Text("setup.section_services") + " (config)"},
			{Level: LevelOK, Text: "  ok service"},
			{Level: LevelNote, Text: config.Text("setup.section_environment")},
			{Level: LevelWarning, Text: "  warn env"},
			{Level: LevelNote, Text: config.Text("setup.section_agents")},
			{Level: LevelInfo, Text: separator},
			{Level: LevelWarning, Text: "result"},
		} {
			show(line)
		}
		return true
	}
	var got []string
	outcome := StreamDoctorReadOnly(context.Background(), func(line ReportLine) { got = append(got, line.Section) })
	testassert.True(t, outcome.Healthy)
	testassert.False(t, outcome.Canceled)
	want := []string{"header", "header", "header", "services", "services", "environment", "environment", "agents", "result", "result"}
	testassert.Eq(t, strings.Join(got, ","), strings.Join(want, ","))
}

func TestStreamDoctorStopsForwardingAfterCancel(t *testing.T) {
	old := doctorStreamRun
	t.Cleanup(func() { doctorStreamRun = old })
	ctx, cancel := context.WithCancel(context.Background())
	finished := false
	doctorStreamRun = func(show func(ReportLine)) bool {
		show(ReportLine{Level: LevelOK, Text: "first"})
		cancel()
		show(ReportLine{Level: LevelOK, Text: "second"})
		finished = true
		return false
	}
	var texts []string
	outcome := StreamDoctorReadOnly(ctx, func(line ReportLine) { texts = append(texts, line.Text) })
	testassert.True(t, finished, "the run was not waited for")
	testassert.True(t, outcome.Canceled)
	testassert.Eq(t, strings.Join(texts, ","), "first")
}

func TestStreamDoctorCanceledBeforeStartRunsNothing(t *testing.T) {
	old := doctorStreamRun
	t.Cleanup(func() { doctorStreamRun = old })
	doctorStreamRun = func(func(ReportLine)) bool {
		t.Error("the doctor ran")
		return true
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	outcome := StreamDoctorReadOnly(ctx, func(ReportLine) { t.Error("a line was shown") })
	testassert.True(t, outcome.Canceled)
}
