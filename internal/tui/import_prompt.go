package tui

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
)

const (
	importInspectTimeout = 10 * time.Second
	importRunTimeout     = 5 * time.Minute
	importAttachTimeout  = 15 * time.Second
)

var (
	inspectAutoImport = func(ctx context.Context, opts menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
		if menu.InspectAutoImport == nil {
			return menu.AutoImportDecision{Status: menu.AutoImportNone}, nil
		}
		return menu.InspectAutoImport(ctx, opts)
	}
	runAutoImport = func(ctx context.Context, plan menu.AutoImportPlan, opts menu.AutoImportRunOptions) (menu.AutoImportResult, error) {
		if menu.RunAutoImport == nil {
			return menu.AutoImportResult{}, errors.New("auto-import is unavailable")
		}
		return menu.RunAutoImport(ctx, plan, opts)
	}
	recordAutoImport = func(opts menu.AutoImportRecordOptions) error {
		if menu.RecordAutoImport == nil {
			return nil
		}
		return menu.RecordAutoImport(opts)
	}
	detectV1Installation = install.DetectV1Installation
	loadImportConfig     = config.LoadFor
	openImportSession    = remote.OpenWith
)

type importPromptDialog struct {
	confirmDialog
	decision          menu.AutoImportDecision
	allowOtherOptions bool
	blocked           bool
	progress          menu.AutoImportProgress
	paragraphs        []string
	retryCommand      string
}

type importInspectResult struct {
	seq        uint64
	decision   menu.AutoImportDecision
	backfilled bool
	err        error
}

type importFeed struct {
	mu      sync.Mutex
	seq     uint64
	updates []menu.AutoImportProgress
	closed  bool
	wake    chan struct{}
}

type importProgressBatch struct {
	feed    *importFeed
	seq     uint64
	updates []menu.AutoImportProgress
	closed  bool
}

type importRunResult struct {
	seq       uint64
	result    menu.AutoImportResult
	session   *remote.Session
	initial   BoardPayload
	boardErr  error
	remarks   []string
	attachErr error
	err       error
}

func newImportFeed(seq uint64) *importFeed {
	return &importFeed{
		seq:  seq,
		wake: make(chan struct{}, 1),
	}
}

func (f *importFeed) signal() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *importFeed) push(p menu.AutoImportProgress) {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.updates = append(f.updates, p)
	f.mu.Unlock()
	f.signal()
}

func (f *importFeed) close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.signal()
}

func (f *importFeed) next() tea.Cmd {
	return func() tea.Msg {
		<-f.wake
		f.mu.Lock()
		batch := importProgressBatch{
			feed:    f,
			seq:     f.seq,
			updates: f.updates,
			closed:  f.closed,
		}
		f.updates = nil
		f.mu.Unlock()
		return workMsg{payload: batch}
	}
}

func (d *importPromptDialog) finishParagraphs(paragraphs []string, failed bool) {
	d.finish(strings.Join(paragraphs, "\n\n"), failed)
	d.paragraphs = paragraphs
}

func (a *App) cancelImportInspect() {
	if a.importInspectCancel != nil {
		a.importInspectCancel()
		a.importInspectCancel = nil
	}
	a.importInspectQueued = false
	a.importInspectDir = ""
	a.importInspectSeq++
}

func (a *App) cancelImportRun() {
	if a.importRunCancel != nil {
		a.importRunCancel()
		a.importRunCancel = nil
	}
	if a.importFeed != nil {
		a.importFeed.close()
		a.importFeed = nil
	}
}

func (a *App) startImportInspect(dir string) {
	a.cancelImportInspect()
	a.importInspectDir = dir
	a.importInspectQueued = true
}

func (a *App) takeImportInspect() tea.Cmd {
	if !a.importInspectQueued || !a.Running {
		return nil
	}
	a.importInspectQueued = false
	dir := a.importInspectDir
	a.importInspectSeq++
	seq := a.importInspectSeq
	ctx, cancel := context.WithTimeout(context.Background(), importInspectTimeout)
	a.importInspectCancel = cancel
	inspect := inspectAutoImport
	return func() tea.Msg {
		defer cancel()
		decision, err := inspect(ctx, menu.AutoImportInspectOptions{Dir: dir})
		backfilled := false
		if err == nil && decision.Status == menu.AutoImportAlreadyImported && decision.AlreadyImportedByCardID {
			backfillImportedByCardID(decision)
			backfilled = true
		}
		return workMsg{payload: importInspectResult{
			seq:        seq,
			decision:   decision,
			backfilled: backfilled,
			err:        err,
		}}
	}
}

