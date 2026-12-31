package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/rulespack"
)

type rulesNotifyTarget struct {
	ServerURL    string   `json:"server_url"`
	ClientID     string   `json:"client_id"`
	ProjectID    string   `json:"project_id"`
	TaskID       string   `json:"task_id"`
	Generation   uint64   `json:"generation"`
	ChangedFiles []string `json:"changed_files,omitempty"`
}

func (t rulesNotifyTarget) key() string {
	return fmt.Sprintf("%s\x00%s\x00%s\x00%d", t.ServerURL, t.ProjectID, t.TaskID, t.Generation)
}

func (u *rulesUpdater) runNotifications(ctx context.Context) {
	u.mu.Lock()
	u.notifyRunning = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.notifyRunning = false
		u.mu.Unlock()
	}()
	u.notifyPending(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-u.notifyWake:
			u.notifyPending(ctx)
		}
	}
}

func (u *rulesUpdater) wakeNotify() {
	select {
	case u.notifyWake <- struct{}{}:
	default:
	}
}

func (u *rulesUpdater) maybeWakeNotify() {
	u.mu.Lock()
	pending := u.state.Installed != nil && (len(u.state.Installed.PendingNotifications) > 0 || !u.state.Installed.NotifyCompleted || u.state.Installed.NotifyNeedsScan)
	running := u.notifyRunning
	u.mu.Unlock()
	if pending && running {
		u.wakeNotify()
	}
}

type notifyScanStatus int

const (
	notifyScanSkipped notifyScanStatus = iota
	notifyScanSucceeded
	notifyScanFailed
)

func (u *rulesUpdater) snapshotNotifyTargets(changedFiles []string) ([]rulesNotifyTarget, notifyScanStatus) {
	if u.o.Home == "" || len(notifyRelevantFiles(changedFiles)) == 0 {
		return nil, notifyScanSkipped
	}
	creds, err := u.scanFn(u.o.Home)
	if err != nil {
		u.log.Warn("execution credentials could not be read for rules notification", "error", err)
		return nil, notifyScanFailed
	}
	return eligibleNotifyTargets(creds), notifyScanSucceeded
}

func eligibleNotifyTargets(creds []remote.Credential) []rulesNotifyTarget {
	seen := map[string]struct{}{}
	var out []rulesNotifyTarget
	for _, c := range creds {
		if c.Lost || c.ResourceKind != "" {
			continue
		}
		if strings.TrimSpace(c.Window) == "" || strings.TrimSpace(c.Session) == "" {
			continue
		}
		if c.ServerURL == "" || c.ProjectID == "" || c.TaskID == "" || c.ClientID == "" {
			continue
		}
		t := rulesNotifyTarget{
			ServerURL:  c.ServerURL,
			ClientID:   c.ClientID,
			ProjectID:  c.ProjectID,
			TaskID:     c.TaskID,
			Generation: c.Generation,
		}
		k := t.key()
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b rulesNotifyTarget) int { return strings.Compare(a.key(), b.key()) })
	return out
}

func targetPendingFiles(t rulesNotifyTarget, recChanged []string) []string {
	if files := notifyRelevantFiles(t.ChangedFiles); len(files) > 0 {
		return files
	}
	return notifyRelevantFiles(recChanged)
}

func withNotifyFiles(targets []rulesNotifyTarget, files []string) []rulesNotifyTarget {
	relevant := notifyRelevantFiles(files)
	if len(relevant) == 0 || len(targets) == 0 {
		return nil
	}
	out := make([]rulesNotifyTarget, len(targets))
	for i, t := range targets {
		t.ChangedFiles = slices.Clone(relevant)
		out[i] = t
	}
	return out
}

func mergeNotifyTargets(existing, added []rulesNotifyTarget, notified []string) []rulesNotifyTarget {
	done := make(map[string]struct{}, len(notified))
	for _, k := range notified {
		done[k] = struct{}{}
	}
	byKey := map[string]rulesNotifyTarget{}
	add := func(list []rulesNotifyTarget) {
		for _, t := range list {
			k := t.key()
			if _, ok := done[k]; ok {
				continue
			}
			t.ChangedFiles = notifyRelevantFiles(t.ChangedFiles)
			if prev, ok := byKey[k]; ok {
				prev.ChangedFiles = mergeSortedUnique(prev.ChangedFiles, t.ChangedFiles)
				byKey[k] = prev
			} else {
				byKey[k] = t
			}
		}
	}
	add(existing)
	add(added)
	out := slices.Collect(maps.Values(byKey))
	slices.SortFunc(out, func(a, b rulesNotifyTarget) int { return strings.Compare(a.key(), b.key()) })
	return out
}

