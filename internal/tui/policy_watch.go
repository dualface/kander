package tui

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
)

const policyRequestTimeout = 15 * time.Second

type policyWatch struct {
	read  func(context.Context) (snapshot config.PolicySnapshot, cacheErr, err error)
	write func(context.Context, uint64, json.RawMessage) (snapshot config.PolicySnapshot, cacheErr, err error)

	known config.PolicySnapshot

	cacheStale bool

	readQueued bool
	resetFor   *menu.Session

	writeFor      *menu.Session
	seq, inFlight uint64

	inFlightFor *menu.Session
	cancel      context.CancelFunc
}

type policyResult struct {
	seq      uint64
	write    bool
	snapshot config.PolicySnapshot
	cacheErr error
	err      error
}

func (a *App) attachPolicy(session *remote.Session) {
	a.cancelPolicy()
	a.policy = policyWatch{seq: a.policy.seq, known: remote.PolicySnapshot(session.CurrentPolicy())}

	a.policy.read = func(ctx context.Context) (config.PolicySnapshot, error, error) {
		policy, cacheErr, err := session.FetchPolicy(ctx)
		if err != nil {
			return config.PolicySnapshot{}, nil, err
		}
		session.AdoptPolicy(policy)
		return remote.PolicySnapshot(policy), cacheErr, nil
	}
	a.policy.write = func(ctx context.Context, expected uint64, values json.RawMessage) (config.PolicySnapshot, error, error) {
		written, cacheErr, err := session.WritePolicy(ctx, api.PolicyWrite{ExpectedRevision: expected, Values: values})
		if err != nil {
			return config.PolicySnapshot{}, nil, err
		}
		session.AdoptPolicy(written)
		return remote.PolicySnapshot(written), cacheErr, nil
	}
}

func (a *App) attachKnownPolicy(session *menu.Session) {
	if a.policy.read != nil && session != nil {
		session.AttachPolicy(a.policy.known)
	}
}

func (a *App) cancelPolicy() {
	if a.policy.cancel != nil {
		a.policy.cancel()
		a.policy.cancel = nil
	}
	a.policy.seq++
	a.policy.inFlight = 0
	a.policy.inFlightFor = nil
}

func (a *App) notePolicyPage(page api.EventPage) {
	watch := &a.policy
	if watch.read == nil {
		return
	}
	if page.Reset || watch.cacheStale {
		watch.readQueued = true
		return
	}
	if page.PolicyRevision > 0 && (page.PolicyEpoch != watch.known.Epoch || page.PolicyRevision > watch.known.Revision) {
		watch.readQueued = true
		return
	}
	for _, e := range page.Events {
		if e.Kind == api.EventProjectPolicyChanged && e.Revision > watch.known.Revision {
			watch.readQueued = true
			return
		}
	}
}

func (a *App) queuePolicyWrite(session *menu.Session) {
	a.policy.writeFor = session
}

func (a *App) takePolicy() tea.Cmd {
	watch := &a.policy
	if watch.read == nil || !a.Running || watch.inFlight != 0 {
		return nil
	}
	var expected uint64
	var values json.RawMessage
	session := watch.writeFor
	watch.writeFor = nil
	if session != nil && session.PolicyDirty() {
		var err error
		if expected, values, err = session.PolicyWrite(); err != nil {
			if panel := a.Options; panel != nil && panel.session == session {
				panel.policyNotice = t("tui.policy_save_failed", err.Error())
			}
			session = nil
		}
	} else {
		session = nil
	}
	if session == nil && !watch.readQueued {
		return nil
	}
	watch.seq++
	seq := watch.seq
	watch.inFlight = seq
	ctx, cancel := context.WithTimeout(context.Background(), policyRequestTimeout)
	watch.cancel = cancel
	if session != nil {
		watch.inFlightFor = session
		write := watch.write
		return func() tea.Msg {
			defer cancel()
			snapshot, cacheErr, err := write(ctx, expected, values)
			return workMsg{payload: policyResult{seq: seq, write: true, snapshot: snapshot, cacheErr: cacheErr, err: err}}
		}
	}
	watch.readQueued = false
	read := watch.read
	return func() tea.Msg {
		defer cancel()
		snapshot, cacheErr, err := read(ctx)
		return workMsg{payload: policyResult{seq: seq, snapshot: snapshot, cacheErr: cacheErr, err: err}}
	}
}

func (a *App) applyPolicyResult(result policyResult) tea.Cmd {
	watch := &a.policy
	if result.seq != watch.inFlight {
		return nil
	}
	owner := watch.inFlightFor
	watch.inFlight, watch.inFlightFor, watch.cancel = 0, nil, nil
	panel := a.Options
	if panel != nil && panel.session == nil {
		panel = nil
	}
	if result.write {
		return a.applyPolicyWrite(panel, owner, result)
	}
	reset := watch.resetFor
	watch.resetFor = nil
	if result.err != nil {
		message := t("tui.policy_refresh_failed", result.err.Error())
		a.showFocusNotice(message)
		if panel != nil && (reset == nil || reset != panel.session) {
			panel.policyNotice = message
		}
		return nil
	}
	a.acceptPolicy(panel, result)
	if panel == nil {
		return nil
	}
	switch {
	case reset != nil && reset == panel.session:
		panel.session.ResetPolicy(result.snapshot)
		panel.dirty = panel.session.HasUnsaved()
	case panel.session.AttachPolicy(result.snapshot):
		panel.policyNotice = t("tui.policy_changed_on_server", strconv.FormatUint(result.snapshot.Revision, 10))
		return nil
	}
	return panel.refreshPolicyView()
}

func (a *App) acceptPolicy(panel *optionsPanel, result policyResult) {
	a.policy.known = result.snapshot
	a.policy.cacheStale = result.cacheErr != nil
	if result.cacheErr != nil {
		message := t("tui.policy_cache_failed", result.cacheErr.Error())
		a.showFocusNotice(message)
		if panel != nil {
			panel.policyNotice = message
		}
	}
}

func (a *App) applyPolicyWrite(panel *optionsPanel, owner *menu.Session, result policyResult) tea.Cmd {
	own := panel != nil && panel.session == owner
	switch {
	case api.IsCode(result.err, api.CodePolicyRevisionConflict):

		a.policy.readQueued = true
		if own {
			a.policy.resetFor = owner
			panel.policyNotice = t("tui.policy_conflict")
		}
		return nil
	case result.err != nil:
		if own {
			panel.policyNotice = t("tui.policy_save_failed", result.err.Error())
		}
		return nil
	}
	a.acceptPolicy(panel, result)
	if panel == nil {
		return nil
	}
	if !own {
		if panel.session.AttachPolicy(result.snapshot) {
			panel.policyNotice = t("tui.policy_changed_on_server", strconv.FormatUint(result.snapshot.Revision, 10))
			return nil
		}
		return panel.refreshPolicyView()
	}
	panel.session.AcceptPolicyWrite(result.snapshot)
	panel.dirty = panel.session.HasUnsaved()
	if result.cacheErr == nil {
		panel.policyNotice = t("tui.policy_saved", strconv.FormatUint(result.snapshot.Revision, 10))
	}
	return panel.refreshPolicyView()
}

func (p *optionsPanel) refreshPolicyView() tea.Cmd {
	if p.viewingFlow() {
		p.refreshFlowReport()
		return nil
	}
	return p.resizeForm()
}

func (p *optionsPanel) queuePolicySave() {
	if p.session != nil && p.session.PolicyDirty() {
		p.app.queuePolicyWrite(p.session)
	}
}
