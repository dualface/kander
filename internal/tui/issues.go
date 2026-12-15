package tui

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"

	"github.com/dualface/kander/v2/internal/issue"
)

const (
	issuesRequestTimeout = 60 * time.Second
	issuesListLimit      = 50

	issuesWideMinWidth = 100
	issuesMaxWidth     = 140
	issuesItemLines    = 3
	issuesListHeader   = 1

	issuesIndexInterval = 5 * time.Second

	issuesTriageTimeout = 120 * time.Second
)

type issuesState struct {
	state  string
	label  string
	search string

	editing string
	input   string

	repository *issue.Repository

	items      []issue.IssueSummary
	limit      int
	more       bool
	loading    bool
	listErr    string
	selected   int
	listScroll int

	index issue.Index

	indexRefreshedAt time.Time

	importing bool

	detailNumber  int
	detail        *issue.IssueSnapshot
	detailLoading bool

	detailFlightSeq    uint64
	detailFlightNumber int

	detailPending   int
	detailPendingAt time.Time

	detailDigest string
	detailErr    string
	detailScroll int

	detailView  viewport.Model
	detailStamp uint64
	showDetail  bool

	detailReload int
	renderKey    string
	renderLines  []string

	notice      string
	noticeUntil time.Time
}

type issuesListResult struct {
	indexSeq   uint64
	seq        uint64
	repository *issue.Repository
	page       issue.IssuePage
	index      issue.Index
	err        error
}

type issuesDetailResult struct {
	seq      uint64
	number   int
	snapshot issue.IssueSnapshot
	digest   string

	changed bool
	updated bool
	err     error
}

type issuesIndexResult struct {
	seq   uint64
	index issue.Index
	err   error
}

func (a *App) openIssues() {
	if a.Issues != nil {
		return
	}
	a.Issues = &issuesState{state: issue.IssueStateOpen}
	a.issuesReloadList()
}

func (a *App) closeIssues() {
	a.Issues = nil
}

func nextIssueState(state string) string {
	switch state {
	case issue.IssueStateOpen:
		return issue.IssueStateClosed
	case issue.IssueStateClosed:
		return issue.IssueStateAll
	default:
		return issue.IssueStateOpen
	}
}

func (a *App) issuesReloadList() {
	st := a.Issues
	if st == nil {
		return
	}
	a.issuesListSeq++
	a.issuesDetailSeq++
	seq := a.issuesListSeq
	a.issuesIndexSeq++
	indexSeq := a.issuesIndexSeq
	query := issue.IssueQuery{State: st.state, Search: st.search, Limit: issuesListLimit}
	if st.label != "" {
		query.Labels = []string{st.label}
	}
	provider := a.IssueProvider
	loader := a.ImportIndex
	cached := a.issuesRepo
	st.loading = true
	st.listErr = ""

	st.importing = a.issuesImporting
	a.pendingWork = func() any {
		if provider == nil {
			return issuesListResult{seq: seq, err: issue.NewError(issue.ErrorCLIUnavailable, "tui", "no issue provider is registered")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), issuesRequestTimeout)
		defer cancel()
		instance := provider()
		repository := cached
		if repository == nil {
			resolved, err := instance.ResolveRepository(ctx, ".", "")
			if err != nil {
				return issuesListResult{seq: seq, err: err}
			}
			repository = &resolved
		}
		page, err := instance.ListIssues(ctx, *repository, query)
		result := issuesListResult{seq: seq, indexSeq: indexSeq, repository: repository, page: page, err: err}
		if err == nil && loader != nil {
			result.index, _ = loader()
		}
		return result
	}
}

func (a *App) issuesSelectDetail(number int) {
	st := a.Issues
	if st == nil || number <= 0 {
		return
	}
	if st.detailNumber != number {
		a.issuesClearDetail()
		st.detailNumber = number
		if snapshot, ok := a.loadIssueCache(number); ok {
			cached := snapshot
			st.detail = &cached
			st.detailDigest = issue.SnapshotDigest(snapshot)
			st.detailStamp++
		}
	}
	a.issuesArmDetail(number)
}

func (a *App) loadIssueCache(number int) (issue.IssueSnapshot, bool) {
	loader, repository := a.LoadIssueCache, a.issuesRepository()
	if loader == nil || repository == nil {
		return issue.IssueSnapshot{}, false
	}
	return loader(*repository, number)
}