func (a *App) applyImportInspect(res importInspectResult) {
	if res.seq != a.importInspectSeq || !a.Running {
		return
	}
	a.importInspectCancel = nil
	if res.err != nil {
		return
	}
	switch res.decision.Status {
	case menu.AutoImportNeeded:
		if res.decision.Plan == nil {
			a.maybeOpenWhatsNew()
			return
		}
		a.openImportPrompt(res.decision, false)
	case menu.AutoImportBlocked:
		a.openImportPrompt(res.decision, false)
	case menu.AutoImportAlreadyImported:
		if res.decision.AlreadyImportedByCardID && !res.backfilled {
			backfillImportedByCardID(res.decision)
		}
		a.maybeOpenWhatsNew()
	default:
		a.maybeOpenWhatsNew()
	}
}

func backfillImportedByCardID(decision menu.AutoImportDecision) {
	if decision.Status != menu.AutoImportAlreadyImported || !decision.AlreadyImportedByCardID || strings.TrimSpace(decision.BoardDir) == "" {
		return
	}
	_ = recordAutoImport(menu.AutoImportRecordOptions{
		BoardDir:    decision.BoardDir,
		Status:      remote.V1ImportStatusImported,
		ServerURL:   decision.ServerURL,
		ProjectID:   decision.ProjectID,
		ProjectName: decision.ProjectName,
	})
}

func (a *App) openImportPrompt(decision menu.AutoImportDecision, allowOtherOptions bool) {
	a.importPromptSeq++
	dialog := &importPromptDialog{
		confirmDialog: confirmDialog{
			sequence: a.importPromptSeq,
			phase:    confirmReady,
		},
		decision:          decision,
		allowOtherOptions: allowOtherOptions,
	}
	if decision.Status == menu.AutoImportBlocked {
		dialog.blocked = true
		dialog.allowOtherOptions = false
		suggested := cmp.Or(strings.TrimSpace(decision.SuggestedCommand), defaultMigrateCommand(decision))
		dialog.retryCommand = suggested
		var paragraphs []string
		if reason := strings.TrimSpace(decision.Reason); reason != "" {
			paragraphs = append(paragraphs, reason)
		}
		if suggested != "" {
			paragraphs = append(paragraphs, t("tui.import_blocked_command", suggested))
		}
		dialog.finishParagraphs(paragraphs, true)
	}
	a.ImportPrompt = dialog
	a.resetMouseSelection()
}

func (a *App) handleImportPromptKey(key string) {
	dialog := a.ImportPrompt
	if dialog == nil {
		return
	}
	switch dialog.phase {
	case confirmRunning:
		return
	case confirmFinished:
		a.closeImportPrompt(dialog)
		return
	case confirmReady:
		switch key {
		case "y", "Y":
			a.beginAutoImport(dialog)
		case "n", "N", "esc":
			a.skipImportPrompt(dialog)
		case "x", "X":
			a.dismissImportPrompt(dialog)
		case "o", "O":
			if dialog.allowOtherOptions {
				a.importLaunchWizard = true
				a.ImportPrompt = nil
				a.requestQuit()
			}
		}
	}
}

func (a *App) closeImportPrompt(dialog *importPromptDialog) {
	a.ImportPrompt = nil
	if a.remoteSession == nil {
		if cmd := strings.TrimSpace(dialog.retryCommand); cmd != "" {
			a.importExitMessage = cmd
		}
		a.requestQuit()
		return
	}
	if !dialog.blocked && dialog.failed {
		a.suppressWhatsNew()
		return
	}
	a.whatsNewAutoDone = false
	a.maybeOpenWhatsNew()
}

func (a *App) skipImportPrompt(dialog *importPromptDialog) {
	a.ImportPrompt = nil
	a.suppressWhatsNew()
	if a.remoteSession == nil {
		a.importExitMessage = t("tui.import_exit_migrate_hint", defaultMigrateCommand(dialog.decision))
		a.requestQuit()
	}
}

