package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

const (
	rulesUpdateStateFile   = "rules-update.json"
	rulesUpdateStateSchema = 1
	defaultRulesBudget     = 20 * time.Second
	defaultRulesRetryMin   = time.Minute
	defaultRulesRetryMax   = time.Hour
	maxNotifyFilesListed   = 50
	notifyCallTimeout      = 10 * time.Second
	maxRulesReportMessage  = 4096
)

type rulesInstalledRecord struct {
	Package              string              `json:"package,omitempty"`
	RulesVersion         string              `json:"rules_version,omitempty"`
	Revision             int                 `json:"revision,omitempty"`
	PackageSHA256        string              `json:"package_sha256,omitempty"`
	ChangedFiles         []string            `json:"changed_files,omitempty"`
	StagedHashes         map[string]string   `json:"staged_hashes,omitempty"`
	AckedServers         []string            `json:"acked_servers,omitempty"`
	Notified             []string            `json:"notified,omitempty"`
	PendingNotifications []rulesNotifyTarget `json:"pending_notifications,omitempty"`
	NotifyNeedsScan      bool                `json:"notify_needs_scan,omitzero"`
	PendingScanFiles     []string            `json:"pending_scan_files,omitempty"`
	NotifyCompleted      bool                `json:"notify_completed,omitzero"`
}

func (r *rulesInstalledRecord) matchesActive(active install.RulesSource) bool {
	if r == nil || active.Kind != install.RulesSourcePackage || active.Version == nil {
		return false
	}
	return r.PackageSHA256 != "" &&
		r.PackageSHA256 == active.Version.PackageSHA256 &&
		r.RulesVersion == active.Version.RulesVersion &&
		r.Revision == active.Version.Revision
}

type rulesUpdateState struct {
	Schema    int                   `json:"schema"`
	Installed *rulesInstalledRecord `json:"installed,omitempty"`
	Staging   *rulesInstalledRecord `json:"staging,omitempty"`
}

type rulesFailureKey struct {
	packageName    string
	sha256         string
	runningVersion string
}

type rulesFailureEntry struct {
	code      string
	message   string
	backoff   time.Duration
	nextRetry time.Time
	permanent bool
}

type rulesUpdater struct {
	o             Options
	workerID      string
	log           *slog.Logger
	installSem    chan struct{}
	notifyWake    chan struct{}
	budget        time.Duration
	retryMin      time.Duration
	retryMax      time.Duration
	supportsFn    func() (bool, string)
	installFn     func(context.Context, config.InstallPaths, *rulespack.Package) (install.RulesPackageInstallResult, error)
	activeFn      func(config.InstallPaths) (install.RulesSource, error)
	scanFn        func(string) ([]remote.Credential, error)
	mu            sync.Mutex
	state         rulesUpdateState
	failures      map[rulesFailureKey]rulesFailureEntry
	serverAcks    map[string]string
	notifyRunning bool
}

func newRulesUpdater(o Options, workerID string, log *slog.Logger) *rulesUpdater {
	if log == nil {
		log = slog.Default()
	}
	budget := o.RulesUpdateBudget
	if budget <= 0 {
		budget = defaultRulesBudget
	}
	retryMin := o.rulesRetryMinBackoff
	if retryMin <= 0 {
		retryMin = defaultRulesRetryMin
	}
	retryMax := o.rulesRetryMaxBackoff
	if retryMax <= 0 {
		retryMax = defaultRulesRetryMax
	}
	supportsFn := o.rulesSupportsUpdate
	if supportsFn == nil {
		supportsFn = install.SupportsOnlineRulesUpdate
	}
	installFn := o.rulesInstallPackage
	if installFn == nil {
		installFn = install.InstallRulesPackage
	}
	activeFn := o.rulesActiveSource
	if activeFn == nil {
		activeFn = install.ActiveRulesSource
	}
	u := &rulesUpdater{
		o:          o,
		workerID:   workerID,
		log:        log.With("component", "rules-update"),
		installSem: make(chan struct{}, 1),
		notifyWake: make(chan struct{}, 1),
		budget:     budget,
		retryMin:   retryMin,
		retryMax:   retryMax,
		supportsFn: supportsFn,
		installFn:  installFn,
		activeFn:   activeFn,
		scanFn:     remote.Credentials,
		failures:   map[rulesFailureKey]rulesFailureEntry{},
		serverAcks: map[string]string{},
	}
	u.state = u.loadState()
	return u
}

