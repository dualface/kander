package tui

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
)

var overviewSwitchTimeout = 15 * time.Second

type overviewSwitchState struct {
	seq          uint64
	projectID    string
	name         string
	root         string
	serverURL    string
	targetTaskID string
}

type overviewSwitchResult struct {
	instance     uint64
	seq          uint64
	projectID    string
	name         string
	root         string
	serverURL    string
	targetTaskID string
	session      *remote.Session
	remarks      []string
	err          error
}

func resolveOverviewLocalRoot(projects []remote.ProjectRegistration, projectID, serverURL string, isDir func(string) bool) string {
	if projectID == "" || serverURL == "" || isDir == nil {
		return ""
	}
	origin := config.PolicyOrigin(serverURL)
	var best remote.ProjectRegistration
	found := false
	for _, reg := range projects {
		if reg.EffectiveProjectID() != projectID {
			continue
		}
		if config.PolicyOrigin(reg.ServerURL) != origin {
			continue
		}
		if reg.Root == "" || !isDir(reg.Root) {
			continue
		}
		if !found || reg.RegisteredAt.After(best.RegisteredAt) {
			best = reg
			found = true
		}
	}
	if !found {
		return ""
	}
	return best.Root
}

func isExistingDir(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func populateOverviewLocalRoots(snapshot *OverviewSnapshot, home, serverURL string) {
	if snapshot == nil || len(snapshot.Projects) == 0 {
		return
	}
	if home == "" {
		resolved, err := remote.Home()
		if err != nil {
			return
		}
		home = resolved
	}
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		return
	}
	for i := range snapshot.Projects {
		snapshot.Projects[i].LocalRoot = resolveOverviewLocalRoot(record.Projects, snapshot.Projects[i].ID, serverURL, isExistingDir)
	}
}

type remoteSessionOpener func(ctx context.Context, cfg *config.Config, dir string, options remote.OpenOptions) (*remote.Session, error)

type overviewOpenOutcome struct {
	session *remote.Session
	remarks []string
	err     error
}

func defaultOverviewProjectOpener(ctx context.Context, root, expectedProjectID, expectedServerURL string) (*remote.Session, []string, error) {
	return openOverviewProjectWith(ctx, root, expectedProjectID, expectedServerURL, overviewSwitchTimeout, config.LoadFor, remote.OpenWith)
}

func validateOverviewSwitchOutcome(
	userCtx, budgetCtx context.Context,
	expectedProjectID, expectedServerURL string,
	res overviewOpenOutcome,
) (*remote.Session, []string, error) {
	if userCtx.Err() != nil {
		return nil, res.remarks, userCtx.Err()
	}
	if budgetCtx.Err() != nil {
		return nil, res.remarks, context.DeadlineExceeded
	}
	if res.err != nil {
		return nil, res.remarks, res.err
	}
	if res.session == nil || res.session.Info.ID != expectedProjectID {
		return nil, res.remarks, errors.New(t("tui.overview_switch_id_mismatch"))
	}
	if expectedServerURL != "" && config.PolicyOrigin(res.session.ServerURL) != config.PolicyOrigin(expectedServerURL) {
		return nil, res.remarks, errors.New(t("tui.overview_switch_server_mismatch"))
	}
	return res.session, res.remarks, nil
}

