package tui

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
)

const (
	overviewMaxConcurrency = 4
	overviewLoadTimeout    = 15 * time.Second
	overviewProjectTimeout = 8 * time.Second
	overviewMaxPages       = 50
	overviewBodyTop        = 3
)

type OverviewProject struct {
	ID           string
	Name         string
	LocalRoot    string
	Current      bool
	BacklogCount int
	TodoCount    int
	WorkingCount int
	ReviewCount  int
	BlockedCount int
	LastActivity time.Time
	Tasks        []board.TaskSummary
	Err          string
}

type OverviewSnapshot struct {
	ServerURL    string
	GeneratedAt  time.Time
	Projects     []OverviewProject
	BacklogCount int
	TodoCount    int
	WorkingCount int
	ReviewCount  int
	FailedCount  int
}

type overviewState struct {
	instance    uint64
	scroll      int
	selected    int
	selectedID  string
	hasSnapshot bool
	snapshot    OverviewSnapshot
	loading     bool
	err         string
	switching   *overviewSwitchState
	notice      string
	noticeShort string
	lastRefresh time.Time
	mouseDown   bool
	mouseDownX  int
	mouseDownY  int
}

type overviewReadResult struct {
	instance uint64
	seq      uint64
	snapshot OverviewSnapshot
	err      error
}

type overviewSource interface {
	Projects(ctx context.Context) (api.ProjectList, error)
	ListTasks(ctx context.Context, projectID string, options api.TaskListOptions) (api.TaskList, error)
}

type clientOverviewSource struct {
	client *client.Client
}

func (s clientOverviewSource) Projects(ctx context.Context) (api.ProjectList, error) {
	return s.client.Projects(ctx)
}

func (s clientOverviewSource) ListTasks(ctx context.Context, projectID string, options api.TaskListOptions) (api.TaskList, error) {
	return s.client.Project(projectID).ListWithOptions(ctx, options)
}

func newRemoteOverviewLoader(session *remote.Session) func(context.Context) (OverviewSnapshot, error) {
	return func(ctx context.Context) (OverviewSnapshot, error) {
		if session == nil || session.Client == nil {
			return OverviewSnapshot{}, errors.New(t("tui.overview_unavailable"))
		}
		snapshot, err := loadServerOverview(ctx, clientOverviewSource{client: session.Client}, session.Info.ID, session.ServerURL, time.Now)
		if err != nil {
			return OverviewSnapshot{}, err
		}
		populateOverviewLocalRoots(&snapshot, session.Home, session.ServerURL)
		return snapshot, nil
	}
}

func loadServerOverview(ctx context.Context, src overviewSource, currentProjectID, serverURL string, now func() time.Time) (OverviewSnapshot, error) {
	if src == nil {
		return OverviewSnapshot{}, errors.New(t("tui.overview_unavailable"))
	}
	if now == nil {
		now = time.Now
	}
	loadCtx, cancel := context.WithTimeout(ctx, overviewLoadTimeout)
	defer cancel()

	listed, err := src.Projects(loadCtx)
	if err != nil {
		return OverviewSnapshot{}, err
	}

	seenProjects := make(map[string]struct{}, len(listed.Projects))
	projects := make([]api.Project, 0, len(listed.Projects))
	for _, proj := range listed.Projects {
		if proj.ID == "" {
			continue
		}
		if _, dup := seenProjects[proj.ID]; dup {
			continue
		}
		seenProjects[proj.ID] = struct{}{}
		projects = append(projects, proj)
	}

	results := make([]OverviewProject, len(projects))
	completed := make([]bool, len(projects))
	if len(projects) > 0 {
		var nextIdx atomic.Int64
		workers := min(overviewMaxConcurrency, len(projects))
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for {
					if loadCtx.Err() != nil {
						return
					}
					index := int(nextIdx.Add(1) - 1)
					if index >= len(projects) {
						return
					}
					results[index] = loadOverviewProject(loadCtx, src, projects[index], currentProjectID, now)
					completed[index] = true
				}
			})
		}
		wg.Wait()
	}

	if ctx.Err() != nil {
		return OverviewSnapshot{}, ctx.Err()
	}

	for index, proj := range projects {
		if completed[index] {
			continue
		}
		errMsg := context.DeadlineExceeded.Error()
		if loadErr := loadCtx.Err(); loadErr != nil {
			errMsg = loadErr.Error()
		}
		results[index] = OverviewProject{
			ID:      proj.ID,
			Name:    cmp.Or(sanitizeOverviewText(proj.Name), proj.ID),
			Current: proj.ID == currentProjectID,
			Err:     sanitizeOverviewText(errMsg),
		}
	}

	sortOverviewProjects(results, defaultOverviewPrefs())

	snapshot := OverviewSnapshot{
		ServerURL:   serverURL,
		GeneratedAt: now(),
		Projects:    results,
	}
	for _, proj := range results {
		if proj.Err != "" {
			snapshot.FailedCount++
			continue
		}
		snapshot.BacklogCount += proj.BacklogCount
		snapshot.TodoCount += proj.TodoCount
		snapshot.WorkingCount += proj.WorkingCount
		snapshot.ReviewCount += proj.ReviewCount
	}
	return snapshot, nil
}

