package tui

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
)

func (a *App) captureRestartState(fromVersion string) tuiRestartState {
	view := "board"
	detailTaskID := ""
	detailScroll := 0
	overviewProjectID := ""
	if a.Overview != nil {
		view = "overview"
		overviewProjectID = a.Overview.selectedID
	} else if a.Detail != nil {
		view = "detail"
		detailTaskID = a.Detail.TaskID
		detailScroll = max(0, a.DetailScroll)
	}
	selectedTaskID := ""
	if selected := a.Model.SelectedTask(); selected != nil {
		selectedTaskID = selected.TaskID
	}
	return tuiRestartState{
		Schema:            restartStateSchema,
		FromVersion:       fromVersion,
		SavedAt:           a.Now().UTC(),
		View:              view,
		ColumnState:       a.Model.CurrentState(),
		SelectedTaskID:    selectedTaskID,
		ShowArchived:      a.Model.ShowArchived,
		Query:             a.Model.Query,
		DetailTaskID:      detailTaskID,
		DetailScroll:      detailScroll,
		OverviewProjectID: overviewProjectID,
		ChatDraft:         a.chatDraft,
	}
}

func (a *App) applyRestartState(state *tuiRestartState) {
	if state == nil {
		return
	}
	a.chatDraft = state.ChatDraft
	a.Model.ShowArchived = state.ShowArchived
	a.Model.Query = state.Query
	a.Model.Normalize()

	if state.ColumnState != "" {
		a.Model.FocusState(state.ColumnState)
	}
	if state.SelectedTaskID != "" {
		a.Model.selectTaskByID(state.SelectedTaskID, a.Model.CurrentState())
	}
	a.Model.Normalize()

	switch state.View {
	case "detail":
		if state.DetailTaskID != "" {
			if idx := slices.IndexFunc(a.Model.Tasks, func(task Task) bool { return task.TaskID == state.DetailTaskID }); idx >= 0 {
				task := a.Model.Tasks[idx]
				a.Detail = &task
				a.DetailScroll = max(0, state.DetailScroll)
				a.DetailCursor = [2]int{0, 0}
				a.detailCursorRestore = true
				a.resetDetailSearch()
				a.resetMouseSelection()
				a.Model.DetailError = ""
				a.clampDetailCursor()
				a.requestDetailRead(task.TaskID)
			}
		}
	case "overview":
		a.openOverview()
		if a.Overview != nil && state.OverviewProjectID != "" {
			a.Overview.selectedID = state.OverviewProjectID
		}
	}
}

func (a *App) focusBoardTaskByID(taskID string, clearFilterIfHidden bool) bool {
	if a.Model == nil || taskID == "" {
		return false
	}
	if a.Model.selectTaskByID(taskID, "") {
		a.Model.Normalize()
		return true
	}
	idx := slices.IndexFunc(a.Model.Tasks, func(task Task) bool { return task.TaskID == taskID })
	if idx < 0 {
		return false
	}
	task := a.Model.Tasks[idx]
	if clearFilterIfHidden && a.Model.Query != "" && !taskMatches(task, a.Model.Query) {
		a.Model.Query = ""
	}
	if !slices.Contains(a.Model.States(), task.State) && knownState(task.State) && !a.Model.ShowArchived {
		a.Model.ShowArchived = true
	}
	a.Model.Normalize()
	return a.Model.selectTaskByID(taskID, task.State)
}

func randomRestartHex(byteLen int) string {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

func restartStateDir(clientHome string) string {
	return filepath.Join(clientHome, restartStateDirName)
}

func writeRestartState(clientHome string, state tuiRestartState) (string, error) {
	if strings.TrimSpace(clientHome) == "" {
		return "", errors.New("empty client home")
	}
	if err := fs.EnsureInheritedDirectoryPath(clientHome); err != nil {
		return "", err
	}
	dir := restartStateDir(clientHome)
	if err := fs.EnsurePrivateDirectory(clientHome, dir, true); err != nil {
		return "", err
	}
	state.Schema = restartStateSchema
	payload, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("%d-%s.json", os.Getpid(), randomRestartHex(4))
	target := filepath.Join(dir, name)
	if err := fs.WriteTextAtomicPrivate(dir, target, string(payload)+"\n", false); err != nil {
		return "", err
	}
	return target, nil
}

func isDirectChildOf(dir, target string) bool {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(target) == "" {
		return false
	}
	dirAbs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(dirAbs, targetAbs)
	if err != nil || rel == "." || rel == ".." || strings.ContainsAny(rel, `/\`) {
		return false
	}
	return true
}

func removeRestartStateFile(clientHome, stateFile string) {
	if strings.TrimSpace(clientHome) == "" || strings.TrimSpace(stateFile) == "" {
		return
	}
	dir := restartStateDir(clientHome)
	if !isDirectChildOf(dir, stateFile) {
		return
	}
	_, _ = fs.RemoveRegularFileIfExists(dir, stateFile)
}

func consumeRestartState(clientHome, stateFile string, now time.Time) *tuiRestartState {
	if strings.TrimSpace(clientHome) == "" {
		return nil
	}
	dir := restartStateDir(clientHome)
	defer cleanupStaleRestartStates(clientHome, now)

	if strings.TrimSpace(stateFile) == "" || !isDirectChildOf(dir, stateFile) {
		return nil
	}
	data, err := fs.ReadRegularFile(dir, stateFile)
	_, _ = fs.RemoveRegularFileIfExists(dir, stateFile)
	if err != nil {
		return nil
	}
	var state tuiRestartState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil
	}
	if state.Schema != restartStateSchema {
		return nil
	}
	return &state
}

func cleanupStaleRestartStates(clientHome string, now time.Time) {
	if strings.TrimSpace(clientHome) == "" {
		return
	}
	dir := restartStateDir(clientHome)
	entries, err := fs.ListDirectoryWithLinks(clientHome, dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Kind != fs.KindFile || !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		full := filepath.Join(dir, entry.Name)
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if now.Sub(info.ModTime()) > restartStateMaxAge {
			_, _ = fs.RemoveRegularFileIfExists(dir, full)
		}
	}
}

func buildRestartEnv(base []string, plan *restartExecPlan) []string {
	dropped := []string{
		envTUIRestartFrom,
		envTUIRestartTarget,
		envTUIRestartDepth,
		envTUIRestartState,
		install.EnvPostInstall,
		install.EnvPostCopy,
	}
	out := make([]string, 0, len(base)+4)
	for _, item := range base {
		key, _, ok := strings.Cut(item, "=")
		if ok && slices.ContainsFunc(dropped, func(name string) bool { return strings.EqualFold(key, name) }) {
			continue
		}
		out = append(out, item)
	}
	out = append(out,
		envTUIRestartFrom+"="+plan.FromVersion,
		envTUIRestartTarget+"="+plan.TargetVersion,
		envTUIRestartDepth+"="+strconv.Itoa(plan.NextDepth),
	)
	if plan.StateFile != "" {
		out = append(out, envTUIRestartState+"="+plan.StateFile)
	}
	return out
}
