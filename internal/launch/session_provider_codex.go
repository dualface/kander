package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/internal/config"
	"github.com/dualface/kander/internal/probe"
	"github.com/dualface/kander/internal/process"
)

type codexSessionProvider struct{}

func init() { registerSessionProvider(codexSessionProvider{}) }

func (codexSessionProvider) Mode() string    { return "hook:codex-rollout" }
func (codexSessionProvider) Resumable() bool { return true }
func (codexSessionProvider) Persists() bool  { return false }

func (codexSessionProvider) Failures() discoveryFailures {
	return discoveryFailures{
		None:    "launch.the_newly_started_codex_session_has_not_appeared_yet",
		Several: "launch.multiple_new_codex_sessions_appeared_during_launch",
	}
}

func (codexSessionProvider) Wait(l sessionLaunch) time.Duration {
	return l.budget(sessionDiscoverWait)
}

func (codexSessionProvider) Interval(sessionLaunch) time.Duration { return notifyPollInterval }

func (codexSessionProvider) Snapshot(sessionLaunch) (map[string]struct{}, error) {
	if err := checkCodexSessionsRoot(); err != nil {
		return nil, err
	}
	return map[string]struct{}{}, nil
}

func (codexSessionProvider) Scan(l sessionLaunch, _ map[string]struct{}) (sessionScan, error) {
	root, err := filepath.Abs(codexSessionsRoot())
	if err != nil {
		return nil, err
	}
	return codexScanner{newCodexRolloutScan(root, codexPromptPrefixes(l.TaskID), l.Start, l.CWD)}, nil
}

type codexScanner struct{ *codexRolloutScan }

func (s codexScanner) Candidates(ctx context.Context) ([]string, error) {
	previous := s.reason
	ids, err := s.candidates(ctx, nowFn())
	if err != nil {
		if !errors.Is(err, context.DeadlineExceeded) {
			s.reason = previous
			return nil, err
		}
		s.reason = max(previous, s.reason)
		if s.reason == rolloutIgnored {
			return nil, err
		}
	}
	if len(ids) > 0 {
		return ids, nil
	}
	switch s.reason {
	case rolloutLimit:
		return nil, launchError("launch.codex_rollout_limit", codexMaxBytes>>20, codexMaxRecords)
	case rolloutPromptMismatch:
		return nil, launchError("launch.codex_rollout_prompt_mismatch")
	case rolloutDirectoryMismatch:
		return nil, launchError("launch.codex_rollout_directory_mismatch")
	}
	return nil, nil
}

func (codexSessionProvider) Resolve(ctx context.Context, taskID string) (string, error) {
	return findCodexSession(ctx, taskID)
}

func (codexSessionProvider) AdoptCandidates(task string, floor time.Time, cwd string) ([]string, error) {
	root, err := filepath.Abs(codexSessionsRoot())
	if err != nil {
		return nil, err
	}
	ctx, cancel := probe.WithDefaultTimeout(context.Background())
	defer cancel()
	return newCodexRolloutScan(root, codexPromptPrefixes(task), floor, cwd).candidates(ctx, nowFn())
}

const codexRolloutNameSkew = 26 * time.Hour

const codexRolloutNameLayout = "2006-01-02T15-04-05"

func checkCodexSessionsRoot() error {
	root := codexSessionsRoot()
	info, err := os.Stat(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !info.IsDir() {
		return launchError("launch.codex_sessions_directory_not_found_cannot_resume_with_context", root)
	}
	return nil
}

func codexCandidateDays(launchStart, now time.Time) []string {
	first := launchStart.UTC().AddDate(0, 0, -1)
	last := now.UTC().AddDate(0, 0, 1)
	day := time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, time.UTC)
	var days []string
	for !day.After(last) {
		days = append(days, filepath.FromSlash(day.Format("2006/01/02")))
		day = day.AddDate(0, 0, 1)
	}
	return days
}

func codexRolloutNameTime(base string) (time.Time, bool) {
	rest, ok := strings.CutPrefix(base, "rollout-")
	if !ok || len(rest) < len(codexRolloutNameLayout) {
		return time.Time{}, false
	}
	named, err := time.Parse(codexRolloutNameLayout, rest[:len(codexRolloutNameLayout)])
	return named, err == nil
}

