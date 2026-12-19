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
	overviewBodyTop        = 5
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
	hasSnapshot bool
	snapshot    OverviewSnapshot
	loading     bool
	err         string
	lastRefresh time.Time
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
		return loadServerOverview(ctx, clientOverviewSource{client: session.Client}, session.Info.ID, session.ServerURL, time.Now)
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

func fetchOverviewState(ctx context.Context, src overviewSource, projectID, state string, startOrder int) ([]overviewFetchedTask, int, error) {
	var out []overviewFetchedTask
	cursor := ""
	seenCursors := map[string]struct{}{}
	order := startOrder
	for range overviewMaxPages {
		list, err := src.ListTasks(ctx, projectID, api.TaskListOptions{State: state, Cursor: cursor})
		if err != nil {
			return nil, order, err
		}
		for _, item := range list.Tasks {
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
	return out, order, nil
}

func loadOverviewProject(parent context.Context, src overviewSource, proj api.Project, currentProjectID string, now func() time.Time) OverviewProject {
	out := OverviewProject{
		ID:      proj.ID,
		Name:    cmp.Or(sanitizeOverviewText(proj.Name), proj.ID),
		Current: proj.ID == currentProjectID,
	}
	projCtx, cancel := context.WithTimeout(parent, overviewProjectTimeout)
	defer cancel()

	working, order, err := fetchOverviewState(projCtx, src, proj.ID, "working", 0)
	if err != nil {
		out.Err = sanitizeOverviewText(err.Error())
		return out
	}
	review, _, err := fetchOverviewState(projCtx, src, proj.ID, "review", order)
	if err != nil {
		out.Err = sanitizeOverviewText(err.Error())
		return out
	}

	combined := make([]overviewFetchedTask, 0, len(working)+len(review))
	combined = append(combined, working...)
	combined = append(combined, review...)

	seen := make(map[string]int, len(combined))
	deduped := make([]overviewFetchedTask, 0, len(combined))
	for _, entry := range combined {
		if entry.item.State != "working" && entry.item.State != "review" {
			continue
		}
		if entry.item.TaskID == "" {
			continue
		}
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
		loading:     true,
		lastRefresh: a.Now(),
	}
	a.resetMouseSelection()
	a.requestOverviewRefresh(true)
}

func (a *App) closeOverview() {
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
	a.Overview.snapshot = result.snapshot
	a.Overview.hasSnapshot = true
	a.Overview.err = ""
	a.clampOverviewScroll()
}

func (a *App) overviewBodyHeight() int {
	h, _ := a.size()
	return max(1, h-overviewBodyTop-2)
}

func (a *App) overviewPageStep() int {
	return max(1, a.overviewBodyHeight()-1)
}

func (a *App) clampOverviewScroll() {
	if a.Overview == nil {
		return
	}
	rows := buildOverviewRows(a.Overview.snapshot)
	maxScroll := max(0, len(rows)-a.overviewBodyHeight())
	a.Overview.scroll = min(max(a.Overview.scroll, 0), maxScroll)
}

func (a *App) scrollOverviewBy(delta int) {
	if a.Overview == nil {
		return
	}
	a.Overview.scroll += delta
	a.clampOverviewScroll()
}

func (a *App) handleOverviewKey(key string) {
	switch key {
	case "p", "P", "esc":
		a.closeOverview()
	case "q", "Q", "ctrl-c":
		a.requestQuit()
	case "up", "k", "K":
		a.scrollOverviewBy(-1)
	case "down", "j", "J":
		a.scrollOverviewBy(1)
	case "pgup", "ctrl-b":
		a.scrollOverviewBy(-a.overviewPageStep())
	case "pgdn", "ctrl-f":
		a.scrollOverviewBy(a.overviewPageStep())
	case "home":
		if a.Overview != nil {
			a.Overview.scroll = 0
		}
	case "end":
		if a.Overview != nil {
			rows := buildOverviewRows(a.Overview.snapshot)
			a.Overview.scroll = max(0, len(rows)-a.overviewBodyHeight())
		}
	case "r", "R":
		a.requestOverviewRefresh(true)
	case "?":
		a.openHelp()
	}
}

func (a *App) handleOverviewMouse(_, _, bstate int) {
	if delta := mouseWheelDelta(bstate); delta != 0 {
		a.scrollOverviewBy(delta * mouseScrollStep)
	}
}