func recordUnscannedFiles(r *rulesInstalledRecord) []string {
	if r == nil {
		return nil
	}
	if files := notifyRelevantFiles(r.PendingScanFiles); len(files) > 0 {
		return files
	}
	if r.NotifyNeedsScan || (!r.NotifyCompleted && len(r.PendingNotifications) == 0) {
		return notifyRelevantFiles(r.ChangedFiles)
	}
	return nil
}

func carryOverPendingNotifications(prev, next *rulesInstalledRecord, nextScanned bool) {
	if prev == nil || next == nil || prev.PackageSHA256 == next.PackageSHA256 {
		return
	}
	var carried []rulesNotifyTarget
	for _, pt := range prev.PendingNotifications {
		files := targetPendingFiles(pt, prev.ChangedFiles)
		if len(files) == 0 {
			continue
		}
		pt.ChangedFiles = files
		carried = append(carried, pt)
	}
	if len(carried) > 0 {
		next.PendingNotifications = mergeNotifyTargets(next.PendingNotifications, carried, next.Notified)
	}
	prevUnscanned := recordUnscannedFiles(prev)
	if len(prevUnscanned) == 0 {
		return
	}
	if nextScanned {
		prevDone := make(map[string]struct{}, len(prev.Notified))
		for _, k := range prev.Notified {
			prevDone[k] = struct{}{}
		}
		for i, t := range next.PendingNotifications {
			if _, ok := prevDone[t.key()]; ok {
				continue
			}
			next.PendingNotifications[i].ChangedFiles = mergeSortedUnique(targetPendingFiles(t, next.ChangedFiles), prevUnscanned)
		}
		return
	}
	next.NotifyNeedsScan = true
	next.PendingScanFiles = mergeSortedUnique(next.PendingScanFiles, prevUnscanned)
}

func (u *rulesUpdater) notifyPending(ctx context.Context) {
	if ctx.Err() != nil || u.o.Home == "" {
		return
	}
	paths, err := u.rulesPaths()
	if err != nil {
		return
	}
	active, err := u.activeFn(paths)
	if err != nil || !u.reconcileActiveRecord(active) {
		return
	}

	u.mu.Lock()
	rec := u.state.Installed
	if rec == nil {
		u.mu.Unlock()
		return
	}
	pkgSHA := rec.PackageSHA256
	displayVer := rulespack.DisplayVersion(rec.RulesVersion, rec.Revision)
	recChanged := slices.Clone(rec.ChangedFiles)
	relevant := notifyRelevantFiles(recChanged)
	scanFiles := mergeSortedUnique(relevant, notifyRelevantFiles(rec.PendingScanFiles))
	completed := rec.NotifyCompleted
	needsScan := rec.NotifyNeedsScan
	pending := slices.Clone(rec.PendingNotifications)
	notified := slices.Clone(rec.Notified)
	u.mu.Unlock()

	if len(scanFiles) == 0 && len(pending) == 0 {
		if !completed || needsScan {
			u.mu.Lock()
			if u.state.Installed != nil && u.state.Installed.PackageSHA256 == pkgSHA {
				u.state.Installed.PendingNotifications = nil
				u.state.Installed.NotifyNeedsScan = false
				u.state.Installed.PendingScanFiles = nil
				u.state.Installed.NotifyCompleted = true
				_ = u.persistStateLocked()
			}
			u.mu.Unlock()
		}
		return
	}
	if len(pending) == 0 && completed && !needsScan {
		return
	}

	creds, credErr := u.scanFn(u.o.Home)
	if credErr != nil {
		u.log.Warn("execution credentials could not be read for rules notification", "error", credErr)
		return
	}
	liveMap := map[string]rulesNotifyTarget{}
	for _, t := range eligibleNotifyTargets(creds) {
		liveMap[t.key()] = t
	}
	if (needsScan || (len(pending) == 0 && !completed)) && len(scanFiles) > 0 {
		rescanned := withNotifyFiles(slices.Collect(maps.Values(liveMap)), scanFiles)
		pending = mergeNotifyTargets(pending, rescanned, notified)
		u.mu.Lock()
		if u.state.Installed != nil && u.state.Installed.PackageSHA256 == pkgSHA {
			u.state.Installed.PendingNotifications = slices.Clone(pending)
			u.state.Installed.NotifyNeedsScan = false
			u.state.Installed.PendingScanFiles = nil
			if len(pending) == 0 {
				u.state.Installed.NotifyCompleted = true
			}
			_ = u.persistStateLocked()
		}
		u.mu.Unlock()
		if len(pending) == 0 {
			return
		}
	}

	for _, target := range pending {
		if ctx.Err() != nil {
			return
		}
		key := target.key()
		if _, alive := liveMap[key]; !alive {
			u.settleNotifyTarget(pkgSHA, key, false)
			continue
		}
		targetFiles := targetPendingFiles(target, recChanged)
		if len(targetFiles) == 0 {
			u.settleNotifyTarget(pkgSHA, key, false)
			continue
		}
		message := formatRulesNotifyMessage(displayVer, targetFiles)
		c, err := client.New(target.ServerURL, target.ClientID)
		if err != nil {
			u.log.Warn("rules update notification client unavailable", "task", target.TaskID, "error", err)
			u.settleNotifyTarget(pkgSHA, key, true)
			continue
		}
		c.Retries = 0
		project := c.Project(target.ProjectID)

		showCtx, showCancel := context.WithTimeout(ctx, notifyCallTimeout)
		task, err := project.Show(showCtx, target.TaskID)
		showCancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if isDeterministicRejection(err) {
				u.log.Warn("rules update notification skipped after task lookup refusal", "task", target.TaskID, "error", err)
				u.settleNotifyTarget(pkgSHA, key, true)
			} else {
				u.log.Warn("rules update notification deferred; task lookup failed", "task", target.TaskID, "error", err)
			}
			continue
		}
		if task.State != "working" && task.State != "review" {
			u.settleNotifyTarget(pkgSHA, key, false)
			continue
		}

		reqCtx, reqCancel := context.WithTimeout(ctx, notifyCallTimeout)
		_, err = project.CreateRequest(reqCtx, rulesNotifyIdempotencyKey(pkgSHA, target.TaskID, target.Generation), target.TaskID, api.NewCollabRequest{
			Kind:             api.RequestNote,
			Message:          message,
			FromClient:       target.ClientID,
			TargetGeneration: target.Generation,
		})
		reqCancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if isDeterministicRejection(err) {
				u.log.Warn("rules update notification rejected by server", "task", target.TaskID, "generation", target.Generation, "error", err)
				u.settleNotifyTarget(pkgSHA, key, true)
			} else {
				u.log.Warn("rules update notification failed; will retry", "task", target.TaskID, "generation", target.Generation, "error", err)
			}
			continue
		}
		u.settleNotifyTarget(pkgSHA, key, true)
	}
}

