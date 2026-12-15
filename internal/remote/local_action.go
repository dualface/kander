package remote

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
)

type LocalAction struct {
	Schema        int               `json:"schema"`
	Kind          string            `json:"kind"`
	ExecutionID   string            `json:"execution_id"`
	Phase         string            `json:"phase"`
	ClaimKey      string            `json:"claim_key,omitempty"`
	ClaimInput    *api.ClaimRequest `json:"claim_input,omitempty"`
	PreviousProof *client.Claim     `json:"previous_proof,omitempty"`
	Takeover      bool              `json:"takeover,omitzero"`
	TaskID        string            `json:"task_id,omitempty"`
	Session       string            `json:"session,omitempty"`
	Window        string            `json:"window,omitempty"`
	TaskFile      string            `json:"task_file,omitempty"`
	AgentPID      int               `json:"agent_pid,omitzero"`
	AgentStart    string            `json:"agent_start,omitempty"`
	BootID        string            `json:"boot_id,omitempty"`
	Result        json.RawMessage   `json:"result,omitempty"`

	CodeMode string `json:"code_mode,omitempty"`

	AgentCommand string `json:"agent_command,omitempty"`

	AllocationState string `json:"allocation_state,omitempty"`
}

const (
	AgentCommandPending = "pending"
	AgentCommandSent    = "sent"
)

const (
	AllocationPending = "allocating"
	AllocationReady   = "ready"
)

type ActionJournal struct {
	Value LocalAction
	Path  string
	save  func() error
	sync  func() error
	close func() error
}

func (a *ActionJournal) Save() error { return a.save() }

func (a *ActionJournal) LockHeld() bool { return a.close != nil }

func (a *ActionJournal) Close() error {
	if !a.LockHeld() {
		return nil
	}
	release := a.close
	a.close = nil
	return release()
}

var syncActionFile = fs.SyncFile

func UseActionSyncForTest(sync func(root, path string) error) (restore func()) {
	previous := syncActionFile
	syncActionFile = sync
	return func() { syncActionFile = previous }
}

func (a *ActionJournal) SaveDurable() error {
	if err := a.save(); err != nil {
		return err
	}
	return a.sync()
}

func (s *Session) BeginAction(kind string, logical any) (journal *ActionJournal, fresh bool, err error) {
	return s.beginAction(kind, logical, true)
}

func actionName(kind string, logical any) (string, error) {
	data, err := json.Marshal(struct {
		Kind  string
		Input any
	}{kind, logical})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) + ".json", nil
}

func decodeAction(data []byte, kind string) (LocalAction, error) {
	var action LocalAction
	if err := json.Unmarshal(data, &action); err != nil || action.Schema != 1 || action.Kind != kind || !api.ValidIdentity(action.ExecutionID) {
		return LocalAction{}, errors.New(config.Text("remote.launch_receipt_damaged"))
	}
	return action, nil
}

func (s *Session) PeekAction(kind string, logical any) (action LocalAction, found bool, err error) {
	return peekAction(s.Home, filepath.Join(s.Home, "projects", projectNamespace(s.ServerURL, s.Info.ID)), kind, logical)
}

func (s *Session) TaskLaunchFile(ctx context.Context, credential Credential) (string, error) {
	var taskFile string
	err := s.readLaunchActions(ctx, func(_ string, data []byte) error {
		var action LocalAction
		if err := json.Unmarshal(data, &action); err != nil {
			return errors.New(config.Text("remote.launch_receipt_damaged"))
		}
		if action.Kind != "task-launch" || action.ExecutionID != credential.ExecutionID {
			return nil
		}
		if action.Schema != 1 || action.TaskID == "" {
			return errors.New(config.Text("remote.launch_receipt_damaged"))
		}
		if action.TaskID != credential.TaskID {
			return nil
		}
		if taskFile != "" || action.Window != credential.Window || !filepath.IsAbs(action.TaskFile) {
			return errors.New(config.Text("remote.launch_receipt_damaged"))
		}
		taskFile = action.TaskFile
		return nil
	})
	if err != nil {
		return "", err
	}
	return taskFile, nil
}