func (u *rulesUpdater) now() time.Time {
	if u.o.Now != nil {
		return u.o.Now()
	}
	return time.Now()
}

func (u *rulesUpdater) runningVersion() string {
	if u.o.Version != nil {
		return u.o.Version()
	}
	return version.String()
}

func (u *rulesUpdater) rulesPaths() (config.InstallPaths, error) {
	if u.o.RulesDir != "" {
		return config.InstallPaths{RulesDir: u.o.RulesDir}, nil
	}
	return config.GlobalInstallPaths()
}

func (u *rulesUpdater) statePath() string {
	return filepath.Join(u.o.Home, rulesUpdateStateFile)
}

func (u *rulesUpdater) loadState() rulesUpdateState {
	if u.o.Home == "" {
		return rulesUpdateState{Schema: rulesUpdateStateSchema}
	}
	data, ok, err := fs.ReadRegularFileIfExists(u.o.Home, u.statePath())
	if err != nil {
		u.log.Warn("rules-update.json could not be read", "error", err)
		return rulesUpdateState{Schema: rulesUpdateStateSchema}
	}
	if !ok {
		return rulesUpdateState{Schema: rulesUpdateStateSchema}
	}
	var st rulesUpdateState
	if err := json.Unmarshal(data, &st); err != nil || st.Schema != rulesUpdateStateSchema {
		u.log.Warn("ignoring invalid rules-update.json", "error", err)
		return rulesUpdateState{Schema: rulesUpdateStateSchema}
	}
	return st
}

func (u *rulesUpdater) persistStateLocked() error {
	if u.o.Home == "" {
		return nil
	}
	u.state.Schema = rulesUpdateStateSchema
	payload, err := json.MarshalIndent(u.state, "", "  ")
	if err != nil {
		return err
	}
	return fs.WriteTextAtomicPrivate(u.o.Home, u.statePath(), string(payload)+"\n", true)
}

func (u *rulesUpdater) reconcileActiveRecord(active install.RulesSource) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.state.Installed.matchesActive(active) {
		return true
	}
	if u.state.Staging.matchesActive(active) {
		promoted := *u.state.Staging
		promoted.StagedHashes = nil
		relevant := notifyRelevantFiles(promoted.ChangedFiles)
		promoted.PendingNotifications = withNotifyFiles(promoted.PendingNotifications, relevant)
		if promoted.NotifyNeedsScan && len(relevant) > 0 {
			promoted.PendingScanFiles = mergeSortedUnique(promoted.PendingScanFiles, relevant)
		}
		nextScanned := !promoted.NotifyNeedsScan && len(relevant) > 0
		carryOverPendingNotifications(u.state.Installed, &promoted, nextScanned)
		if len(promoted.PendingNotifications) > 0 || promoted.NotifyNeedsScan {
			promoted.NotifyCompleted = false
		}
		u.state.Installed = &promoted
		u.state.Staging = nil
		if err := u.persistStateLocked(); err != nil {
			u.log.Warn("rules-update.json could not promote staged install", "error", err)
		}
		return true
	}
	return false
}

func isRouteNotFound(err error) bool {
	var apiErr *api.Error
	return errors.As(err, &apiErr) && apiErr.Code == api.CodeRouteNotFound
}