func overviewProjectTotal(proj OverviewProject) int {
	return proj.BacklogCount + proj.TodoCount + proj.WorkingCount + proj.ReviewCount
}

func overviewProjectInFlight(proj OverviewProject) int {
	return proj.WorkingCount + proj.ReviewCount
}

func overviewProjectUnstarted(proj OverviewProject) int {
	return proj.BacklogCount + proj.TodoCount
}

func overviewSortBucket(proj OverviewProject, mode overviewSortMode) int {
	switch mode {
	case overviewSortName:
		return 0
	case overviewSortRecent:
		switch {
		case proj.Err == "" && !proj.LastActivity.IsZero():
			return 0
		case proj.Err != "":
			return 1
		default:
			return 2
		}
	default:
		switch {
		case proj.Err == "" && overviewProjectTotal(proj) > 0:
			return 0
		case proj.Err != "":
			return 1
		default:
			return 2
		}
	}
}

func compareOverviewProjects(a, b OverviewProject, prefs overviewPrefs) int {
	aPinned := prefs.isPinned(a.ID)
	bPinned := prefs.isPinned(b.ID)
	if aPinned != bPinned {
		if aPinned {
			return -1
		}
		return 1
	}

	mode := prefs.Sort
	if !isValidOverviewSortMode(mode) {
		mode = overviewSortInFlight
	}

	if c := cmp.Compare(overviewSortBucket(a, mode), overviewSortBucket(b, mode)); c != 0 {
		return c
	}

	if overviewSortBucket(a, mode) == 0 {
		switch mode {
		case overviewSortInFlight:
			if c := cmp.Compare(overviewProjectInFlight(b), overviewProjectInFlight(a)); c != 0 {
				return c
			}
			if c := cmp.Compare(overviewProjectUnstarted(b), overviewProjectUnstarted(a)); c != 0 {
				return c
			}
		case overviewSortUnstarted:
			if c := cmp.Compare(overviewProjectUnstarted(b), overviewProjectUnstarted(a)); c != 0 {
				return c
			}
			if c := cmp.Compare(overviewProjectInFlight(b), overviewProjectInFlight(a)); c != 0 {
				return c
			}
		case overviewSortRecent:
			if !a.LastActivity.Equal(b.LastActivity) {
				if a.LastActivity.After(b.LastActivity) {
					return -1
				}
				return 1
			}
		}
	}

	if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

func sortOverviewProjects(projects []OverviewProject, prefs overviewPrefs) {
	slices.SortFunc(projects, func(a, b OverviewProject) int {
		return compareOverviewProjects(a, b, prefs)
	})
}

type overviewFetchedTask struct {
	item       api.TaskSummary
	observedAt time.Time
	order      int
}

func fetchOverviewTasks(ctx context.Context, src overviewSource, projectID string) ([]overviewFetchedTask, error) {
	var out []overviewFetchedTask
	cursor := ""
	seenCursors := map[string]struct{}{}
	order := 0
	for range overviewMaxPages {
		list, err := src.ListTasks(ctx, projectID, api.TaskListOptions{Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, item := range list.Tasks {
			if item.TaskID == "" {
				continue
			}
			out = append(out, overviewFetchedTask{item: item, observedAt: list.ObservedAt, order: order})
			order++
		}
		if list.NextCursor == "" {
			break
		}
		if _, dup := seenCursors[list.NextCursor]; dup {
			break
		}
		seenCursors[list.NextCursor] = struct{}{}
		cursor = list.NextCursor
	}
	return out, nil
}

func parseOverviewTaskTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts
		}
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if ts, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return ts
		}
	}
	return time.Time{}
}