func (s *Session) launchActionsDir() string {
	return filepath.Join(s.Home, "projects", projectNamespace(s.ServerURL, s.Info.ID), "launch-actions")
}

func (s *Session) readLaunchActions(ctx context.Context, visit func(name string, data []byte) error) error {
	return walkJSONEntries(s.Home, s.launchActionsDir(), false, func(name, path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, found, err := fs.ReadRegularFileIfExists(s.Home, path)
		if err != nil || !found {
			return err
		}
		return visit(name, data)
	})
}

func peekAction(home, root, kind string, logical any) (action LocalAction, found bool, err error) {
	name, err := actionName(kind, logical)
	if err != nil {
		return action, false, err
	}
	data, found, err := fs.ReadRegularFileIfExists(home, filepath.Join(root, "launch-actions", name))
	if err != nil || !found {
		return action, false, err
	}
	action, err = decodeAction(data, kind)
	return action, err == nil, err
}

type ReadOnlyHost struct {
	home, serverURL, projectID string
}

func LookupHost(ctx context.Context, cfg *config.Config) (host *ReadOnlyHost, nothing bool, err error) {
	if cfg == nil || cfg.Project.Name == "" {
		return nil, false, ErrNotConfigured
	}
	home, err := Home()
	if err != nil {
		return nil, false, err
	}
	id, found, err := readClientID(home, false)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, true, nil
	}
	serverURL := config.ServerURL(cfg)
	c, err := client.New(serverURL, id)
	if err != nil {
		return nil, false, err
	}
	project, err := c.ProjectByName(ctx, cfg.Project.Name)
	if err != nil {
		var refused *api.Error
		if errors.As(err, &refused) && refused.Code == api.CodeNotFound {
			return nil, true, nil
		}
		return nil, false, unreachableWithSources(err, cfg, "")
	}
	return &ReadOnlyHost{home: home, serverURL: serverURL, projectID: project.ID}, false, nil
}

func (h *ReadOnlyHost) PeekAction(kind string, logical any) (action LocalAction, found bool, err error) {
	return peekAction(h.home, filepath.Join(h.home, "projects", projectNamespace(h.serverURL, h.projectID)), kind, logical)
}

type ActionGate func(existing *LocalAction) error

func (s *Session) BeginActionGated(kind string, logical any, retryFailed bool, gate ActionGate) (journal *ActionJournal, fresh bool, err error) {
	return s.beginActionGated(kind, logical, retryFailed, gate)
}

func (s *Session) beginAction(kind string, logical any, retryFailed bool) (journal *ActionJournal, fresh bool, err error) {
	return s.beginActionGated(kind, logical, retryFailed, nil)
}

func (s *Session) beginActionGated(kind string, logical any, retryFailed bool, gate ActionGate) (journal *ActionJournal, fresh bool, err error) {
	name, err := actionName(kind, logical)
	if err != nil {
		return nil, false, err
	}
	root, err := s.LocalDataRoot()
	if err != nil {
		return nil, false, err
	}
	dir := filepath.Join(root, "launch-actions")
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return nil, false, err
	}
	path := filepath.Join(dir, name)
	file, err := fs.OpenLockFile(s.Home, path+".lock")
	if err != nil {
		return nil, false, err
	}
	lock, err := fs.LockExclusive(file)
	if err != nil {
		_ = file.Close()
		return nil, false, err
	}
	journal = &ActionJournal{Path: path, close: func() error { return errors.Join(lock.Unlock(), file.Close()) }}
	journal.save = func() error { return writeJSON(s.Home, path, journal.Value) }
	journal.sync = func() error { return syncActionFile(s.Home, path) }
	previous, found, err := fs.ReadRegularFileIfExists(s.Home, path)
	if err != nil {
		_ = journal.Close()
		return nil, false, err
	}
	var existing *LocalAction
	if found {
		stored, err := decodeAction(previous, kind)
		if err != nil {
			_ = journal.Close()
			return nil, false, err
		}
		existing = &stored
	}
	if gate != nil {
		if err := gate(existing); err != nil {
			_ = journal.Close()
			return nil, false, err
		}
	}
	if existing != nil && !(retryFailed && existing.failedAttempt()) {
		journal.Value = *existing
		return journal, false, nil
	}
	journal.Value, err = newPreparedAction(kind)
	if err != nil {
		_ = journal.Close()
		return nil, false, err
	}
	if err := journal.Save(); err != nil {
		_ = journal.Close()
		return nil, false, err
	}
	return journal, true, nil
}