func (u *rulesUpdater) settleNotifyTarget(pkgSHA, key string, markNotified bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	rec := u.state.Installed
	if rec == nil || rec.PackageSHA256 != pkgSHA {
		return
	}
	if markNotified && !slices.Contains(rec.Notified, key) {
		rec.Notified = append(rec.Notified, key)
		slices.Sort(rec.Notified)
	}
	rec.PendingNotifications = slices.DeleteFunc(rec.PendingNotifications, func(t rulesNotifyTarget) bool {
		return t.key() == key
	})
	if len(rec.PendingNotifications) == 0 && !rec.NotifyNeedsScan {
		rec.NotifyCompleted = true
	}
	if err := u.persistStateLocked(); err != nil {
		u.log.Warn("rules-update.json could not persist notification progress", "error", err)
	}
}

func isDeterministicRejection(err error) bool {
	if !client.IsKanderAPIError(err) {
		return false
	}
	var apiErr *api.Error
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.Code == api.CodeNotReady || apiErr.Status >= 500 {
		return false
	}
	return true
}

func rulesNotifyIdempotencyKey(pkgSHA, taskID string, generation uint64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "rules-notify:%s:%s:%d", pkgSHA, taskID, generation))
	return "rules-notify-" + hex.EncodeToString(sum[:16])
}

func notifyRelevantFiles(changed []string) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, name := range changed {
		if strings.HasPrefix(name, "leader/") || strings.HasPrefix(name, "templates/") {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func formatRulesNotifyMessage(displayVersion string, relevantFiles []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Kander workflow rules were updated to %s.\n\n", displayVersion)
	b.WriteString("Changed rule files:\n")
	limit := min(len(relevantFiles), maxNotifyFilesListed)
	for _, name := range relevantFiles[:limit] {
		fmt.Fprintf(&b, "- %s\n", name)
	}
	if extra := len(relevantFiles) - limit; extra > 0 {
		fmt.Fprintf(&b, "... and %d more files\n", extra)
	}
	b.WriteString("\nRe-read only the listed files that you have already read and still need for this task.")
	return b.String()
}