func overviewTaskLastActivity(item api.TaskSummary) time.Time {
	var latest time.Time
	for _, raw := range []string{item.CreatedAt, item.StartedAt, item.CompletedAt} {
		if ts := parseOverviewTaskTime(raw); !ts.IsZero() && ts.After(latest) {
			latest = ts
		}
	}
	return latest
}

func overviewTaskAgentClass(task board.TaskSummary) (agentClass, bool) {
	if task.State != "working" && task.State != "review" {
		return agentUnknown, false
	}
	if task.ClaimStatus == api.ClaimLost {
		return agentLost, true
	}
	if task.AgentObservation == nil {
		return agentUnknown, false
	}
	return agentClassOf(liveness.Report{
		Status:       task.AgentObservation.Status,
		RuntimeState: task.AgentObservation.RuntimeState,
	}), true
}

func overviewStateRank(state string) int {
	switch state {
	case "backlog":
		return 0
	case "todo":
		return 1
	case "working":
		return 2
	case "review":
		return 3
	default:
		return 4
	}
}

func loadOverviewProject(parent context.Context, src overviewSource, proj api.Project, currentProjectID string, now func() time.Time) OverviewProject {
	out := OverviewProject{
		ID:      proj.ID,
		Name:    cmp.Or(sanitizeOverviewText(proj.Name), proj.ID),
		Current: proj.ID == currentProjectID,
	}
	projCtx, cancel := context.WithTimeout(parent, overviewProjectTimeout)
	defer cancel()

	fetched, err := fetchOverviewTasks(projCtx, src, proj.ID)
	if err != nil {
		out.Err = sanitizeOverviewText(err.Error())
		return out
	}

	seen := make(map[string]int, len(fetched))
	deduped := make([]overviewFetchedTask, 0, len(fetched))
	for _, entry := range fetched {
		if existingIdx, ok := seen[entry.item.TaskID]; ok {
			prev := deduped[existingIdx]
			if preferOverviewEntry(entry, prev) {
				deduped[existingIdx] = entry
			}
			continue
		}
		seen[entry.item.TaskID] = len(deduped)
		deduped = append(deduped, entry)
	}

	var kept []overviewFetchedTask
	for _, entry := range deduped {
		if ts := overviewTaskLastActivity(entry.item); ts.After(out.LastActivity) {
			out.LastActivity = ts
		}
		switch entry.item.State {
		case "backlog", "todo", "working", "review":
			kept = append(kept, entry)
		}
	}

	slices.SortStableFunc(kept, func(a, b overviewFetchedTask) int {
		return cmp.Compare(overviewStateRank(a.item.State), overviewStateRank(b.item.State))
	})

	localNow := now()
	tasks := make([]board.TaskSummary, 0, len(kept))
	for _, entry := range kept {
		summary := remote.TaskSummaryFromAPI(entry.item, entry.observedAt, localNow)
		tasks = append(tasks, summary)
		switch summary.State {
		case "backlog":
			out.BacklogCount++
		case "todo":
			out.TodoCount++
		case "working":
			out.WorkingCount++
			if class, ok := overviewTaskAgentClass(summary); ok && class == agentBlocked {
				out.BlockedCount++
			}
		case "review":
			out.ReviewCount++
			if class, ok := overviewTaskAgentClass(summary); ok && class == agentBlocked {
				out.BlockedCount++
			}
		}
	}
	out.Tasks = tasks
	return out
}

func preferOverviewEntry(candidate, existing overviewFetchedTask) bool {
	if candidate.item.Revision != existing.item.Revision {
		return candidate.item.Revision > existing.item.Revision
	}
	if !candidate.observedAt.Equal(existing.observedAt) {
		return candidate.observedAt.After(existing.observedAt)
	}
	return candidate.order > existing.order
}