func (u *rulesUpdater) syncBeforeHeartbeat(ctx context.Context, log *slog.Logger, c *client.Client, clientID, hostName, workerID string) (routeUnsupported bool) {
	running := u.runningVersion()
	if rulespack.IsDevVersion(running) {
		return false
	}
	if log == nil {
		log = u.log
	}
	started := u.now()
	remaining := func() time.Duration {
		return u.budget - u.now().Sub(started)
	}
	rem := remaining()
	if rem <= 0 {
		return false
	}
	offerCtx, offerCancel := context.WithTimeout(ctx, rem)
	offer, err := c.RulesOffer(offerCtx, running)
	offerCancel()
	if err != nil {
		if isRouteNotFound(err) {
			return true
		}
		if ctx.Err() == nil {
			log.Warn("rules offer query failed", "error", err)
		}
		return false
	}

	paths, pathsErr := u.rulesPaths()
	var (
		active    install.RulesSource
		activeErr error
	)
	if pathsErr == nil {
		active, activeErr = u.activeFn(paths)
	} else {
		activeErr = pathsErr
	}

	if offer.Status == api.RulesOfferNone {
		if activeErr == nil {
			u.reportUnconfirmedInstalled(ctx, log, c, clientID, hostName, workerID, running, active, remaining)
			u.maybeWakeNotify()
		}
		return false
	}

	supported, unsupportedReason := u.supportsFn()
	if !supported {
		u.reportOnce(ctx, log, c, api.HostRulesReport{
			ClientID:      clientID,
			Name:          hostName,
			WorkerID:      workerID,
			KanderVersion: running,
			Package:       safeOfferPackageName(offer.Package),
			Result:        api.RulesResultUnsupportedInstall,
			Message:       sanitizeReportMessage(unsupportedReason),
			Installed:     activeInstalledVersion(active),
		}, offerPackageSHA(offer.Package), remaining)
		return false
	}

	if offer.Status == api.RulesOfferKanderTooOld {
		if activeErr == nil && u.reportUnconfirmedInstalled(ctx, log, c, clientID, hostName, workerID, running, active, remaining) {
			u.maybeWakeNotify()
			return false
		}
		u.reportOnce(ctx, log, c, api.HostRulesReport{
			ClientID:      clientID,
			Name:          hostName,
			WorkerID:      workerID,
			KanderVersion: running,
			Package:       safeOfferPackageName(offer.Package),
			Result:        api.RulesResultKanderTooOld,
			Installed:     activeInstalledVersion(active),
		}, offerPackageSHA(offer.Package), remaining)
		u.maybeWakeNotify()
		return false
	}

	if offer.Status != api.RulesOfferAvailable {
		return false
	}
	if offer.Package == nil {
		log.Warn("server returned available rules offer without package metadata")
		return false
	}

	offerVer, offerRev, validName := rulespack.ParseAssetName(offer.Package.Name)
	if !validName || !rulespack.IsValidSHA256(offer.Package.SHA256) || offer.Package.Size > rulespack.MaxArchiveSize || !rulespack.Applicable(running, offerVer, offerRev, offer.Package.MinKanderVersion) {
		msg := "rules offer metadata is invalid or not applicable"
		if offer.Package.Size > rulespack.MaxArchiveSize {
			msg = fmt.Sprintf("rules package size %d exceeds %d bytes", offer.Package.Size, rulespack.MaxArchiveSize)
		}
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offer.Package, api.RulesCodePackageInvalid, msg, remaining)
		return false
	}

	failKey := rulesFailureKey{packageName: offer.Package.Name, sha256: offer.Package.SHA256, runningVersion: running}
	if activeErr != nil {
		if entry, blocked := u.checkBackoff(failKey); blocked {
			u.reportBlockedFailure(ctx, log, c, clientID, hostName, workerID, running, active, offer.Package, entry, remaining)
			return false
		}
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offer.Package, api.RulesCodeWriteFailed, activeErr.Error(), remaining)
		return false
	}

	if u.handleAlreadyCurrentOrNewer(ctx, log, c, clientID, hostName, workerID, running, active, offer.Package, offerVer, offerRev, remaining) {
		u.maybeWakeNotify()
		return false
	}

	if entry, blocked := u.checkBackoff(failKey); blocked {
		u.reportBlockedFailure(ctx, log, c, clientID, hostName, workerID, running, active, offer.Package, entry, remaining)
		return false
	}

	reportReserve := min(2*time.Second, u.budget/4)
	workBudget := remaining() - reportReserve
	if workBudget <= 0 {
		workBudget = remaining()
	}
	if workBudget <= 0 {
		return false
	}
	workCtx, workCancel := context.WithTimeout(ctx, workBudget)
	select {
	case u.installSem <- struct{}{}:
	case <-workCtx.Done():
		workCancel()
		if ctx.Err() != nil {
			return false
		}
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offer.Package, api.RulesCodeDownloadFailed, "timed out waiting for rules update lock", remaining)
		return false
	}

	installedNow, doneEarly := u.downloadAndInstallLocked(ctx, workCtx, log, c, paths, clientID, hostName, workerID, running, offer.Package, offerVer, offerRev, failKey, remaining)
	workCancel()
	<-u.installSem

	if doneEarly {
		u.maybeWakeNotify()
		return false
	}
	if installedNow {
		if refreshed, err := u.activeFn(paths); err == nil {
			u.reportUnconfirmedInstalled(ctx, log, c, clientID, hostName, workerID, running, refreshed, remaining)
		}
		u.maybeWakeNotify()
	}
	return false
}