func (a *App) dismissImportPrompt(dialog *importPromptDialog) {
	boardDir := strings.TrimSpace(dialog.decision.BoardDir)
	if boardDir == "" && dialog.decision.Plan != nil {
		boardDir = strings.TrimSpace(dialog.decision.Plan.BoardDir)
	}
	if err := recordAutoImport(menu.AutoImportRecordOptions{
		BoardDir: boardDir,
		Status:   remote.V1ImportStatusDismissed,
	}); err != nil {
		dialog.finishParagraphs([]string{t("tui.import_record_failed", err.Error())}, true)
		return
	}
	a.skipImportPrompt(dialog)
}

func (a *App) beginAutoImport(dialog *importPromptDialog) {
	if dialog == nil || dialog.decision.Plan == nil {
		return
	}
	plan := *dialog.decision.Plan
	seq := dialog.sequence
	dialog.run()
	dialog.progress = menu.AutoImportProgress{
		Step:    "start",
		Message: t("tui.import_title_running"),
	}
	a.cancelImportRun()
	ctx, cancel := context.WithTimeout(context.Background(), importRunTimeout)
	a.importRunCancel = cancel
	feed := newImportFeed(seq)
	a.importFeed = feed
	runner := runAutoImport
	loadCfg := loadImportConfig
	openSess := openImportSession
	a.pendingCmd = feed.next()
	a.pendingWork = func() any {
		defer cancel()
		defer feed.close()
		res, err := runner(ctx, plan, menu.AutoImportRunOptions{
			OnProgress: func(p menu.AutoImportProgress) {
				feed.push(p)
			},
			OnRemark: func(_, _ string) {},
		})
		if err != nil {
			return importRunResult{seq: seq, result: res, err: err}
		}
		root := cmp.Or(res.ProjectRoot, plan.ProjectRoot)
		session, initial, boardErr, remarks, attachErr := attachImportedSession(ctx, root, loadCfg, openSess)
		return importRunResult{
			seq:       seq,
			result:    res,
			session:   session,
			initial:   initial,
			boardErr:  boardErr,
			remarks:   remarks,
			attachErr: attachErr,
		}
	}
}

func attachImportedSession(
	ctx context.Context,
	root string,
	loadCfg func(string) (*config.Config, error),
	openSess remoteSessionOpener,
) (*remote.Session, BoardPayload, error, []string, error) {
	cfg, err := loadCfg(root)
	if err != nil {
		return nil, BoardPayload{}, nil, nil, err
	}
	openCtx, cancel := context.WithTimeout(ctx, importAttachTimeout)
	defer cancel()
	var remarksMu sync.Mutex
	var remarks []string
	session, err := openSess(openCtx, cfg, root, remote.OpenOptions{
		StopAfterStartDeadline: true,
		OnRemark: func(_, text string) {
			if cleaned := sanitizeOverviewText(text); cleaned != "" {
				remarksMu.Lock()
				remarks = append(remarks, cleaned)
				remarksMu.Unlock()
			}
		},
	})
	remarksMu.Lock()
	collected := slices.Clone(remarks)
	remarksMu.Unlock()
	if err != nil {
		return nil, BoardPayload{}, nil, collected, err
	}
	initial, boardErr := session.ListView(openCtx, true)
	return session, initial, boardErr, collected, nil
}

func (a *App) applyImportProgress(batch importProgressBatch) tea.Cmd {
	if a.ImportPrompt == nil || !a.ImportPrompt.matches(batch.seq, confirmRunning) {
		return nil
	}
	if len(batch.updates) > 0 {
		a.ImportPrompt.progress = batch.updates[len(batch.updates)-1]
	}
	if !batch.closed && batch.feed != nil && batch.feed == a.importFeed {
		return batch.feed.next()
	}
	return nil
}