type rolloutRejection uint8

const (
	rolloutIgnored rolloutRejection = iota
	rolloutDirectoryMismatch
	rolloutPromptMismatch
	rolloutLimit
)

type codexRolloutScan struct {
	root        string
	prefixes    []string
	launchStart time.Time
	cwd         string
	reason      rolloutRejection
	settled     map[string]rolloutRejection
	opened      int
}

func newCodexRolloutScan(root string, prefixes []string, launchStart time.Time, cwd string) *codexRolloutScan {
	return &codexRolloutScan{
		root:        root,
		prefixes:    prefixes,
		launchStart: launchStart.Truncate(time.Millisecond),
		cwd:         cwd,
		settled:     map[string]rolloutRejection{},
	}
}

func (s *codexRolloutScan) candidates(ctx context.Context, now time.Time) ([]string, error) {
	s.reason = rolloutIgnored
	var sessions []string
	seen := map[string]struct{}{}
	for _, day := range codexCandidateDays(s.launchStart, now) {
		entries, err := os.ReadDir(filepath.Join(s.root, day))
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
			id, err := s.check(ctx, filepath.Join(s.root, day, entry.Name()), entry)
			if err != nil {
				return nil, err
			}
			if id == "" {
				continue
			}
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				sessions = append(sessions, id)
			}
		}
	}
	return sessions, nil
}

func (s *codexRolloutScan) check(ctx context.Context, path string, entry os.DirEntry) (string, error) {
	if reason, ok := s.settled[path]; ok {
		s.reason = max(s.reason, reason)
		return "", nil
	}
	base := entry.Name()
	if !entry.Type().IsRegular() || !strings.HasPrefix(base, "rollout-") || !strings.HasSuffix(base, ".jsonl") {
		s.settled[path] = rolloutIgnored
		return "", nil
	}
	if named, ok := codexRolloutNameTime(base); ok && named.Before(s.launchStart.Add(-codexRolloutNameSkew)) {
		s.settled[path] = rolloutIgnored
		return "", nil
	}
	info, err := entry.Info()
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	s.opened++
	session, err := readRolloutSession(ctx, s.root, process.OpenFile{Path: path, Info: info}, s.prefixes, s.cwd, s.launchStart)
	if err != nil {
		var mismatch *sessionDirectoryMismatch
		if errors.As(err, &mismatch) {
			s.reason = max(s.reason, rolloutDirectoryMismatch)
			s.settled[path] = rolloutDirectoryMismatch
			return "", nil
		}
		return "", err
	}
	if session.limited {
		s.reason = rolloutLimit
		s.settled[path] = rolloutLimit
		return "", nil
	}
	if session.id == "" {
		return "", nil
	}
	if session.stale {
		s.settled[path] = rolloutIgnored
		return "", nil
	}
	if !session.bound {
		s.reason = max(s.reason, rolloutPromptMismatch)
		return "", nil
	}
	return session.id, nil
}

func codexSessionsRoot() string {
	home := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if home == "" {
		userHome, _ := os.UserHomeDir()
		home = filepath.Join(userHome, ".codex")
	}
	return filepath.Join(home, "sessions")
}

var legacyPromptHeads = map[string][]string{
	"start":    {"执行 Kanban 任务 %s", "Kanban タスク %s を実行します"},
	"resume":   {"继续 Kanban 任务 %s", "Kanban タスク %s を再開します"},
	"takeover": {"接管 Kanban 任务 %s", "Kanban タスク %s を引き継ぎます"},
}

func promptPrefixes(taskID string, kinds ...string) []string {
	paths, err := currentInstallPaths()
	if err != nil {
		paths = config.InstallPaths{}
	}
	var out []string
	for _, kind := range kinds {
		var heads []string
		if head, err := promptHead(paths, kind, taskID, "", 0); err == nil {
			heads = append(heads, strings.TrimSuffix(head, "."))
		}
		for _, legacy := range legacyPromptHeads[kind] {
			heads = append(heads, fmt.Sprintf(legacy, taskID))
		}
		for _, head := range heads {
			out = append(out, head+";", head+".")
		}
	}
	return out
}