func openOverviewProjectWith(
	ctx context.Context,
	root, expectedProjectID, expectedServerURL string,
	timeout time.Duration,
	loadConfig func(string) (*config.Config, error),
	openSession remoteSessionOpener,
) (*remote.Session, []string, error) {
	cfg, err := loadConfig(root)
	if err != nil {
		return nil, nil, err
	}
	if expectedServerURL != "" && config.PolicyOrigin(config.ServerURL(cfg)) != config.PolicyOrigin(expectedServerURL) {
		return nil, nil, errors.New(t("tui.overview_switch_server_mismatch"))
	}
	timeoutCtx, cancelTimeout := context.WithTimeout(ctx, timeout)
	defer cancelTimeout()
	openCtx := servicectl.WithCancelParent(timeoutCtx, ctx)

	var remarksMu sync.Mutex
	var remarks []string
	collectRemarks := func() []string {
		remarksMu.Lock()
		defer remarksMu.Unlock()
		return slices.Clone(remarks)
	}

	done := make(chan overviewOpenOutcome, 1)
	go func() {
		session, err := openSession(openCtx, cfg, root, remote.OpenOptions{
			StopAfterStartDeadline: true,
			OnRemark: func(_, text string) {
				if cleaned := sanitizeOverviewText(text); cleaned != "" {
					remarksMu.Lock()
					remarks = append(remarks, cleaned)
					remarksMu.Unlock()
				}
			},
		})
		done <- overviewOpenOutcome{session: session, err: err}
	}()

	select {
	case res := <-done:
		res.remarks = collectRemarks()
		return validateOverviewSwitchOutcome(ctx, timeoutCtx, expectedProjectID, expectedServerURL, res)
	case <-ctx.Done():
		return nil, collectRemarks(), ctx.Err()
	case <-timeoutCtx.Done():
		return nil, collectRemarks(), context.DeadlineExceeded
	}
}

func (a *App) cancelOverviewSwitch() {
	if a.overviewSwitchCancel != nil {
		a.overviewSwitchCancel()
		a.overviewSwitchCancel = nil
	}
	if a.Overview != nil {
		a.Overview.switching = nil
	}
	a.overviewSwitchSeq++
}

func (a *App) setOverviewSwitchNotice(msg string) {
	if a.Overview == nil {
		return
	}
	if a.Overview.dialog != nil {
		a.Overview.dialog.setNotice(msg, true)
		return
	}
	a.setOverviewNotice(msg, "")
}

func (a *App) switchOverviewProject(proj OverviewProject, targetTaskID string) {
	st := a.Overview
	if st == nil {
		return
	}
	if proj.Current {
		a.closeOverview()
		if targetTaskID != "" {
			a.focusBoardTaskByID(targetTaskID, true)
		}
		return
	}
	if st.switching != nil {
		return
	}
	if a.workInFlight > 0 || a.pendingWork != nil || a.focusRunning {
		a.setOverviewSwitchNotice(t("tui.overview_switch_busy"))
		return
	}
	if proj.LocalRoot == "" {
		a.setOverviewSwitchNotice(t("tui.overview_switch_unregistered", sanitizeOverviewText(proj.Name)))
		return
	}
	a.overviewSwitchSeq++
	seq := a.overviewSwitchSeq
	inst := st.instance
	name := sanitizeOverviewText(proj.Name)
	root := proj.LocalRoot
	projectID := proj.ID
	sessionURL := ""
	if a.remoteSession != nil {
		sessionURL = a.remoteSession.ServerURL
	}
	expectedServerURL := cmp.Or(st.snapshot.ServerURL, sessionURL)
	ctx, cancel := context.WithCancel(context.Background())
	a.overviewSwitchCancel = cancel
	a.clearOverviewNotice()
	if st.dialog != nil {
		st.dialog.clearNotice()
	}
	st.switching = &overviewSwitchState{
		seq:          seq,
		projectID:    projectID,
		name:         name,
		root:         root,
		serverURL:    expectedServerURL,
		targetTaskID: targetTaskID,
	}
	opener := a.OpenProjectSession
	a.pendingWork = func() any {
		if opener == nil {
			return overviewSwitchResult{
				instance:     inst,
				seq:          seq,
				projectID:    projectID,
				name:         name,
				root:         root,
				serverURL:    expectedServerURL,
				targetTaskID: targetTaskID,
				err:          errors.New(t("tui.overview_unavailable")),
			}
		}
		session, remarks, err := opener(ctx, root, projectID, expectedServerURL)
		return overviewSwitchResult{
			instance:     inst,
			seq:          seq,
			projectID:    projectID,
			name:         name,
			root:         root,
			serverURL:    expectedServerURL,
			targetTaskID: targetTaskID,
			session:      session,
			remarks:      remarks,
			err:          err,
		}
	}
}