func (a *App) openOverview() {
	if a.Overview != nil {
		return
	}
	a.cancelOverviewReads()
	if !a.overviewPrefsDirty {
		a.overviewPrefs = a.loadOverviewPrefs()
	}
	a.overviewInstance++
	a.Overview = &overviewState{
		instance:    a.overviewInstance,
		selected:    -1,
		loading:     true,
		lastRefresh: a.Now(),
	}
	a.resetMouseSelection()
	a.requestOverviewRefresh(true)
}

func (a *App) closeOverview() {
	a.cancelOverviewSwitch()
	a.cancelOverviewReads()
	a.Overview = nil
}

func (a *App) cancelOverviewReads() {
	if a.overviewReadCancel != nil {
		a.overviewReadCancel()
		a.overviewReadCancel = nil
	}
	a.overviewInFlightSeq = 0
	a.overviewInFlightInst = 0
	a.overviewReadQueued = false
	a.overviewReadSeq++
}

func (a *App) requestOverviewRefresh(fresh bool) {
	if a.Overview == nil {
		return
	}
	if a.overviewInFlightSeq != 0 {
		if fresh {
			a.overviewReadQueued = true
		}
		return
	}
	a.overviewReadQueued = true
	a.Overview.loading = true
}

func (a *App) overviewTick() {
	if a.Overview == nil || a.overviewInFlightSeq != 0 || a.overviewReadQueued {
		return
	}
	interval := time.Duration(max(minRefreshSecs, a.RefreshSecs)) * time.Second
	if a.Now().Sub(a.Overview.lastRefresh) >= interval {
		a.requestOverviewRefresh(false)
	}
}

func (a *App) takeOverviewRead() tea.Cmd {
	if a.Overview == nil || a.overviewInFlightSeq != 0 || !a.overviewReadQueued {
		return nil
	}
	a.overviewReadQueued = false
	a.overviewReadSeq++
	seq := a.overviewReadSeq
	inst := a.Overview.instance
	a.overviewInFlightSeq = seq
	a.overviewInFlightInst = inst
	a.Overview.loading = true
	ctx, cancel := context.WithCancel(context.Background())
	a.overviewReadCancel = cancel
	getCtx := a.GetOverviewCtx
	return func() tea.Msg {
		snapshot, err := runOverviewRead(ctx, getCtx)
		return workMsg{payload: overviewReadResult{instance: inst, seq: seq, snapshot: snapshot, err: err}}
	}
}

func runOverviewRead(ctx context.Context, getCtx func(context.Context) (OverviewSnapshot, error)) (OverviewSnapshot, error) {
	if getCtx == nil {
		return OverviewSnapshot{}, errors.New(t("tui.overview_unavailable"))
	}
	return getCtx(ctx)
}

func (a *App) applyOverviewRead(result overviewReadResult) {
	if a.Overview == nil || result.instance != a.Overview.instance || result.seq != a.overviewInFlightSeq || result.instance != a.overviewInFlightInst {
		return
	}
	a.overviewInFlightSeq = 0
	a.overviewInFlightInst = 0
	a.overviewReadCancel = nil
	if a.overviewReadQueued {
		a.Overview.loading = true
		return
	}
	a.Overview.loading = false
	a.Overview.lastRefresh = a.Now()
	if result.err != nil {
		a.Overview.err = sanitizeOverviewText(result.err.Error())
		return
	}
	hadSnapshot := a.Overview.hasSnapshot
	prevID := a.Overview.selectedID
	prevIdx := a.Overview.selected
	a.Overview.snapshot = result.snapshot
	sortOverviewProjects(a.Overview.snapshot.Projects, a.overviewPrefs)
	a.Overview.hasSnapshot = true
	a.Overview.err = ""
	if !hadSnapshot {
		a.overviewSelectInitial()
	} else {
		a.overviewRestoreSelection(prevID, prevIdx)
	}
}

func (a *App) currentOverviewGrid() overviewGrid {
	if a.Overview == nil {
		return overviewGrid{}
	}
	_, w := a.size()
	return buildOverviewGrid(a.Overview.snapshot.Projects, a.overviewPrefs, w)
}

