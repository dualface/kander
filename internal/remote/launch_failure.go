package remote

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
)

const launchFailureLimit = 64 * 1024

// LaunchFailureRecord is one host-private launch diagnostic. Screens never
// travel to the service; the rollback reason is supplied separately.
type LaunchFailureRecord struct {
	Schema         int                `json:"schema"`
	CreatedAt      time.Time          `json:"created_at"`
	TaskID         string             `json:"task_id"`
	ExecutionID    string             `json:"execution_id"`
	Generation     uint64             `json:"generation"`
	Verb           string             `json:"verb"`
	Takeover       bool               `json:"takeover"`
	Agent          string             `json:"agent"`
	Launcher       string             `json:"launcher"`
	Window         string             `json:"window"`
	Outcome        string             `json:"outcome"`
	Code           string             `json:"code"`
	Phase          string             `json:"phase"`
	Error          string             `json:"error"`
	ErrorTruncated bool               `json:"error_truncated"`
	Observations   LaunchObservations `json:"observations"`
	Screen         LaunchScreen       `json:"screen"`
	KanderVersion  string             `json:"kander_version"`
}

// LaunchObservations retains the last facts and errors of the readiness probes.
type LaunchObservations struct {
	RenameSend       LaunchRenameSend `json:"rename_send"`
	ObserveCount     int              `json:"observe_count"`
	ObserveErrors    int              `json:"observe_errors"`
	LastObserveError string           `json:"last_observe_error"`
	LastFacts        LaunchPaneFacts  `json:"last_facts"`
	DraftVisible     bool             `json:"draft_visible"`
	BlockedReason    string           `json:"blocked_reason"`
}

type LaunchRenameSend struct {
	StartedAt  time.Time `json:"started_at"`
	DurationMS int64     `json:"duration_ms"`
	Error      string    `json:"error"`
}

type LaunchPaneFacts struct {
	App    string `json:"app"`
	Status string `json:"status"`
	Gone   bool   `json:"gone"`
}

type LaunchScreen struct {
	Text          string    `json:"text"`
	Source        string    `json:"source"`
	Truncated     bool      `json:"truncated"`
	MissingReason string    `json:"missing_reason"`
	CapturedAt    time.Time `json:"captured_at"`
}

func prefixDiagnostic(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

func tailDiagnostic(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	start := len(text) - limit
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[start:]
}

func encodeLaunchFailure(record LaunchFailureRecord) ([]byte, error) {
	record.Schema = 1
	clean := record.Error
	record.ErrorTruncated = record.ErrorTruncated || len(clean) > 4096
	record.Error = prefixDiagnostic(clean, 4096)
	clean = record.Screen.Text
	record.Screen.Truncated = record.Screen.Truncated || len(clean) > 8192
	record.Screen.Text = tailDiagnostic(clean, 8192)
	texts := []*string{&record.Verb, &record.Agent, &record.Launcher, &record.Window, &record.Outcome, &record.Code, &record.Phase, &record.KanderVersion, &record.Screen.Source, &record.Screen.MissingReason, &record.Observations.RenameSend.Error, &record.Observations.LastObserveError, &record.Observations.BlockedReason, &record.Observations.LastFacts.App, &record.Observations.LastFacts.Status}
	for _, value := range texts {
		*value = prefixDiagnostic(*value, 1024)
	}
	for {
		data, err := json.MarshalIndent(record, "", "  ")
		if err != nil {
			return nil, err
		}
		data = append(data, '\n')
		if len(data) <= launchFailureLimit {
			return data, nil
		}
		// JSON escaping can expand otherwise bounded text by six times.
		switch {
		case record.Error != "":
			record.Error = prefixDiagnostic(record.Error, len(record.Error)/2)
			record.ErrorTruncated = true
		case record.Screen.Text != "":
			record.Screen.Text = tailDiagnostic(record.Screen.Text, len(record.Screen.Text)/2)
			record.Screen.Truncated = true
		default:
			return nil, errors.New("launch diagnostic exceeds size limit")
		}
	}
}

// WriteLaunchFailure writes an already sanitized, bounded private record and keeps the newest ten
// valid records of the card. Invalid records stay and are reported in the error. A failure is
// advisory to the launch caller.
func WriteLaunchFailure(session *Session, record LaunchFailureRecord) (string, error) {
	if !api.ValidIdentity(record.TaskID) || !api.ValidIdentity(record.ExecutionID) || len(record.TaskID) > 255 || len(record.ExecutionID) > 255 {
		return "", errors.New("invalid launch diagnostic identity")
	}
	data, err := encodeLaunchFailure(record)
	if err != nil {
		return "", err
	}
	root, err := session.LocalDataRoot()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "launch-failures", record.TaskID)
	if err := fs.EnsurePrivateDirectory(session.Home, dir, true); err != nil {
		return "", err
	}
	path := filepath.Join(dir, record.ExecutionID+".json")
	if err := fs.WriteTextAtomicPrivate(session.Home, path, string(data), true); err != nil {
		return "", err
	}
	return path, pruneLaunchFailures(session.Home, dir, record.TaskID)
}

// validLaunchFailure reports whether record is what the writer stored for task and execution.
// Retention and gc never delete other files: nothing in them can be trusted as a creation time.
func validLaunchFailure(record LaunchFailureRecord, task, execution string) bool {
	return record.Schema == 1 && !record.CreatedAt.IsZero() && record.TaskID == task && record.ExecutionID == execution
}

func pruneLaunchFailures(home, dir, task string) error {
	entries, err := fs.ListDirectory(home, dir)
	if err != nil {
		return err
	}
	type retained struct {
		name string
		at   time.Time
	}
	var records []retained
	var invalid []string
	for _, entry := range entries {
		if entry.Kind != fs.KindFile || !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		data, found, err := fs.ReadRegularFileIfExists(home, filepath.Join(dir, entry.Name))
		if err != nil {
			invalid = append(invalid, entry.Name)
			continue
		}
		if !found {
			continue
		}
		var record LaunchFailureRecord
		if json.Unmarshal(data, &record) != nil || !validLaunchFailure(record, task, strings.TrimSuffix(entry.Name, ".json")) {
			invalid = append(invalid, entry.Name)
			continue
		}
		records = append(records, retained{entry.Name, record.CreatedAt})
	}
	slices.SortFunc(records, func(a, b retained) int { return cmp.Or(a.at.Compare(b.at), strings.Compare(a.name, b.name)) })
	for _, record := range records[:max(0, len(records)-10)] {
		if _, err := fs.RemoveRegularFileIfExists(home, filepath.Join(dir, record.name)); err != nil {
			return err
		}
	}
	if len(invalid) > 0 {
		slices.Sort(invalid)
		return fmt.Errorf("launch diagnostics: kept invalid records: %s", strings.Join(invalid, ", "))
	}
	return nil
}