func (a *App) issuesArmDetail(number int) {
	st := a.Issues
	if st == nil || number <= 0 {
		return
	}
	if st.detailLoading && st.detailFlightNumber == number && st.detailFlightSeq == a.issuesDetailSeq {
		if st.detailPending != number {
			st.detailPending = 0
		}
		return
	}
	st.detailPending = number
	st.detailPendingAt = a.Now()
}

func (a *App) issuesTick() {
	st := a.Issues
	if st == nil {
		return
	}
	if st.detailPending != 0 && !st.detailLoading && !st.loading && !st.importing && a.pendingWork == nil &&
		a.Now().Sub(st.detailPendingAt) >= uiTickInterval {
		number := st.detailPending
		st.detailPending = 0
		a.issuesLoadDetail(number)
	}
	a.issuesQueueIndexRefresh()
}

func (a *App) issuesQueueIndexRefresh() {
	st := a.Issues
	loader := a.ImportIndex
	if st == nil || loader == nil {
		return
	}
	if st.loading || st.importing || st.detailLoading || st.detailPending != 0 || a.pendingWork != nil {
		return
	}
	if !st.indexRefreshedAt.IsZero() && a.Now().Sub(st.indexRefreshedAt) < issuesIndexInterval {
		return
	}
	a.issuesIndexSeq++
	seq := a.issuesIndexSeq
	st.indexRefreshedAt = a.Now()
	a.pendingWork = func() any {
		index, err := loader()
		return issuesIndexResult{seq: seq, index: index, err: err}
	}
}

func (a *App) applyIssuesIndex(result issuesIndexResult) {
	if result.err == nil {
		a.applyIssuesBindingIndex(result.index, result.seq)
	}
}

func (a *App) applyIssuesBindingIndex(index issue.Index, sequence uint64) {
	st := a.Issues
	if st == nil || index == nil {
		return
	}
	if sequence == a.issuesIndexSeq {
		st.index = index
		st.indexRefreshedAt = a.Now()
		return
	}
	if st.index == nil {
		st.index = issue.Index{}
	}
	for key, card := range index {
		if _, exists := st.index[key]; !exists {
			st.index[key] = card
		}
	}
}

func (a *App) issuesLoadDetail(number int) {
	st := a.Issues
	if st == nil || number <= 0 {
		return
	}
	if st.detailLoading {
		a.issuesArmDetail(number)
		return
	}
	repository := a.issuesRepository()
	if repository == nil {
		st.detailErr = a.Context.IssuesLoadFailed
		return
	}
	previousDigest := ""
	if st.detail != nil && st.detail.Number == number {
		previousDigest = st.detailDigest
	}
	if st.detailNumber != number {
		a.issuesClearDetail()
		st.detailNumber = number
	}
	a.issuesDetailSeq++
	seq := a.issuesDetailSeq
	st.detailErr = ""
	st.detailLoading = true
	st.detailFlightSeq = seq
	st.detailFlightNumber = number
	st.detailPending = 0
	provider := a.IssueProvider
	store := a.SaveIssueCache
	a.pendingWork = func() any {
		if provider == nil {
			return issuesDetailResult{seq: seq, number: number, err: issue.NewError(issue.ErrorCLIUnavailable, "tui", "no issue provider is registered")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), issuesRequestTimeout)
		defer cancel()
		snapshot, err := provider().GetIssue(ctx, *repository, number, true)
		if err != nil {
			return issuesDetailResult{seq: seq, number: number, err: err}
		}
		digest := issue.SnapshotDigest(snapshot)
		changed := digest != previousDigest
		if changed && store != nil {

			_ = store(snapshot)
		}
		return issuesDetailResult{
			seq: seq, number: number, snapshot: snapshot, digest: digest,
			changed: changed, updated: changed && previousDigest != "",
		}
	}
}