func (a *App) applyImportRunResult(res importRunResult) {
	dialog := a.ImportPrompt
	if dialog == nil || !dialog.matches(res.seq, confirmRunning) {
		return
	}
	a.importRunCancel = nil
	if a.importFeed != nil && a.importFeed.seq == res.seq {
		a.importFeed.close()
		a.importFeed = nil
	}
	if res.err != nil {
		paragraphs, retryCmd := formatImportFailureParagraphs(dialog.decision, res.err)
		dialog.retryCommand = retryCmd
		dialog.finishParagraphs(paragraphs, true)
		return
	}
	config.BindEffectiveLanguage()
	a.Context = tuiPageContext()
	if res.session != nil {
		a.cancelBoardEvents()
		a.cancelPolicy()
		a.cancelOwnedReads()
		a.cancelAgentStatus()
		attachRemoteBoard(a, res.session)
		if res.boardErr == nil {
			a.applyBoardPayload(res.initial, nil)
		} else {
			a.requestBoardRefresh(true)
		}
	}
	paragraphs := formatImportSuccessParagraphs(res.result, res.remarks, res.attachErr)
	if res.attachErr != nil && a.remoteSession == nil {
		dialog.retryCommand = "kander"
	}
	dialog.finishParagraphs(paragraphs, res.attachErr != nil)
}

func formatImportFailureParagraphs(decision menu.AutoImportDecision, err error) ([]string, string) {
	step := "import"
	reason := err.Error()
	retry := defaultMigrateCommand(decision)
	var stepErr *menu.AutoImportStepError
	if errors.As(err, &stepErr) {
		step = cmp.Or(strings.TrimSpace(stepErr.Step), step)
		reason = cmp.Or(strings.TrimSpace(stepErr.Reason), reason)
		retry = cmp.Or(strings.TrimSpace(stepErr.RetryCommand), retry)
	}
	return []string{t("tui.import_failed_detail", step, reason, retry)}, retry
}

func formatImportSuccessParagraphs(res menu.AutoImportResult, remarks []string, attachErr error) []string {
	var paragraphs []string
	projectName := cmp.Or(strings.TrimSpace(res.ProjectName), "-")
	if res.Existing {
		paragraphs = append(paragraphs, t("tui.import_done_existing", res.Tasks, projectName))
	} else {
		paragraphs = append(paragraphs, t("tui.import_done_count", res.Tasks, projectName))
	}
	if backup := strings.TrimSpace(res.ConfigBackupPath); backup != "" {
		paragraphs = append(paragraphs, t("tui.import_done_backup", backup))
	}
	if len(res.RulesWritten) > 0 {
		branch := cmp.Or(strings.TrimSpace(res.StartBranch), config.MainlineBranch(nil))
		rulesList := make([]string, 0, len(res.RulesWritten))
		for _, p := range res.RulesWritten {
			display := p
			if res.ProjectRoot != "" {
				if rel, err := filepath.Rel(res.ProjectRoot, p); err == nil && !strings.HasPrefix(rel, "..") {
					display = filepath.ToSlash(rel)
				}
			}
			rulesList = append(rulesList, display)
		}
		paragraphs = append(paragraphs, t("tui.import_done_rules", branch, strings.Join(rulesList, ", ")))
	}
	if len(res.TakeoverCommands) > 0 {
		lines := make([]string, 0, len(res.TakeoverCommands))
		for _, cmd := range res.TakeoverCommands {
			if s := strings.TrimSpace(cmd); s != "" {
				lines = append(lines, "  "+s)
			}
		}
		if len(lines) > 0 {
			paragraphs = append(paragraphs, t("tui.import_done_takeover", strings.Join(lines, "\n")))
		}
	}
	if len(res.InstallFailures) > 0 {
		lines := make([]string, 0, len(res.InstallFailures))
		for _, item := range res.InstallFailures {
			if s := strings.TrimSpace(item); s != "" {
				lines = append(lines, "  - "+s)
			}
		}
		if len(lines) > 0 {
			paragraphs = append(paragraphs, t("tui.import_done_install_failures", strings.Join(lines, "\n")))
		}
	}
	var extraWarnings []string
	for _, w := range res.Warnings {
		s := strings.TrimSpace(w)
		if s == "" || slices.Contains(res.InstallFailures, s) || slices.Contains(extraWarnings, s) {
			continue
		}
		extraWarnings = append(extraWarnings, s)
	}
	for _, r := range remarks {
		s := strings.TrimSpace(r)
		if s == "" || slices.Contains(extraWarnings, s) {
			continue
		}
		extraWarnings = append(extraWarnings, s)
	}
	if len(extraWarnings) > 0 {
		lines := make([]string, 0, len(extraWarnings))
		for _, w := range extraWarnings {
			lines = append(lines, "  - "+w)
		}
		paragraphs = append(paragraphs, t("tui.import_done_warnings", strings.Join(lines, "\n")))
	}
	if attachErr != nil {
		paragraphs = append(paragraphs, t("tui.import_done_attach_failed", attachErr.Error()))
	}
	return paragraphs
}