func (u *rulesUpdater) downloadAndInstallLocked(
	ctx context.Context,
	workCtx context.Context,
	log *slog.Logger,
	c *client.Client,
	paths config.InstallPaths,
	clientID, hostName, workerID, running string,
	offerPkg *api.RulesPackageSummary,
	offerVer string,
	offerRev int,
	failKey rulesFailureKey,
	remaining func() time.Duration,
) (installedNow bool, doneEarly bool) {
	active, activeErr := u.activeFn(paths)
	if activeErr != nil {
		if entry, blocked := u.checkBackoff(failKey); blocked {
			u.reportBlockedFailure(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, entry, remaining)
			return false, true
		}
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, api.RulesCodeWriteFailed, activeErr.Error(), remaining)
		return false, true
	}
	if u.handleAlreadyCurrentOrNewer(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, offerVer, offerRev, remaining) {
		return false, true
	}
	if entry, blocked := u.checkBackoff(failKey); blocked {
		u.reportBlockedFailure(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, entry, remaining)
		return false, true
	}

	archive, dlErr := c.DownloadRulesPackage(workCtx, offerPkg.Name)
	if dlErr != nil {
		if ctx.Err() != nil {
			return false, true
		}
		code := api.RulesCodeDownloadFailed
		if errors.Is(dlErr, rulespack.ErrOversized) {
			code = api.RulesCodePackageInvalid
		}
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, code, dlErr.Error(), remaining)
		return false, true
	}

	pkg, parseErr := rulespack.Parse(archive, offerPkg.SHA256)
	if parseErr != nil {
		code := api.RulesCodePackageInvalid
		if errors.Is(parseErr, rulespack.ErrDigestMismatch) {
			code = api.RulesCodeDownloadFailed
		}
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, code, parseErr.Error(), remaining)
		return false, true
	}

	if pkg.Manifest.RulesVersion != offerVer || pkg.Manifest.Revision != offerRev {
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, api.RulesCodePackageInvalid,
			fmt.Sprintf("manifest version %s does not match package %s", pkg.Manifest.DisplayVersion(), offerPkg.Name), remaining)
		return false, true
	}
	if !rulespack.Applicable(running, pkg.Manifest.RulesVersion, pkg.Manifest.Revision, pkg.Manifest.MinKanderVersion) {
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, api.RulesCodePackageInvalid,
			fmt.Sprintf("rules package %s is not applicable to kander %s", pkg.Manifest.DisplayVersion(), running), remaining)
		return false, true
	}

	preChanged := computeChangedFiles(paths, pkg)
	recovered := u.recoveredChanges(paths, pkg, preChanged)
	preChanged = mergeSortedUnique(preChanged, recovered)
	preTargets, preScan := u.snapshotNotifyTargets(preChanged)
	if stageErr := u.stageInstallState(offerPkg.Name, pkg, preChanged, preTargets, preScan); stageErr != nil {
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, api.RulesCodeWriteFailed, stageErr.Error(), remaining)
		return false, true
	}

	res, instErr := u.installFn(workCtx, paths, pkg)
	if instErr != nil {
		if ctx.Err() != nil {
			return false, true
		}
		if errors.Is(instErr, install.ErrRulesPackageAlreadyCurrent) || errors.Is(instErr, install.ErrRulesPackageOlder) {
			if refreshed, err := u.activeFn(paths); err == nil {
				u.handleAlreadyCurrentOrNewer(ctx, log, c, clientID, hostName, workerID, running, refreshed, offerPkg, offerVer, offerRev, remaining)
			}
			return false, true
		}
		code := classifyInstallError(instErr, workCtx)
		u.recordAndReportFailure(ctx, log, c, clientID, hostName, workerID, running, active, offerPkg, code, instErr.Error(), remaining)
		return false, true
	}

	u.clearFailure(failKey)
	postChanged := mergeSortedUnique(recovered, res.Added, res.Updated, res.Removed)
	postTargets, postScan := u.snapshotNotifyTargets(postChanged)
	scanOK := preScan == notifyScanSucceeded || postScan == notifyScanSucceeded
	if err := u.finalizeInstallState(pkg.SHA256, postChanged, postTargets, scanOK); err != nil {
		log.Warn("rules-update.json could not be updated after install", "error", err)
	}
	log.Info("rules package installed", "package", offerPkg.Name, "version", pkg.Manifest.DisplayVersion(), "changed", len(postChanged))
	return true, false
}