func (a *App) applyIssuesList(result issuesListResult) {
	st := a.Issues
	if st == nil || result.seq != a.issuesListSeq {
		return
	}
	st.loading = false
	if result.repository != nil {
		a.issuesRepo = result.repository
		st.repository = result.repository
	}
	if result.err != nil {
		st.listErr = issue.Message(result.err)
		st.detailReload = 0
		return
	}
	st.items = append([]issue.IssueSummary{}, result.page.Issues...)
	st.limit = result.page.Limit
	st.more = result.page.More
	st.listErr = ""
	a.applyIssuesBindingIndex(result.index, result.indexSeq)
	if st.selected > len(st.items)-1 {
		st.selected = max(0, len(st.items)-1)
	}
	if st.listScroll > len(st.items)-1 {
		st.listScroll = max(0, len(st.items)-1)
	}
	if st.detailReload > 0 {
		number := st.detailReload
		st.detailReload = 0
		a.issuesLoadDetail(number)
	}
	if len(st.items) > 0 && st.selected >= 0 && st.selected < len(st.items) {
		a.issuesSelectDetail(st.items[st.selected].Number)
	}
}

func (a *App) applyIssuesDetail(result issuesDetailResult) {
	st := a.Issues
	if st == nil || result.seq != st.detailFlightSeq {
		return
	}
	st.detailLoading = false
	st.detailFlightSeq = 0
	st.detailFlightNumber = 0
	if result.seq != a.issuesDetailSeq {

		return
	}
	if result.err != nil {
		if st.detail != nil && st.detail.Number == result.number {

			a.issuesSetNotice(a.Context.IssuesLoadFailed + ": " + issue.Message(result.err))
			return
		}
		st.detail = nil
		st.detailErr = issue.Message(result.err)
		return
	}
	if result.number != st.detailNumber {
		return
	}
	snapshot := result.snapshot
	st.detail = &snapshot
	st.detailErr = ""
	st.detailDigest = result.digest
	st.detailStamp++
	if result.changed {
		st.detailScroll = 0
	}
	if result.updated {
		a.issuesSetNotice(a.Context.IssuesUpdated)
	}
}

func (a *App) issuesRepository() *issue.Repository {
	if a.Issues != nil && a.Issues.repository != nil {
		return a.Issues.repository
	}
	return a.issuesRepo
}

func (a *App) issuesLocalCard(number int) (issue.LocalCard, bool) {
	st := a.Issues
	if st == nil || len(st.index) == 0 || number <= 0 {
		return issue.LocalCard{}, false
	}
	repository := a.issuesRepository()
	if repository == nil {
		return issue.LocalCard{}, false
	}
	key, err := repository.IssueSourceKey(number)
	if err != nil {
		return issue.LocalCard{}, false
	}
	local, ok := st.index[key]
	return local, ok
}

func (a *App) issuesSelectedBound() (issue.LocalCard, bool) {
	return a.issuesLocalCard(a.issuesSelectedNumber())
}

func (a *App) issuesJumpToBoundCard() {
	local, ok := a.issuesSelectedBound()
	if !ok {
		return
	}
	if a.issuesFocusLocalCard(local.TaskID) {
		return
	}
	a.issuesSetNotice(a.Context.IssuesImportNoCard + ": " + local.TaskID)
}

func (a *App) issuesFocusLocalCard(taskID string) bool {
	if a.selectLocalCard(taskID) {
		a.closeIssues()
		return true
	}
	if !a.Model.ShowArchived {
		a.Model.ToggleArchived()
		if a.selectLocalCard(taskID) {
			a.closeIssues()
			return true
		}
	}
	return false
}

func (a *App) selectLocalCard(taskID string) bool {
	for _, state := range a.Model.States() {
		for index, task := range a.Model.TasksFor(state) {
			if task.TaskID == taskID {
				a.Model.FocusState(state)
				a.Model.SelectTaskIndex(state, index)
				return true
			}
		}
	}
	if a.Model.Query != "" {
		a.Model.Query = ""
		return a.selectLocalCard(taskID)
	}
	return false
}

func (a *App) issuesSelectedNumber() int {
	st := a.Issues
	if st == nil {
		return 0
	}
	if st.detailNumber > 0 && (st.showDetail || st.detail != nil || st.detailLoading) {
		return st.detailNumber
	}
	if st.selected >= 0 && st.selected < len(st.items) {
		return st.items[st.selected].Number
	}
	return 0
}