func (a *App) overviewSelectedProject() (OverviewProject, bool) {
	if a.Overview == nil || !a.Overview.hasSnapshot {
		return OverviewProject{}, false
	}
	idx := a.Overview.selected
	if idx < 0 || idx >= len(a.Overview.snapshot.Projects) {
		return OverviewProject{}, false
	}
	return a.Overview.snapshot.Projects[idx], true
}

func (a *App) overviewSelectInitial() {
	if a.Overview == nil {
		return
	}
	projects := a.Overview.snapshot.Projects
	if len(projects) == 0 {
		a.Overview.selected = -1
		a.Overview.selectedID = ""
		a.clampOverviewScroll()
		return
	}
	idx := -1
	if a.Overview.selectedID != "" {
		idx = slices.IndexFunc(projects, func(proj OverviewProject) bool { return proj.ID == a.Overview.selectedID })
	}
	if idx < 0 {
		idx = slices.IndexFunc(projects, func(proj OverviewProject) bool { return proj.Current })
	}
	if idx < 0 {
		idx = 0
	}
	a.Overview.selected = idx
	a.Overview.selectedID = projects[idx].ID
	a.overviewEnsureSelectedVisible()
}

func (a *App) overviewRestoreSelection(prevID string, prevIdx int) {
	if a.Overview == nil {
		return
	}
	projects := a.Overview.snapshot.Projects
	if len(projects) == 0 {
		a.Overview.selected = -1
		a.Overview.selectedID = ""
		a.clampOverviewScroll()
		return
	}
	idx := -1
	if prevID != "" {
		idx = slices.IndexFunc(projects, func(proj OverviewProject) bool { return proj.ID == prevID })
	}
	fallback := idx < 0
	if fallback {
		if prevIdx < 0 {
			prevIdx = 0
		}
		idx = min(prevIdx, len(projects)-1)
	}
	a.Overview.selected = idx
	a.Overview.selectedID = projects[idx].ID
	a.overviewEnsureSelectedVisible()
}

func (a *App) reorderOverviewPreservingSelection(keepID string) {
	if a.Overview == nil || !a.Overview.hasSnapshot {
		return
	}
	prevIdx := a.Overview.selected
	sortOverviewProjects(a.Overview.snapshot.Projects, a.overviewPrefs)
	a.overviewRestoreSelection(keepID, prevIdx)
}

func (a *App) clearOverviewNotice() {
	if a.Overview == nil {
		return
	}
	a.Overview.notice = ""
	a.Overview.noticeShort = ""
}

func (a *App) applyOverviewPrefsSaveError(err error) {
	if a.Overview == nil {
		return
	}
	switch {
	case err == nil:
		a.clearOverviewNotice()
	case errors.Is(err, errOverviewPrefsSchemaUnsupported):
		a.Overview.notice = sanitizeOverviewText(t("tui.overview_prefs_schema_unsupported"))
		a.Overview.noticeShort = sanitizeOverviewText(t("tui.overview_prefs_schema_unsupported_short"))
	default:
		reason := sanitizeOverviewText(err.Error())
		a.Overview.notice = sanitizeOverviewText(t("tui.overview_prefs_save_failed", reason))
		a.Overview.noticeShort = sanitizeOverviewText(t("tui.overview_prefs_save_failed_short", reason))
	}
}

func (a *App) setOverviewSort(mode overviewSortMode) {
	if a.Overview == nil || !isValidOverviewSortMode(mode) {
		return
	}
	keepID := a.Overview.selectedID
	err := a.mutateAndSaveOverviewPrefs(func(p *overviewPrefs) {
		p.Sort = mode
	})
	a.applyOverviewPrefsSaveError(err)
	a.reorderOverviewPreservingSelection(keepID)
}

func (a *App) toggleOverviewPin() {
	if a.Overview == nil || !a.Overview.hasSnapshot {
		return
	}
	proj, ok := a.overviewSelectedProject()
	if !ok {
		return
	}
	nextPinned := !a.overviewPrefs.isPinned(proj.ID)
	err := a.mutateAndSaveOverviewPrefs(func(p *overviewPrefs) {
		p.setPinned(proj.ID, nextPinned)
	})
	a.applyOverviewPrefsSaveError(err)
	a.reorderOverviewPreservingSelection(proj.ID)
}