func classifyInstallError(err error, workCtx context.Context) string {
	switch {
	case errors.Is(err, install.ErrRulesPackageNotApplicable),
		errors.Is(err, install.ErrRulesPackageMissingFiles),
		errors.Is(err, rulespack.ErrInvalidPackage),
		errors.Is(err, rulespack.ErrOversized):
		return api.RulesCodePackageInvalid
	case errors.Is(err, install.ErrRulesBusy) && workCtx.Err() != nil:
		return api.RulesCodeDownloadFailed
	default:
		return api.RulesCodeWriteFailed
	}
}

func (u *rulesUpdater) handleAlreadyCurrentOrNewer(
	ctx context.Context,
	log *slog.Logger,
	c *client.Client,
	clientID, hostName, workerID, running string,
	active install.RulesSource,
	offerPkg *api.RulesPackageSummary,
	offerVer string,
	offerRev int,
	remaining func() time.Duration,
) bool {
	if active.Kind != install.RulesSourcePackage || active.Version == nil {
		return false
	}
	if rulespack.CompareVersions(offerVer, offerRev, active.Version.RulesVersion, active.Version.Revision) > 0 {
		return false
	}
	if u.reconcileActiveRecord(active) {
		u.reportUnconfirmedInstalled(ctx, log, c, clientID, hostName, workerID, running, active, remaining)
		return true
	}
	u.reportOnce(ctx, log, c, api.HostRulesReport{
		ClientID:      clientID,
		Name:          hostName,
		WorkerID:      workerID,
		KanderVersion: running,
		Package:       offerPkg.Name,
		Result:        api.RulesResultCurrent,
		Installed:     activeInstalledVersion(active),
	}, offerPkg.SHA256, remaining)
	return true
}

func (u *rulesUpdater) reportUnconfirmedInstalled(
	ctx context.Context,
	log *slog.Logger,
	c *client.Client,
	clientID, hostName, workerID, running string,
	active install.RulesSource,
	remaining func() time.Duration,
) bool {
	if !u.reconcileActiveRecord(active) {
		return false
	}
	serverURL := c.ServerURL()
	u.mu.Lock()
	rec := u.state.Installed
	if !rec.matchesActive(active) || slices.Contains(rec.AckedServers, serverURL) {
		u.mu.Unlock()
		return false
	}
	pkgName := rec.Package
	if pkgName == "" {
		pkgName, _ = rulespack.AssetName(rec.RulesVersion, rec.Revision)
	}
	pkgSHA := rec.PackageSHA256
	installed := &api.RulesInstalledVersion{
		RulesVersion: rec.RulesVersion,
		Revision:     rec.Revision,
	}
	changed := slices.Clone(rec.ChangedFiles)
	u.mu.Unlock()

	rem := remaining()
	if rem <= 0 {
		return true
	}
	repCtx, cancel := context.WithTimeout(ctx, rem)
	_, err := c.ReportHostRules(repCtx, api.HostRulesReport{
		ClientID:      clientID,
		Name:          hostName,
		WorkerID:      workerID,
		KanderVersion: running,
		Package:       pkgName,
		Result:        api.RulesResultInstalled,
		Installed:     installed,
		ChangedFiles:  changed,
	})
	cancel()
	if err != nil {
		if ctx.Err() == nil && !isRouteNotFound(err) {
			log.Warn("reporting installed rules package failed; will retry", "package", pkgName, "error", err)
		}
		return true
	}
	u.mu.Lock()
	if u.state.Installed != nil && u.state.Installed.PackageSHA256 == pkgSHA && !slices.Contains(u.state.Installed.AckedServers, serverURL) {
		u.state.Installed.AckedServers = append(u.state.Installed.AckedServers, serverURL)
		slices.Sort(u.state.Installed.AckedServers)
		if err := u.persistStateLocked(); err != nil {
			log.Warn("rules-update.json could not persist server acknowledgement", "error", err)
		}
	}
	u.mu.Unlock()
	return true
}

