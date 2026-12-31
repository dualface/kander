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
	ServerURL  string `json:"server_url"`
	ClientID   string `json:"client_id"`
	ProjectID  string `json:"project_id"`
	TaskID     string `json:"task_id"`
	Generation uint64 `json:"generation"`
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
	pending := u.state.Installed != nil && (len(u.state.Installed.PendingNotifications) > 0 || !u.state.Installed.NotifyCompleted)
	running := u.notifyRunning
	u.mu.Unlock()
	if pending && running {
		u.wakeNotify()
	}
}

func (u *rulesUpdater) snapshotNotifyTargets(changedFiles []string) []rulesNotifyTarget {
	if u.o.Home == "" || len(notifyRelevantFiles(changedFiles)) == 0 {
		return nil
	}
	creds, err := u.scanFn(u.o.Home)
	if err != nil {
		u.log.Warn("execution credentials could not be read for rules notification", "error", err)
		return nil
	}
	return eligibleNotifyTargets(creds)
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

func mergeNotifyTargets(existing, added []rulesNotifyTarget, notified []string) []rulesNotifyTarget {
	done := make(map[string]struct{}, len(notified))
	for _, k := range notified {
		done[k] = struct{}{}
	}
	seen := map[string]struct{}{}
	var out []rulesNotifyTarget
	add := func(list []rulesNotifyTarget) {
		for _, t := range list {
			k := t.key()
			if _, ok := done[k]; ok {
				continue
			}
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, t)
		}
	}
	add(existing)
	add(added)
	slices.SortFunc(out, func(a, b rulesNotifyTarget) int { return strings.Compare(a.key(), b.key()) })
	return out
}

func (u *rulesUpdater) notifyPending(ctx context.Context) {
	if ctx.Err() != nil {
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
	relevant := notifyRelevantFiles(rec.ChangedFiles)
	completed := rec.NotifyCompleted
	pending := slices.Clone(rec.PendingNotifications)
	notified := slices.Clone(rec.Notified)
	u.mu.Unlock()

	if len(relevant) == 0 {
		if len(pending) > 0 || !completed {
			u.mu.Lock()
			if u.state.Installed != nil && u.state.Installed.PackageSHA256 == pkgSHA {
				u.state.Installed.PendingNotifications = nil
				u.state.Installed.NotifyCompleted = true
				_ = u.persistStateLocked()
			}
			u.mu.Unlock()
		}
		return
	}
	if len(pending) == 0 && completed {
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
	if len(pending) == 0 && !completed {
		pending = mergeNotifyTargets(nil, slices.Collect(maps.Values(liveMap)), notified)
		u.mu.Lock()
		if u.state.Installed != nil && u.state.Installed.PackageSHA256 == pkgSHA {
			u.state.Installed.PendingNotifications = slices.Clone(pending)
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

	message := formatRulesNotifyMessage(displayVer, relevant)
	for _, target := range pending {
		if ctx.Err() != nil {
			return
		}
		key := target.key()
		if _, alive := liveMap[key]; !alive {
			u.settleNotifyTarget(pkgSHA, key, false)
			continue
		}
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
	if len(rec.PendingNotifications) == 0 {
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