func (a *App) overviewSelectBy(delta int) {
	if a.Overview == nil || !a.Overview.hasSnapshot {
		return
	}
	projects := a.Overview.snapshot.Projects
	if len(projects) == 0 {
		a.Overview.selected = -1
		a.Overview.selectedID = ""
		return
	}
	cur := a.Overview.selected
	if cur < 0 {
		cur = 0
	}
	next := min(max(cur+delta, 0), len(projects)-1)
	if next != a.Overview.selected {
		a.clearOverviewNotice()
	}
	a.Overview.selected = next
	a.Overview.selectedID = projects[next].ID
	a.overviewEnsureSelectedVisible()
}

func (a *App) overviewMoveVertical(deltaRows int) {
	if a.Overview == nil || !a.Overview.hasSnapshot {
		return
	}
	projects := a.Overview.snapshot.Projects
	if len(projects) == 0 {
		a.Overview.selected = -1
		a.Overview.selectedID = ""
		return
	}
	grid := a.currentOverviewGrid()
	next := grid.moveVertical(a.Overview.selected, deltaRows)
	if next != a.Overview.selected {
		a.clearOverviewNotice()
	}
	a.Overview.selected = next
	a.Overview.selectedID = projects[next].ID
	a.overviewEnsureSelectedVisible()
}

func (a *App) overviewEnsureSelectedVisible() {
	if a.Overview == nil {
		return
	}
	if !a.Overview.hasSnapshot {
		a.clampOverviewScroll()
		return
	}
	grid := a.currentOverviewGrid()
	bodyHeight := a.overviewBodyHeight()
	idx := a.Overview.selected
	if idx >= 0 && idx < len(grid.cards) {
		card := grid.cards[idx]
		topWant := card.y
		if topWant == 1 {
			if _, ok := grid.headerAt(0); ok {
				topWant = 0
			}
		}
		switch {
		case card.height >= bodyHeight:
			a.Overview.scroll = card.y
		case topWant < a.Overview.scroll:
			a.Overview.scroll = topWant
		case card.end() >= a.Overview.scroll+bodyHeight:
			a.Overview.scroll = card.end() - bodyHeight + 1
		}
	}
	maxScroll := max(0, grid.totalRows-bodyHeight)
	a.Overview.scroll = min(max(a.Overview.scroll, 0), maxScroll)
}

func (a *App) overviewBodyHeight() int {
	h, _ := a.size()
	return max(1, h-overviewBodyTop-1)
}

func (a *App) overviewPageStep() int {
	return max(1, a.overviewBodyHeight()-1)
}

func (a *App) clampOverviewScroll() {
	if a.Overview == nil {
		return
	}
	grid := a.currentOverviewGrid()
	maxScroll := max(0, grid.totalRows-a.overviewBodyHeight())
	a.Overview.scroll = min(max(a.Overview.scroll, 0), maxScroll)
}

func (a *App) scrollOverviewWithSelection(delta int) {
	if a.Overview == nil || delta == 0 {
		return
	}
	a.Overview.scroll += delta
	a.clampOverviewScroll()
	if !a.Overview.hasSnapshot || len(a.Overview.snapshot.Projects) == 0 {
		return
	}
	grid := a.currentOverviewGrid()
	viewTop := a.Overview.scroll
	viewBottom := a.Overview.scroll + a.overviewBodyHeight() - 1
	if idx := a.Overview.selected; idx >= 0 && idx < len(grid.cards) {
		cur := grid.cards[idx]
		if cur.end() >= viewTop && cur.y <= viewBottom {
			return
		}
	}
	chosen := -1
	if delta > 0 {
		for i, card := range grid.cards {
			if card.end() >= viewTop && card.y <= viewBottom {
				chosen = i
				break
			}
		}
	} else {
		for i := len(grid.cards) - 1; i >= 0; i-- {
			card := grid.cards[i]
			if card.end() >= viewTop && card.y <= viewBottom {
				chosen = i
				break
			}
		}
	}
	if chosen >= 0 {
		if chosen != a.Overview.selected {
			a.clearOverviewNotice()
		}
		a.Overview.selected = chosen
		a.Overview.selectedID = a.Overview.snapshot.Projects[chosen].ID
	}
}