func (u *rulesUpdater) reportOnce(
	ctx context.Context,
	log *slog.Logger,
	c *client.Client,
	report api.HostRulesReport,
	offerSHA string,
	remaining func() time.Duration,
) {
	sig := reportSignature(report, offerSHA)
	serverURL := c.ServerURL()
	u.mu.Lock()
	alreadyAcked := u.serverAcks[serverURL] == sig
	u.mu.Unlock()
	if alreadyAcked {
		return
	}
	rem := remaining()
	if rem <= 0 {
		return
	}
	repCtx, cancel := context.WithTimeout(ctx, rem)
	_, err := c.ReportHostRules(repCtx, report)
	cancel()
	if err != nil {
		if ctx.Err() == nil && !isRouteNotFound(err) {
			log.Warn("reporting rules update status failed; will retry", "result", report.Result, "code", report.Code, "error", err)
		}
		return
	}
	u.mu.Lock()
	u.serverAcks[serverURL] = sig
	u.mu.Unlock()
}

func reportSignature(r api.HostRulesReport, offerSHA string) string {
	var inst string
	if r.Installed != nil {
		inst = rulespack.DisplayVersion(r.Installed.RulesVersion, r.Installed.Revision)
	}
	return strings.Join([]string{r.Result, r.Code, r.Package, offerSHA, r.KanderVersion, inst}, "|")
}

func (u *rulesUpdater) checkBackoff(key rulesFailureKey) (rulesFailureEntry, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	entry, ok := u.failures[key]
	if !ok {
		return rulesFailureEntry{}, false
	}
	if entry.permanent || u.now().Before(entry.nextRetry) {
		return entry, true
	}
	return rulesFailureEntry{}, false
}

func (u *rulesUpdater) clearFailure(key rulesFailureKey) {
	u.mu.Lock()
	delete(u.failures, key)
	u.mu.Unlock()
}

func (u *rulesUpdater) reportBlockedFailure(
	ctx context.Context,
	log *slog.Logger,
	c *client.Client,
	clientID, hostName, workerID, running string,
	active install.RulesSource,
	offerPkg *api.RulesPackageSummary,
	entry rulesFailureEntry,
	remaining func() time.Duration,
) {
	u.reportOnce(ctx, log, c, api.HostRulesReport{
		ClientID:      clientID,
		Name:          hostName,
		WorkerID:      workerID,
		KanderVersion: running,
		Package:       offerPkg.Name,
		Result:        api.RulesResultFailed,
		Code:          entry.code,
		Message:       sanitizeReportMessage(entry.message),
		Installed:     activeInstalledVersion(active),
	}, offerPkg.SHA256, remaining)
}

func (u *rulesUpdater) recordAndReportFailure(
	ctx context.Context,
	log *slog.Logger,
	c *client.Client,
	clientID, hostName, workerID, running string,
	active install.RulesSource,
	offerPkg *api.RulesPackageSummary,
	code, message string,
	remaining func() time.Duration,
) {
	key := rulesFailureKey{packageName: offerPkg.Name, sha256: offerPkg.SHA256, runningVersion: running}
	now := u.now()
	u.mu.Lock()
	prev := u.failures[key]
	entry := rulesFailureEntry{code: code, message: message}
	if code == api.RulesCodePackageInvalid {
		entry.permanent = true
	} else {
		backoff := u.retryMin
		if prev.backoff > 0 && !prev.permanent {
			backoff = min(2*prev.backoff, u.retryMax)
		}
		entry.backoff = backoff
		entry.nextRetry = now.Add(backoff)
	}
	u.failures[key] = entry
	u.mu.Unlock()

	log.Warn("rules package update failed", "package", offerPkg.Name, "code", code, "error", message)
	u.reportOnce(ctx, log, c, api.HostRulesReport{
		ClientID:      clientID,
		Name:          hostName,
		WorkerID:      workerID,
		KanderVersion: running,
		Package:       safeOfferPackageName(offerPkg),
		Result:        api.RulesResultFailed,
		Code:          code,
		Message:       sanitizeReportMessage(message),
		Installed:     activeInstalledVersion(active),
	}, offerPkg.SHA256, remaining)
}