func (a *App) issuesMoveSelection(delta int) {
	st := a.Issues
	if st == nil || len(st.items) == 0 {
		return
	}
	next := st.selected + delta
	if next < 0 {
		next = 0
	}
	if next > len(st.items)-1 {
		next = len(st.items) - 1
	}
	if next == st.selected {
		return
	}
	st.selected = next
	a.issuesSelectDetail(st.items[next].Number)
	a.issuesEnsureSelectionVisible()
}

func (a *App) issuesEnsureSelectionVisible() {
	st := a.Issues
	if st == nil {
		return
	}
	capacity := a.issuesListCapacity()
	if st.selected < st.listScroll {
		st.listScroll = st.selected
	}
	if st.selected >= st.listScroll+capacity {
		st.listScroll = st.selected - capacity + 1
	}
	if st.listScroll < 0 {
		st.listScroll = 0
	}
	maxScroll := len(st.items) - capacity
	if maxScroll < 0 {
		maxScroll = 0
	}
	if st.listScroll > maxScroll {
		st.listScroll = maxScroll
	}
}

func (a *App) issuesListCapacity() int {
	layout := a.issuesLayout()
	capacity := (layout.bodyHeight - issuesListHeader) / issuesItemLines
	if capacity < 1 {
		capacity = 1
	}
	return capacity
}

func (a *App) issuesSetNotice(message string) {
	st := a.Issues
	if st == nil {
		return
	}
	st.notice = message
	st.noticeUntil = a.Now().Add(4 * time.Second)
}

func (a *App) issuesNotice() string {
	st := a.Issues
	if st == nil || st.notice == "" {
		return ""
	}
	if a.Now().After(st.noticeUntil) {
		return ""
	}
	return st.notice
}

func (a *App) issuesOpenBrowser() {
	number := a.issuesSelectedNumber()
	repository := a.issuesRepository()
	if number <= 0 || repository == nil {
		a.issuesSetNotice(a.Context.IssuesNoTarget)
		return
	}
	target, err := repository.IssueURL(number)
	if err != nil || !validIssueURL(target, *repository) {
		a.issuesSetNotice(a.Context.IssuesNoTarget)
		return
	}
	opener := a.OpenBrowser
	if opener == nil {
		opener = openExternalURL
	}
	if err := opener(target); err != nil {
		a.issuesSetNotice(a.Context.IssuesBrowserFailed + ": " + err.Error())
		return
	}
	a.issuesSetNotice(a.Context.IssuesBrowserOpened)
}

func validIssueURL(target string, repository issue.Repository) bool {
	if !strings.HasPrefix(target, "https://") {
		return false
	}
	rest := strings.TrimPrefix(target, "https://")
	host, path, ok := strings.Cut(rest, "/")
	if !ok || !strings.EqualFold(host, repository.Host) {
		return false
	}
	return strings.HasPrefix(path, repository.Owner+"/"+repository.Name+"/issues/")
}

func (a *App) handleIssuesKey(key string) {
	st := a.Issues
	if st == nil {
		return
	}
	if st.editing != "" {
		a.handleIssuesEditKey(key)
		return
	}
	switch key {
	case "esc":
		if a.issuesDetailPageActive() {
			st.showDetail = false
			return
		}
		a.closeIssues()
	case "q", "Q":
		a.closeIssues()
	case "tab":
		st.state = nextIssueState(st.state)
		a.issuesResetDetail()
		a.issuesReloadList()
	case "/":
		st.editing = "search"
		st.input = st.search
	case "l", "L":
		st.editing = "label"
		st.input = st.label
	case "r", "R":
		a.issuesRefresh()
	case "enter":
		number := a.issuesSelectedNumber()
		if number > 0 {
			st.showDetail = true

			if st.detail == nil || st.detail.Number != number {
				a.issuesLoadDetail(number)
			}
		}
	case "o", "O":
		a.issuesOpenBrowser()
	case "i", "I":
		a.issuesImportSelected()
	case "s":
		a.issuesTakeover()
	case "g":
		a.issuesJumpToBoundCard()
	case "up", "k", "K":
		if a.issuesDetailPageActive() {
			a.issuesScrollDetail(-1)
			return
		}
		a.issuesMoveSelection(-1)
	case "down", "j", "J":
		if a.issuesDetailPageActive() {
			a.issuesScrollDetail(1)
			return
		}
		a.issuesMoveSelection(1)
	case "pgup", "ctrl-b":
		if a.issuesScrollKeysActive() {
			a.issuesScrollDetail(-a.issuesDetailBodyHeight())
			return
		}
		a.issuesMoveSelection(-a.issuesListCapacity())
	case "pgdn", "ctrl-f":
		if a.issuesScrollKeysActive() {
			a.issuesScrollDetail(a.issuesDetailBodyHeight())
			return
		}
		a.issuesMoveSelection(a.issuesListCapacity())
	case "home":
		if a.issuesScrollKeysActive() {
			st.detailScroll = 0
			return
		}
		if len(st.items) > 0 {
			st.selected = 0
			a.issuesSelectDetail(st.items[0].Number)
		}
		a.issuesEnsureSelectionVisible()
	case "end":
		if a.issuesScrollKeysActive() {
			st.detailScroll = 1 << 30
			a.issuesClampDetailScroll()
			return
		}
		if len(st.items) > 0 {
			st.selected = len(st.items) - 1
			a.issuesSelectDetail(st.items[st.selected].Number)
		}
		a.issuesEnsureSelectionVisible()
	case "?":
		a.openHelp()
	}
}