func formatOverviewSwitchFailure(err error, remarks []string) string {
	msg := t("tui.overview_switch_failed", sanitizeOverviewText(err.Error()))
	if len(remarks) > 0 {
		msg += " · " + strings.Join(remarks, " · ")
	}
	return sanitizeOverviewText(msg)
}

func (a *App) applyOverviewSwitch(result overviewSwitchResult) {
	st := a.Overview
	if st == nil || st.instance != result.instance || st.switching == nil || st.switching.seq != result.seq || result.seq != a.overviewSwitchSeq {
		return
	}
	a.overviewSwitchCancel = nil
	st.switching = nil

	var cleanRemarks []string
	for _, r := range result.remarks {
		if s := sanitizeOverviewText(r); s != "" {
			cleanRemarks = append(cleanRemarks, s)
		}
	}

	if result.err != nil {
		a.setOverviewSwitchNotice(formatOverviewSwitchFailure(result.err, cleanRemarks))
		return
	}
	if result.session == nil || result.session.Info.ID != result.projectID {
		a.setOverviewSwitchNotice(formatOverviewSwitchFailure(errors.New(t("tui.overview_switch_id_mismatch")), cleanRemarks))
		return
	}
	if result.serverURL != "" && config.PolicyOrigin(result.session.ServerURL) != config.PolicyOrigin(result.serverURL) {
		a.setOverviewSwitchNotice(formatOverviewSwitchFailure(errors.New(t("tui.overview_switch_server_mismatch")), cleanRemarks))
		return
	}

	prevSession := a.remoteSession
	a.cancelOverviewReads()
	st.loading = false
	a.cancelAgentStatus()
	a.cancelBoardEvents()
	a.cancelPolicy()
	a.cancelOwnedReads()
	a.cancelImportInspect()

	if a.ChangeWorkDir != nil {
		if err := a.ChangeWorkDir(result.root); err != nil {
			if prevSession != nil {
				attachRemoteBoard(a, prevSession)
			}
			a.setOverviewSwitchNotice(formatOverviewSwitchFailure(err, cleanRemarks))
			return
		}
	}

	attachRemoteBoard(a, result.session)
	a.resetBoardForProjectSwitch()
	a.pendingSwitchTaskID = result.targetTaskID
	a.closeOverview()
	a.requestBoardRefresh(true)
	if len(cleanRemarks) > 0 {
		a.showFocusNotice(strings.Join(cleanRemarks, " · "))
	}
}

func (a *App) resetBoardForProjectSwitch() {
	a.boardSessionGen++
	a.pendingSwitchTaskID = ""
	single := false
	if a.Model != nil {
		single = a.Model.Single
	}
	a.Model = newBoardModel(single)
	a.Searching = false
	a.closeDetail()
	a.DetailCursor = [2]int{0, 0}
	a.DetailLastFind = ""
	a.DetailLastChar = 0
	a.detailView = newDetailViewport()
	a.detailCache = detailRender{}

	a.agents.statuses = nil
	a.agents.last = time.Time{}

	a.Issues = nil
	a.issuesRepo = nil
	a.issuesListSeq++
	a.issuesDetailSeq++
	a.issuesImportSeq++
	a.issuesIndexSeq++
	a.issuesImporting = false

	a.TaskActions = nil
	a.actionSequence++
	a.StartConfirmation = nil
	a.startSequence++
	a.startNotice = nil
	a.Takeover = nil
	a.takeoverSeq++
	a.Chat = nil
	a.chatSeq++
	a.Session = nil
	a.Help = false
	a.CopyNotice = ""
	a.CopyNoticeUntil = time.Time{}
	a.LastRefresh = a.Now()
	a.ShowCursor = false
}