func (r *rulesInstalledRecord) matchesPackage(pkg *rulespack.Package) bool {
	return r != nil && r.PackageSHA256 == pkg.SHA256 &&
		r.RulesVersion == pkg.Manifest.RulesVersion && r.Revision == pkg.Manifest.Revision
}

func (u *rulesUpdater) recoveredChanges(paths config.InstallPaths, pkg *rulespack.Package, preChanged []string) []string {
	u.mu.Lock()
	if u.state.Staging == nil {
		u.mu.Unlock()
		return nil
	}
	staged := *u.state.Staging
	u.mu.Unlock()
	if staged.matchesPackage(pkg) {
		return slices.Clone(staged.ChangedFiles)
	}
	var recovered []string
	for name, hash := range staged.StagedHashes {
		if hash != pkg.Manifest.Files[name] {
			continue
		}
		if _, pending := slices.BinarySearch(preChanged, name); pending {
			continue
		}
		if hash == "" {
			if rulespack.ValidateRuleName(name) != nil {
				continue
			}
			path := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
			if exists, err := fs.RegularFileExists(paths.RulesDir, path); err != nil || exists {
				continue
			}
		}
		recovered = append(recovered, name)
	}
	return recovered
}

func (u *rulesUpdater) stageInstallState(pkgName string, pkg *rulespack.Package, preChanged []string, targets []rulesNotifyTarget, scanStatus notifyScanStatus) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	preRelevant := notifyRelevantFiles(preChanged)
	if u.state.Staging.matchesPackage(pkg) {
		u.state.Staging.ChangedFiles = slices.Clone(preChanged)
		u.state.Staging.PendingNotifications = mergeNotifyTargets(u.state.Staging.PendingNotifications, targets, u.state.Staging.Notified)
		switch scanStatus {
		case notifyScanSucceeded:
			u.state.Staging.NotifyNeedsScan = false
			u.state.Staging.PendingScanFiles = nil
		case notifyScanFailed:
			u.state.Staging.NotifyNeedsScan = true
			u.state.Staging.PendingScanFiles = mergeSortedUnique(u.state.Staging.PendingScanFiles, preRelevant)
		}
		if len(u.state.Staging.PendingNotifications) > 0 || u.state.Staging.NotifyNeedsScan {
			u.state.Staging.NotifyCompleted = false
		}
	} else {
		scanFailed := scanStatus == notifyScanFailed
		var pendingScanFiles []string
		if scanFailed {
			pendingScanFiles = slices.Clone(preRelevant)
		}
		u.state.Staging = &rulesInstalledRecord{
			Package:              pkgName,
			RulesVersion:         pkg.Manifest.RulesVersion,
			Revision:             pkg.Manifest.Revision,
			PackageSHA256:        pkg.SHA256,
			ChangedFiles:         slices.Clone(preChanged),
			PendingNotifications: targets,
			NotifyNeedsScan:      scanFailed,
			PendingScanFiles:     pendingScanFiles,
			NotifyCompleted:      !scanFailed && len(targets) == 0 && len(preRelevant) == 0,
		}
	}
	hashes := make(map[string]string, len(preChanged))
	for _, name := range preChanged {
		hashes[name] = pkg.Manifest.Files[name]
	}
	u.state.Staging.StagedHashes = hashes
	return u.persistStateLocked()
}

