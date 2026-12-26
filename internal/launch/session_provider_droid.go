package launch

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
)

const droidSessionHeaderLimit = 64 << 10

type droidSessionProvider struct{}

func init() { registerSessionProvider(droidSessionProvider{}) }

func (droidSessionProvider) Mode() string    { return "hook:droid-sessions" }
func (droidSessionProvider) Resumable() bool { return true }
func (droidSessionProvider) Persists() bool  { return true }

func (droidSessionProvider) Failures() discoveryFailures {
	return discoveryFailures{
		None:    "launch.the_newly_started_session_has_not_appeared_yet",
		Several: "launch.multiple_new_sessions_appeared_during_launch",
	}
}

func (droidSessionProvider) Wait(l sessionLaunch) time.Duration {
	return l.budget(sessionDiscoverWait)
}

func (droidSessionProvider) Interval(sessionLaunch) time.Duration { return notifyPollInterval }

func (droidSessionProvider) Snapshot(l sessionLaunch) (map[string]struct{}, error) {
	return droidSessionSnapshot(l.budget(sessionDiscoverWait))
}

func (droidSessionProvider) Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error) {
	root, err := filepath.Abs(droidSessionsRoot())
	if err != nil {
		return nil, err
	}
	return &droidSessionScan{root: root, previous: previous, cwd: l.CWD, settled: map[string]struct{}{}}, nil
}

func droidSessionsRoot() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".factory", "sessions")
}

func droidSessionFiles(ctx context.Context, root string) (map[string]string, error) {
	files := map[string]string{}
	dirs, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, dir.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			id, ok := strings.CutSuffix(entry.Name(), ".jsonl")
			if !ok || !entry.Type().IsRegular() || !config.ValidSessionReference(id) {
				continue
			}
			files[id] = filepath.Join(root, dir.Name(), entry.Name())
		}
	}
	return files, nil
}

func droidSessionSnapshot(budget time.Duration) (map[string]struct{}, error) {
	root, err := filepath.Abs(droidSessionsRoot())
	if err != nil {
		return nil, err
	}
	ctx, cancel := probe.TimeoutContext(budget)
	defer cancel()
	files, err := droidSessionFiles(ctx, root)
	if err != nil {
		return nil, launchError("launch.session_list_failed", err.Error())
	}
	previous := make(map[string]struct{}, len(files))
	for id := range files {
		previous[id] = struct{}{}
	}
	return previous, nil
}

func readDroidSessionHeader(root, path, id, cwd string) (match, retry bool, err error) {
	line, retry, err := readFirstJSONLine(root, path, droidSessionHeaderLimit)
	if err != nil || line == nil {
		return false, retry, err
	}
	var header struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		CWD  string `json:"cwd"`
	}
	if json.Unmarshal(line, &header) != nil || header.Type != "session_start" || header.ID != id {
		return false, false, nil
	}
	return matchesSessionDirectory(header.CWD, cwd), false, nil
}

type droidSessionScan struct {
	root     string
	previous map[string]struct{}
	cwd      string
	settled  map[string]struct{}
}

func (s *droidSessionScan) Candidates(ctx context.Context) ([]string, error) {
	files, err := droidSessionFiles(ctx, s.root)
	if err != nil {
		return nil, err
	}
	return scanUnseenSessions(maps.Keys(files), s.previous, s.settled, func(id string) (bool, bool, error) {
		return readDroidSessionHeader(s.root, files[id], id, s.cwd)
	})
}