func (a *App) issuesDetailPageActive() bool {
	return a.Issues != nil && a.Issues.showDetail && !a.issuesLayout().wide
}

func (a *App) issuesScrollKeysActive() bool {
	st := a.Issues
	if st == nil || st.detail == nil {
		return false
	}
	return st.showDetail || a.issuesLayout().wide
}

func (a *App) handleIssuesEditKey(key string) {
	st := a.Issues
	switch key {
	case "esc":
		st.editing = ""
		st.input = ""
	case "enter":
		value := strings.TrimSpace(st.input)
		switch st.editing {
		case "search":
			st.search = value
		case "label":
			st.label = value
		}
		st.editing = ""
		st.input = ""
		a.issuesResetDetail()
		a.issuesReloadList()
	case "backspace":
		if st.input != "" {
			runes := []rune(st.input)
			st.input = string(runes[:len(runes)-1])
		}
	default:
		if isPrintableKey(key) {
			st.input += key
		}
	}
}

func (a *App) issuesRefresh() {
	st := a.Issues
	if st == nil {
		return
	}
	number := st.detailNumber
	a.issuesReloadList()
	if number > 0 {
		st.detailReload = number
	}
}

func (a *App) issuesClearDetail() {
	st := a.Issues
	if st == nil {
		return
	}
	st.detail = nil
	st.detailNumber = 0
	st.detailErr = ""
	st.detailScroll = 0
	st.detailStamp++
	st.detailDigest = ""
	st.renderKey = ""
	st.renderLines = nil
}

func (a *App) issuesResetDetail() {
	a.issuesClearDetail()
	st := a.Issues
	if st == nil {
		return
	}
	st.showDetail = false
	st.detailReload = 0
	st.detailPending = 0
}

func (a *App) handleIssuesMouse(x, y, bstate int) {
	st := a.Issues
	if st == nil {
		return
	}
	layout := a.issuesLayout()
	if delta := mouseWheelDelta(bstate); delta != 0 {
		if layout.wide && x >= layout.body.X+layout.listWidth+1 {
			a.issuesScrollDetail(delta * mouseScrollStep)
			return
		}
		a.issuesMoveSelection(delta * mouseScrollStep)
		return
	}
	if !mouseLeftClicked(bstate) {
		return
	}
	if st.editing != "" {
		return
	}
	index, ok := layout.listIndexAt(x, y, len(st.items))
	if !ok {
		return
	}
	if st.showDetail && !layout.wide {
		return
	}
	if index != st.selected {
		st.selected = index
		a.issuesSelectDetail(st.items[index].Number)
	}
	if mouseLeftDoubleClicked(bstate) {
		st.showDetail = true
		a.issuesLoadDetail(st.items[index].Number)
	}
}

var openExternalURL = func(target string) error {
	program, args := browserCommand(target)
	command := exec.Command(program, args...)
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}

func browserCommand(target string) (string, []string) {
	switch runtime.GOOS {
	case "darwin":
		return "open", []string{target}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", target}
	default:
		return "xdg-open", []string{target}
	}
}
