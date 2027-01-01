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

type OverviewTask struct {
	ProjectID        string
	TaskID           string
	Title            string
	State            string
	Owner            string
	ClaimStatus      string
	ClaimClientID    string
	AgentObservation *board.ListAgent
}

type OverviewProject struct {
	ID           string
	Name         string
	LocalRoot    string
	Current      bool
	WorkingCount int
	ReviewCount  int
	Tasks        []OverviewTask
	Err          string
}

type OverviewSnapshot struct {
	ServerURL    string
	GeneratedAt  time.Time
	Projects     []OverviewProject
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

	slices.SortFunc(results, compareOverviewProjects)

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
		snapshot.WorkingCount += proj.WorkingCount
		snapshot.ReviewCount += proj.ReviewCount
	}
	return snapshot, nil
}

func overviewProjectBucket(proj OverviewProject) int {
	switch {
	case len(proj.Tasks) > 0:
		return 0
	case proj.Err != "":
		return 1
	default:
		return 2
	}
}

func compareOverviewProjects(a, b OverviewProject) int {
	if c := cmp.Compare(overviewProjectBucket(a), overviewProjectBucket(b)); c != 0 {
		return c
	}
	if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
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
			if item.State != "working" && item.State != "review" {
				continue
			}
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

	slices.SortStableFunc(deduped, func(a, b overviewFetchedTask) int {
		return cmp.Compare(overviewStateRank(a.item.State), overviewStateRank(b.item.State))
	})

	localNow := now()
	tasks := make([]OverviewTask, 0, len(deduped))
	for _, entry := range deduped {
		item := entry.item
		claimOwner := ""
		if item.Claim != nil {
			claimOwner = item.Claim.Owner
		}
		task := OverviewTask{
			ProjectID: proj.ID,
			TaskID:    item.TaskID,
			Title:     item.Title,
			State:     item.State,
			Owner:     cmp.Or(item.Owner, claimOwner),
		}
		if item.Claim != nil {
			task.ClaimStatus = item.Claim.Status
			task.ClaimClientID = item.Claim.ClientID
			if item.Claim.Observation != nil || item.Claim.Status == api.ClaimLost || item.Claim.Status == api.ClaimLapsed {
				agent := remote.ClaimAgent(item.Claim, entry.observedAt, localNow)
				task.AgentObservation = &agent
			}
		}
		tasks = append(tasks, task)
		switch task.State {
		case "working":
			out.WorkingCount++
		case "review":
			out.ReviewCount++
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

func overviewStateRank(state string) int {
	switch state {
	case "working":
		return 0
	case "review":
		return 1
	default:
		return 2
	}
}

func overviewAgentClass(task OverviewTask) (agentClass, bool) {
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

func (a *App) openOverview() {
	if a.Overview != nil {
		return
	}
	a.cancelOverviewReads()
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
	a.Overview.hasSnapshot = true
	a.Overview.err = ""
	if !hadSnapshot {
		a.overviewSelectInitial()
	} else {
		a.overviewRestoreSelection(prevID, prevIdx)
	}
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
	if fallback {
		a.overviewEnsureSelectedVisible()
		return
	}
	a.clampOverviewScroll()
	layout := buildOverviewLayout(a.Overview.snapshot)
	if idx >= 0 && idx < len(layout.boxes) {
		box := layout.boxes[idx]
		viewTop := a.Overview.scroll
		viewBottom := viewTop + a.overviewBodyHeight() - 1
		if box.end() < viewTop || box.start > viewBottom {
			a.overviewEnsureSelectedVisible()
		}
	}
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
		a.Overview.notice = ""
	}
	a.Overview.selected = next
	a.Overview.selectedID = projects[next].ID
	a.overviewEnsureSelectedVisible()
}

func (a *App) overviewEnsureSelectedVisible() {
	if a.Overview == nil || !a.Overview.hasSnapshot {
		return
	}
	layout := buildOverviewLayout(a.Overview.snapshot)
	bodyHeight := a.overviewBodyHeight()
	idx := a.Overview.selected
	if idx >= 0 && idx < len(layout.boxes) {
		box := layout.boxes[idx]
		switch {
		case box.height >= bodyHeight:
			a.Overview.scroll = box.start
		case box.start < a.Overview.scroll:
			a.Overview.scroll = box.start
		case box.end() >= a.Overview.scroll+bodyHeight:
			a.Overview.scroll = box.end() - bodyHeight + 1
		}
	}
	maxScroll := max(0, layout.totalRows-bodyHeight)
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
	layout := buildOverviewLayout(a.Overview.snapshot)
	maxScroll := max(0, layout.totalRows-a.overviewBodyHeight())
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
	layout := buildOverviewLayout(a.Overview.snapshot)
	viewTop := a.Overview.scroll
	viewBottom := a.Overview.scroll + a.overviewBodyHeight() - 1
	if idx := a.Overview.selected; idx >= 0 && idx < len(layout.boxes) {
		cur := layout.boxes[idx]
		if cur.end() >= viewTop && cur.start <= viewBottom {
			return
		}
	}
	chosen := -1
	if delta > 0 {
		for i, box := range layout.boxes {
			if box.end() >= viewTop && box.start <= viewBottom {
				chosen = i
				break
			}
		}
	} else {
		for i := len(layout.boxes) - 1; i >= 0; i-- {
			box := layout.boxes[i]
			if box.end() >= viewTop && box.start <= viewBottom {
				chosen = i
				break
			}
		}
	}
	if chosen >= 0 {
		if chosen != a.Overview.selected {
			a.Overview.notice = ""
		}
		a.Overview.selected = chosen
		a.Overview.selectedID = a.Overview.snapshot.Projects[chosen].ID
	}
}

func (a *App) selectOverviewAt(x, y int) {
	if a.Overview == nil || !a.Overview.hasSnapshot || len(a.Overview.snapshot.Projects) == 0 {
		return
	}
	_, w := a.size()
	bodyHeight := a.overviewBodyHeight()
	if x < 0 || x >= w || y < overviewBodyTop || y >= overviewBodyTop+bodyHeight {
		return
	}
	contentRow := a.Overview.scroll + (y - overviewBodyTop)
	layout := buildOverviewLayout(a.Overview.snapshot)
	for i, box := range layout.boxes {
		if contentRow >= box.start && contentRow <= box.end() {
			if i != a.Overview.selected {
				a.Overview.notice = ""
			}
			a.Overview.selected = i
			a.Overview.selectedID = a.Overview.snapshot.Projects[i].ID
			a.overviewEnsureSelectedVisible()
			return
		}
	}
}

func (a *App) handleOverviewKey(key string) {
	switch key {
	case "p", "P", "esc":
		a.closeOverview()
	case "q", "Q", "ctrl-c":
		a.requestQuit()
	case "up", "k", "K", "shift-tab":
		a.overviewSelectBy(-1)
	case "down", "j", "J", "tab":
		a.overviewSelectBy(1)
	case "pgup", "ctrl-b":
		a.scrollOverviewWithSelection(-a.overviewPageStep())
	case "pgdn", "ctrl-f":
		a.scrollOverviewWithSelection(a.overviewPageStep())
	case "home":
		if a.Overview != nil {
			a.Overview.scroll = 0
			if a.Overview.hasSnapshot && len(a.Overview.snapshot.Projects) > 0 {
				if a.Overview.selected != 0 {
					a.Overview.notice = ""
				}
				a.Overview.selected = 0
				a.Overview.selectedID = a.Overview.snapshot.Projects[0].ID
			}
		}
	case "end":
		if a.Overview != nil {
			layout := buildOverviewLayout(a.Overview.snapshot)
			a.Overview.scroll = max(0, layout.totalRows-a.overviewBodyHeight())
			if a.Overview.hasSnapshot && len(a.Overview.snapshot.Projects) > 0 {
				last := len(a.Overview.snapshot.Projects) - 1
				if a.Overview.selected != last {
					a.Overview.notice = ""
				}
				a.Overview.selected = last
				a.Overview.selectedID = a.Overview.snapshot.Projects[last].ID
			}
		}
	case "enter":
		a.handleOverviewEnter()
	case "r", "R":
		if a.Overview != nil {
			a.Overview.notice = ""
		}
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
