package launch

import (
	"context"
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/internal/terminal"
)

var paneEntryTimeout = terminal.DefaultReadyTimeout

func validateStartupDirectory(dir string) error {
	if err := rejectPaneControlChars(dir); err != nil {
		return launchError("launch.startup_directory_unusable", strconv.Quote(dir), err.Error())
	}
	info, err := os.Stat(dir)
	if err != nil {
		return launchError("launch.startup_directory_unusable", strconv.Quote(dir), err.Error())
	}
	if !info.IsDir() {
		return launchError("launch.startup_directory_unusable", strconv.Quote(dir), t("launch.startup_directory_is_not_a_directory"))
	}
	return nil
}

func quotedPaneCwd(dir string) string {
	if runtimeWindows() {
		return ""
	}
	return posixQuote(dir)
}

type paneEntry int

const (
	paneEntered paneEntry = iota
	paneGone
	paneDead
	paneUnconfirmed
)

func watchPaneEntry(plan LaunchPlan, pane, dir string) (paneEntry, error) {
	backend := plan.backend()
	reader, ok := backend.(terminal.PaneDirectoryReader)
	if !ok {
		return paneEntered, nil
	}
	timeout := plan.launchTimeout(paneEntryTimeout)
	deadline := time.Now().Add(timeout)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	conn := probeConn(plan)
	for {
		if err := plan.interruption(); err != nil {
			return paneUnconfirmed, err
		}
		directory, err := reader.PaneDirectory(ctx, conn, pane)
		if errors.Is(err, terminal.ErrUnsupported) {
			return paneEntered, nil
		}
		if err == nil && matchesSessionDirectory(directory, dir) {
			return paneEntered, nil
		}
		facts, err := backend.PaneFacts(ctx, conn, pane)
		switch {
		case err != nil:
		case facts.Gone:
			return paneGone, nil
		case facts.Dead == "1":
			return paneDead, nil
		case plan.agentDef.MatchesProcessName(facts.Command):
			return paneEntered, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return paneUnconfirmed, nil
		}
		sleepFn(min(notifyPollInterval, remaining))
	}
}