func takeoverPromptPrefixes(taskID string) []string {
	return promptPrefixes(taskID, "takeover")
}

func codexPromptPrefixes(taskID string) []string {
	return promptPrefixes(taskID, "start", "resume", "takeover")
}

func startsWithAny(text string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(text, p) {
			return true
		}
	}
	return false
}

func codexRolloutMentionsTask(ctx context.Context, path string, prefixes []string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	stream := newRolloutStream(file)
	var id string
	mentioned := false
	for {
		var record rolloutRecord
		if !stream.next(ctx, &record) {
			break
		}
		if record.Type == "session_meta" {
			id = record.Payload.ID
		} else if record.matchesPrompt(ctx, prefixes, true) {
			mentioned = true
		}
		if id != "" && mentioned {
			return id
		}
	}
	return ""
}

type fileInfo struct {
	path string
	mod  time.Time
}

func codexSessionsForTask(ctx context.Context, taskID string) ([]string, error) {
	root, err := filepath.Abs(codexSessionsRoot())
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, launchError(
			"launch.codex_sessions_directory_not_found_cannot_resume_with_context", root,
		)
	}
	var files []fileInfo
	_ = filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || fi.IsDir() {
			return nil
		}
		base := filepath.Base(path)
		if strings.HasPrefix(base, "rollout-") && strings.HasSuffix(base, ".jsonl") {
			files = append(files, fileInfo{path: path, mod: fi.ModTime()})
		}
		return nil
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(files, func(a, b fileInfo) int { return b.mod.Compare(a.mod) })
	prefixes := codexPromptPrefixes(taskID)
	var sessions []string
	seen := map[string]struct{}{}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id := codexRolloutMentionsTask(ctx, f.path, prefixes)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if id != "" && sessionReferenceRe.MatchString(id) {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				sessions = append(sessions, id)
			}
		}
	}
	return sessions, nil
}

func findCodexSession(ctx context.Context, taskID string) (string, error) {
	sessions, err := codexSessionsForTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	if len(sessions) > 0 {
		return sessions[0], nil
	}
	root := codexSessionsRoot()
	return "", launchError(
		"launch.no_codex_execution_session_started_for_was_found_under", root, taskID,
	)
}

func (codexSessionProvider) Prove(ctx context.Context, files process.ProcessFiles, task, reference, cwd string) (sessionProof, error) {
	root, err := filepath.Abs(codexSessionsRoot())
	if err != nil || files.Identity == "" {
		return sessionProof{}, repairError("launch.session_repair_binding_missing")
	}
	var proof sessionProof
	seen := make(map[string]bool)
	prefixes := codexPromptPrefixes(task)
	for _, observed := range files.Files {
		if err := ctx.Err(); err != nil {
			return sessionProof{}, err
		}
		path := observed.Path
		base := filepath.Base(path)
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsAbs(path) || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || !strings.HasPrefix(base, "rollout-") || !strings.HasSuffix(base, ".jsonl") || seen[path] {
			continue
		}
		seen[path] = true
		id, err := readOpenSession(ctx, root, observed, prefixes, cwd)
		if err != nil {
			return sessionProof{}, err
		}
		if id == "" {
			continue
		}
		if proof.reference != "" {
			return sessionProof{}, repairError("launch.session_repair_binding_ambiguous")
		}
		proof = sessionProof{reference: id, process: files.Identity, path: path, info: observed.Info}
	}
	if proof.reference == "" {
		return sessionProof{}, repairError("launch.session_repair_binding_missing")
	}
	if reference != "" && proof.reference != reference {
		return sessionProof{}, repairError("launch.session_repair_binding_mismatch")
	}
	return proof, nil
}

func rolloutCreatedAt(payload, record string) time.Time {
	for _, value := range []string{payload, record} {
		if value == "" {
			continue
		}
		created, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return time.Time{}
		}
		return created
	}
	return time.Time{}
}