func importPromptTitle(dialog *importPromptDialog) string {
	switch dialog.phase {
	case confirmRunning:
		return t("tui.import_title_running")
	case confirmFinished:
		if dialog.blocked {
			return t("tui.import_title_blocked")
		}
		if dialog.failed {
			return t("tui.import_title_failed")
		}
		return t("tui.import_title_done")
	default:
		return t("tui.import_title")
	}
}

func importPromptHint(dialog *importPromptDialog) string {
	switch dialog.phase {
	case confirmRunning:
		return t("tui.import_keys_running")
	case confirmFinished:
		return t("tui.import_keys_close")
	default:
		if dialog.allowOtherOptions {
			return t("tui.import_keys_first_upgrade")
		}
		return t("tui.import_keys")
	}
}

func (a *App) renderImportPrompt() (popupBox, string) {
	dialog := a.ImportPrompt
	var paragraphs []string
	switch dialog.phase {
	case confirmRunning:
		msg := strings.TrimSpace(dialog.progress.Message)
		if msg == "" && strings.TrimSpace(dialog.progress.Step) != "" {
			msg = t("tui.import_running_step", dialog.progress.Step)
		}
		if msg == "" {
			msg = t("tui.import_title_running")
		}
		if dialog.progress.Total > 0 {
			msg = t("tui.import_running_progress", msg, dialog.progress.Done, dialog.progress.Total)
		}
		paragraphs = []string{msg}
	case confirmFinished:
		if len(dialog.paragraphs) > 0 {
			paragraphs = slices.Clone(dialog.paragraphs)
		} else {
			paragraphs = []string{dialog.message}
		}
	default:
		if plan := dialog.decision.Plan; plan != nil {
			if summary := strings.TrimSpace(plan.Summary); summary != "" {
				paragraphs = append(paragraphs, summary)
			}
			if plan.ActiveCards > 0 {
				paragraphs = append(paragraphs, t("tui.import_active_warning"))
			}
			switch {
			case plan.WillStartLocalServer && plan.WillRegisterServices:
				paragraphs = append(paragraphs, t("tui.import_service_both", plan.ServerURL))
			case plan.WillStartLocalServer:
				paragraphs = append(paragraphs, t("tui.import_service_start", plan.ServerURL))
			case plan.WillRegisterServices:
				paragraphs = append(paragraphs, t("tui.import_service_register"))
			}
		}
	}
	return a.renderConfirm(paragraphs, importPromptHint(dialog), importPromptTitle(dialog), &dialog.bodyView)
}

func (a *App) handleImportPromptMouse(x, y, buttons int) {
	if a.ImportPrompt == nil {
		return
	}
	a.ImportPrompt.handleWheel(x, y, buttons, nil, nil)
}

func defaultMigrateCommand(decision menu.AutoImportDecision) string {
	dir := strings.TrimSpace(decision.ProjectRoot)
	if dir == "" && decision.Plan != nil {
		dir = strings.TrimSpace(decision.Plan.ProjectRoot)
	}
	if dir == "" {
		dir = strings.TrimSpace(decision.BoardDir)
	}
	if dir == "" {
		return "kander migrate"
	}
	return "kander migrate --from " + importShellQuote(dir)
}

func importShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := range len(s) {
		c := s[i]
		isWinSep := runtime.GOOS == "windows" && c == '\\'
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '/' || isWinSep || c == '.' || c == '_' || c == '-' || c == ':' || c == '=' || c == '~') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func hasPendingV1Migration() bool {
	home, err := remote.Home()
	if err != nil {
		return false
	}
	rec, err := remote.ReadHostRecord(home)
	return err == nil && rec.V1MigrationPending && rec.V1MigrationGuidedAt == ""
}