var launchPhases = [...]string{
	receipt.PhaseAbsent:            "",
	receipt.PhasePrepared:          "prepared",
	receipt.PhaseAllocatingSession: "allocating-session",
	receipt.PhaseSessionReady:      "session-ready",
	receipt.PhaseClaimPending:      "claim-pending",
	receipt.PhaseLaunching:         "launching",
	receipt.PhasePromptAttempted:   "prompt-attempted",
	receipt.PhaseComplete:          "complete",
	receipt.PhaseFailed:            "failed",
	receipt.PhaseUnresolved:        "unresolved",
}

var launchCommands = [...]string{
	receipt.CommandUnset: "", receipt.CommandPending: AgentCommandPending, receipt.CommandSent: AgentCommandSent,
}

var launchAllocations = [...]string{
	receipt.AllocationNone: "", receipt.AllocationAllocating: AllocationPending, receipt.AllocationReady: AllocationReady,
}

func (a *LocalAction) LaunchReceipt() receipt.State {
	state := receipt.Initial(receipt.Params{})
	state.Phase = receipt.PhaseUnknown
	if i := slices.Index(launchPhases[:], a.Phase); i >= 0 {
		state.Phase = receipt.Phase(i)
	}
	if i := slices.Index(launchCommands[:], a.AgentCommand); i >= 0 {
		state.Command = receipt.Command(i)
	}
	if i := slices.Index(launchAllocations[:], a.AllocationState); i >= 0 {
		state.Allocation = receipt.Allocation(i)
	}
	state.WindowRecorded = a.Window != ""
	return state
}

func (a LocalAction) WithLaunchReceipt(next receipt.State) LocalAction {
	a.Phase = launchPhases[next.Phase]
	a.AgentCommand = launchCommands[next.Command]
	a.AllocationState = launchAllocations[next.Allocation]
	return a
}

func (a LocalAction) failedAttempt() bool {
	if a.Kind == "task-launch" {
		return receipt.Settled(a.LaunchReceipt(), receipt.Params{})
	}
	return a.Phase == "failed"
}

func newPreparedAction(kind string) (LocalAction, error) {
	a := LocalAction{Schema: 1, Kind: kind, ExecutionID: NewExecutionID()}
	if kind != "task-launch" {
		a.Phase = "prepared"
		return a, nil
	}
	params := receipt.Params{}
	next, ok := receipt.Step(receipt.Initial(params), receipt.Prepare{}, params)
	if !ok {
		return LocalAction{}, errors.New(config.Text("remote.launch_receipt_damaged"))
	}
	return a.WithLaunchReceipt(next), nil
}

const launchFailureLimit = 64 * 1024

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

func validLaunchFailure(record LaunchFailureRecord, task, execution string) bool {
	return record.Schema == 1 && !record.CreatedAt.IsZero() && record.TaskID == task && record.ExecutionID == execution
}

func pruneLaunchFailures(home, dir, task string) error {
	type retained struct {
		name string
		at   time.Time
	}
	var records []retained
	var invalid []string
	if err := walkJSONEntries(home, dir, true, func(name, path string) error {
		record, found, err := readJSONIfExists[LaunchFailureRecord](home, path)
		if err != nil {
			invalid = append(invalid, name)
			return nil
		}
		if !found {
			return nil
		}
		if !validLaunchFailure(record, task, strings.TrimSuffix(name, ".json")) {
			invalid = append(invalid, name)
			return nil
		}
		records = append(records, retained{name, record.CreatedAt})
		return nil
	}); err != nil {
		return err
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