func (u *rulesUpdater) finalizeInstallState(pkgSHA string, changed []string, postTargets []rulesNotifyTarget, scanOK bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.state.Staging == nil || u.state.Staging.PackageSHA256 != pkgSHA {
		return nil
	}
	rec := *u.state.Staging
	rec.StagedHashes = nil
	rec.ChangedFiles = slices.Clone(changed)
	relevant := notifyRelevantFiles(rec.ChangedFiles)
	nextScanned := false
	if len(relevant) == 0 {
		rec.PendingNotifications = nil
		rec.NotifyNeedsScan = false
		rec.PendingScanFiles = nil
	} else {
		rec.PendingNotifications = mergeNotifyTargets(
			withNotifyFiles(rec.PendingNotifications, relevant),
			withNotifyFiles(postTargets, relevant),
			rec.Notified,
		)
		if scanOK {
			rec.NotifyNeedsScan = false
			rec.PendingScanFiles = nil
			nextScanned = true
		} else {
			rec.NotifyNeedsScan = true
			rec.PendingScanFiles = slices.Clone(relevant)
		}
	}
	carryOverPendingNotifications(u.state.Installed, &rec, nextScanned)
	rec.NotifyCompleted = len(rec.PendingNotifications) == 0 && !rec.NotifyNeedsScan
	u.state.Installed = &rec
	u.state.Staging = nil
	return u.persistStateLocked()
}

func computeChangedFiles(paths config.InstallPaths, pkg *rulespack.Package) []string {
	changed := map[string]struct{}{}
	for name, wantHash := range pkg.Manifest.Files {
		full := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
		data, err := os.ReadFile(full)
		if err != nil || rulespack.SHA256Hex(data) != wantHash {
			changed[name] = struct{}{}
		}
	}
	knownHashes := map[string]map[string]struct{}{}
	addKnown := func(name, h string) {
		if name == "" || h == "" {
			return
		}
		if _, inPkg := pkg.Manifest.Files[name]; inPkg {
			return
		}
		if knownHashes[name] == nil {
			knownHashes[name] = map[string]struct{}{}
		}
		knownHashes[name][h] = struct{}{}
	}
	for name, h := range install.ReadVersionFileHashes(paths) {
		addKnown(name, h)
	}
	if stateBytes, ok, err := fs.ReadRegularFileIfExists(paths.RulesDir, install.RulesStatePath(paths)); err == nil && ok {
		var raw struct {
			Files   map[string]string `json:"files"`
			Pending map[string]string `json:"pending"`
		}
		if json.Unmarshal(stateBytes, &raw) == nil {
			for name, h := range raw.Files {
				addKnown(name, h)
			}
			for name, h := range raw.Pending {
				addKnown(name, h)
			}
		}
	}
	for _, name := range rules.Names() {
		if h, err := rules.Hash(name); err == nil {
			addKnown(name, h)
		}
	}
	for name, hashes := range knownHashes {
		full := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() || fs.IsReparsePoint(full) {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if _, owned := hashes[rulespack.SHA256Hex(data)]; owned {
			changed[name] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(changed))
}

func mergeSortedUnique(lists ...[]string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, list := range lists {
		for _, item := range list {
			if item == "" {
				continue
			}
			if _, ok := seen[item]; ok {
				continue
			}
			seen[item] = struct{}{}
			out = append(out, item)
		}
	}
	slices.Sort(out)
	return out
}

func safeOfferPackageName(pkg *api.RulesPackageSummary) string {
	if pkg == nil {
		return ""
	}
	if _, _, ok := rulespack.ParseAssetName(pkg.Name); !ok {
		return ""
	}
	return pkg.Name
}

func offerPackageSHA(pkg *api.RulesPackageSummary) string {
	if pkg == nil {
		return ""
	}
	return pkg.SHA256
}

func activeInstalledVersion(active install.RulesSource) *api.RulesInstalledVersion {
	if active.Kind != install.RulesSourcePackage || active.Version == nil {
		return nil
	}
	return &api.RulesInstalledVersion{
		RulesVersion: active.Version.RulesVersion,
		Revision:     active.Version.Revision,
	}
}

func sanitizeReportMessage(msg string) string {
	msg = strings.ReplaceAll(msg, "\x00", "")
	msg = strings.TrimSpace(msg)
	if !utf8.ValidString(msg) {
		msg = strings.ToValidUTF8(msg, "")
	}
	if len(msg) <= maxRulesReportMessage {
		return msg
	}
	cut := maxRulesReportMessage
	for cut > 0 && !utf8.RuneStart(msg[cut]) {
		cut--
	}
	return msg[:cut]
}
