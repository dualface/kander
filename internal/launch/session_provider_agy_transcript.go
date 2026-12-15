package launch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
)

const (
	agyDiscoverWait          = 30 * time.Second
	agyTranscriptHeaderLimit = 256 << 10

	agyUserRequestOpen  = "<USER_REQUEST>\n"
	agyUserRequestClose = "\n</USER_REQUEST>"
)

type agyTranscriptSessionProvider struct{}

func init() { registerSessionProvider(agyTranscriptSessionProvider{}) }

func (agyTranscriptSessionProvider) Mode() string    { return "hook:agy-transcript" }
func (agyTranscriptSessionProvider) Resumable() bool { return true }
func (agyTranscriptSessionProvider) Persists() bool  { return true }

func (agyTranscriptSessionProvider) Failures() discoveryFailures {
	return discoveryFailures{
		None:    "launch.the_newly_started_session_has_not_appeared_yet",
		Several: "launch.multiple_new_sessions_appeared_during_launch",
	}
}

func (agyTranscriptSessionProvider) Wait(l sessionLaunch) time.Duration {
	return l.budget(agyDiscoverWait)
}

func (agyTranscriptSessionProvider) Interval(sessionLaunch) time.Duration {
	return notifyPollInterval
}

func (agyTranscriptSessionProvider) Snapshot(l sessionLaunch) (map[string]struct{}, error) {
	root, err := agyBrainRoot()
	if err != nil {
		return nil, launchError("launch.session_list_failed", err.Error())
	}
	ctx, cancel := probe.TimeoutContext(l.budget(sessionDiscoverWait))
	defer cancel()
	ids, err := agyConversationIDs(ctx, root)
	if err != nil {
		return nil, launchError("launch.session_list_failed", err.Error())
	}
	previous := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		previous[id] = struct{}{}
	}
	return previous, nil
}

func (agyTranscriptSessionProvider) Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error) {
	root, err := agyBrainRoot()
	if err != nil {
		return nil, err
	}
	return &agyTranscriptScan{root: root, previous: previous, prompt: l.Prompt, settled: map[string]struct{}{}}, nil
}

func agyBrainRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(home, ".gemini", "antigravity-cli", "brain"))
}

func agyConversationIDs(ctx context.Context, root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if entry.IsDir() && config.ValidSessionReference(entry.Name()) {
			ids = append(ids, entry.Name())
		}
	}
	return ids, nil
}

func agyFirstRequestMatches(root, id, prompt string) (match, retry bool, err error) {
	path := filepath.Join(root, id, ".system_generated", "logs", "transcript.jsonl")
	line, retry, err := readFirstJSONLine(root, path, agyTranscriptHeaderLimit)
	if err != nil || line == nil {
		return false, retry, err
	}
	var step struct {
		Source  string `json:"source"`
		Type    string `json:"type"`
		Content string `json:"content"`
	}
	if json.Unmarshal(line, &step) != nil || step.Source != "USER_EXPLICIT" || step.Type != "USER_INPUT" {
		return false, false, nil
	}
	body, ok := strings.CutPrefix(step.Content, agyUserRequestOpen)
	if !ok {
		return false, false, nil
	}
	request, _, closed := strings.Cut(body, agyUserRequestClose)
	return closed && request == prompt, false, nil
}

type agyTranscriptScan struct {
	root     string
	previous map[string]struct{}
	prompt   string
	settled  map[string]struct{}
}

func (s *agyTranscriptScan) Candidates(ctx context.Context) ([]string, error) {
	if s.prompt == "" {
		return nil, nil
	}
	ids, err := agyConversationIDs(ctx, s.root)
	if err != nil {
		return nil, err
	}
	return scanUnseenSessions(slices.Values(ids), s.previous, s.settled, func(id string) (bool, bool, error) {
		return agyFirstRequestMatches(s.root, id, s.prompt)
	})
}