func (a *App) selectOverviewAt(x, y int) {
	if a.Overview == nil {
		return
	}
	_, w := a.size()
	if x < 0 || x >= w {
		return
	}
	if y == overviewSortRow {
		if mode, ok := hitOverviewSortBar(w, x, a.overviewPrefs.Sort); ok {
			a.setOverviewSort(mode)
		}
		return
	}
	if !a.Overview.hasSnapshot || len(a.Overview.snapshot.Projects) == 0 {
		return
	}
	bodyHeight := a.overviewBodyHeight()
	if y < overviewBodyTop || y >= overviewBodyTop+bodyHeight {
		return
	}
	contentRow := a.Overview.scroll + (y - overviewBodyTop)
	grid := a.currentOverviewGrid()
	if idx := grid.hitCard(x, contentRow); idx >= 0 {
		if idx != a.Overview.selected {
			a.clearOverviewNotice()
		}
		a.Overview.selected = idx
		a.Overview.selectedID = a.Overview.snapshot.Projects[idx].ID
		a.overviewEnsureSelectedVisible()
	}
}

func (a *App) handleOverviewKey(key string) {
	switch key {
	case "p", "P", "esc":
		a.closeOverview()
	case "q", "Q", "ctrl-c":
		a.requestQuit()
	case "left", "h", "H", "shift-tab":
		a.overviewSelectBy(-1)
	case "right", "l", "L", "tab":
		a.overviewSelectBy(1)
	case "up", "k", "K":
		a.overviewMoveVertical(-1)
	case "down", "j", "J":
		a.overviewMoveVertical(1)
	case " ":
		a.toggleOverviewPin()
	case "s", "S":
		a.setOverviewSort(nextOverviewSortMode(a.overviewPrefs.Sort))
	case "pgup", "ctrl-b":
		a.scrollOverviewWithSelection(-a.overviewPageStep())
	case "pgdn", "ctrl-f":
		a.scrollOverviewWithSelection(a.overviewPageStep())
	case "home":
		if a.Overview != nil {
			a.Overview.scroll = 0
			if a.Overview.hasSnapshot && len(a.Overview.snapshot.Projects) > 0 {
				if a.Overview.selected != 0 {
					a.clearOverviewNotice()
				}
				a.Overview.selected = 0
				a.Overview.selectedID = a.Overview.snapshot.Projects[0].ID
			}
		}
	case "end":
		if a.Overview != nil {
			grid := a.currentOverviewGrid()
			a.Overview.scroll = max(0, grid.totalRows-a.overviewBodyHeight())
			if a.Overview.hasSnapshot && len(a.Overview.snapshot.Projects) > 0 {
				last := len(a.Overview.snapshot.Projects) - 1
				if a.Overview.selected != last {
					a.clearOverviewNotice()
				}
				a.Overview.selected = last
				a.Overview.selectedID = a.Overview.snapshot.Projects[last].ID
			}
		}
	case "enter":
		a.handleOverviewEnter()
	case "r", "R":
		a.clearOverviewNotice()
		a.requestOverviewRefresh(true)
	case "?":
		a.openHelp()
	}
}

func (a *App) handleOverviewMouse(x, y, bstate int) {
	if a.Overview == nil {
		return
	}
	if delta := mouseWheelDelta(bstate); delta != 0 {
		a.scrollOverviewWithSelection(delta * mouseScrollStep)
		return
	}
	if mouseLeftPressed(bstate) {
		a.Overview.mouseDown = true
		a.Overview.mouseDownX = x
		a.Overview.mouseDownY = y
		return
	}
	if mouseButton1Released(bstate) {
		pressed := a.Overview.mouseDown
		downX, downY := a.Overview.mouseDownX, a.Overview.mouseDownY
		a.Overview.mouseDown = false
		if pressed && x == downX && y == downY {
			a.selectOverviewAt(x, y)
		}
		return
	}
	if mouseLeftClicked(bstate) {
		a.Overview.mouseDown = false
		a.selectOverviewAt(x, y)
	}
}
