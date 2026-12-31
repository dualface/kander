package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/rulesource"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	rulesPackagesDirName      = "rules-packages"
	rulesUpdatesStateFile     = "rules-updates.json"
	rulesUpdatesStateSchema   = 1
	defaultRulesCheckInterval = time.Hour
	maxCachedRulesPackages    = 32
	maxHostRulesMessageBytes  = 4096
	maxHostRulesChangedFiles  = 10000
	maxChangedFileNameBytes   = 512
)

type pendingRulesEvent struct {
	ClientID     string   `json:"client_id"`
	HostName     string   `json:"host_name"`
	Package      string   `json:"package"`
	RulesVersion string   `json:"rules_version"`
	Revision     int      `json:"revision"`
	ChangedFiles []string `json:"changed_files,omitempty"`
}

type rulesUpdatesState struct {
	Schema        int                            `json:"schema"`
	ETag          string                         `json:"etag,omitempty"`
	Assets        []rulesource.Asset             `json:"assets,omitempty"`
	LastCheck     time.Time                      `json:"last_check,omitzero"`
	LastError     string                         `json:"last_error,omitempty"`
	Hosts         map[string]api.HostRulesRecord `json:"hosts,omitempty"`
	EmittedEvents map[string][]string            `json:"emitted_events,omitempty"`
	PendingEvents map[string]pendingRulesEvent   `json:"pending_events,omitempty"`
}

type rulesUpdateBook struct {
	mu      sync.Mutex
	checkMu sync.Mutex
	state   rulesUpdatesState
	cached  map[string]api.RulesPackageSummary
}

func newEmptyRulesUpdatesState() rulesUpdatesState {
	return rulesUpdatesState{
		Schema:        rulesUpdatesStateSchema,
		Hosts:         map[string]api.HostRulesRecord{},
		EmittedEvents: map[string][]string{},
		PendingEvents: map[string]pendingRulesEvent{},
	}
}

func pendingRulesEventKey(clientID, pkgName string) string {
	return clientID + "/" + pkgName
}

func (s *Server) rulesPackagesDir() string {
	return filepath.Join(s.data, rulesPackagesDirName)
}

func (s *Server) rulesAutoUpdateEnabled() bool {
	if !s.rulesUpdatesEnabled {
		return false
	}
	if s.rulesAutoUpdateConfig != nil {
		return s.rulesAutoUpdateConfig()
	}
	return config.RulesAutoUpdateEnabled()
}

func (s *Server) loadRulesUpdates() {
	state := newEmptyRulesUpdatesState()
	data, ok, err := fs.ReadRegularFileIfExists(s.data, filepath.Join(s.data, rulesUpdatesStateFile))
	if err != nil {
		s.log.Warn("read rules updates state", "error", err)
	} else if ok {
		var loaded rulesUpdatesState
		if unmarshalErr := json.Unmarshal(data, &loaded); unmarshalErr != nil || loaded.Schema != rulesUpdatesStateSchema {
			s.log.Warn("ignoring invalid rules updates state", "error", unmarshalErr)
		} else {
			state = normalizeLoadedRulesState(loaded)
		}
	}

	cached := map[string]api.RulesPackageSummary{}
	assetByName := make(map[string]rulesource.Asset, len(state.Assets))
	for _, a := range state.Assets {
		if _, _, valid := rulespack.ParseAssetName(a.Name); valid && rulespack.IsValidSHA256(a.SHA256) {
			assetByName[a.Name] = a
		}
	}

	packagesDir := s.rulesPackagesDir()
	if exists, statErr := fs.DirectoryExists(s.data, packagesDir); statErr == nil && exists {
		entries, listErr := fs.ListDirectory(s.data, packagesDir)
		if listErr != nil {
			s.log.Warn("list cached rules packages", "error", listErr)
		} else {
			for _, ent := range entries {
				if ent.Kind != fs.KindFile {
					continue
				}
				fullPath := filepath.Join(packagesDir, ent.Name)
				if _, _, validName := rulespack.ParseAssetName(ent.Name); !validName {
					_, _ = fs.RemoveRegularFileIfExists(packagesDir, fullPath)
					continue
				}
				asset, listed := assetByName[ent.Name]
				if !listed {
					continue
				}
				raw, found, readErr := fs.ReadRegularFileIfExists(packagesDir, fullPath)
				if readErr != nil || !found {
					continue
				}
				pkg, parseErr := validateRulesPackageBytes(raw, asset)
				if parseErr != nil {
					s.log.Warn("discarding invalid cached rules package", "package", ent.Name, "error", parseErr)
					_, _ = fs.RemoveRegularFileIfExists(packagesDir, fullPath)
					continue
				}
				cached[ent.Name] = rulesPackageSummaryFrom(ent.Name, int64(len(raw)), pkg)
			}
		}
	}

	s.rules.mu.Lock()
	s.rules.state = state
	s.rules.cached = cached
	s.rules.mu.Unlock()
}

func normalizeLoadedRulesState(loaded rulesUpdatesState) rulesUpdatesState {
	state := newEmptyRulesUpdatesState()
	state.ETag = loaded.ETag
	state.LastCheck = loaded.LastCheck.UTC()
	state.LastError = loaded.LastError
	for _, a := range loaded.Assets {
		rulesVer, rev, ok := rulespack.ParseAssetName(a.Name)
		if !ok {
			continue
		}
		a.RulesVersion = rulesVer
		a.Revision = rev
		if a.SHA256 != "" && !rulespack.IsValidSHA256(a.SHA256) {
			a.SHA256 = ""
		}
		state.Assets = append(state.Assets, a)
	}
	for clientID, rec := range loaded.Hosts {
		if !api.ValidIdentity(clientID) || !api.ValidRulesResult(rec.Result) {
			continue
		}
		rec.ClientID = clientID
		state.Hosts[clientID] = rec
	}
	for clientID, pkgs := range loaded.EmittedEvents {
		if !api.ValidIdentity(clientID) {
			continue
		}
		clean := make([]string, 0, len(pkgs))
		for _, pkg := range pkgs {
			if _, _, ok := rulespack.ParseAssetName(pkg); ok {
				clean = append(clean, pkg)
			}
		}
		if len(clean) > 0 {
			state.EmittedEvents[clientID] = sortedUnique(clean)
		}
	}
	for key, pending := range loaded.PendingEvents {
		if !api.ValidIdentity(pending.ClientID) {
			continue
		}
		if _, _, ok := rulespack.ParseAssetName(pending.Package); !ok {
			continue
		}
		if pendingRulesEventKey(pending.ClientID, pending.Package) != key {
			key = pendingRulesEventKey(pending.ClientID, pending.Package)
		}
		state.PendingEvents[key] = pending
	}
	return state
}

func (s *Server) writeRulesUpdatesStateLocked() error {
	s.rules.state.Schema = rulesUpdatesStateSchema
	return writeJSON(s.data, rulesUpdatesStateFile, s.rules.state)
}

func validateRulesPackageBytes(raw []byte, asset rulesource.Asset) (*rulespack.Package, error) {
	if !rulespack.IsValidSHA256(asset.SHA256) {
		return nil, fmt.Errorf("rules package %s lacks a valid sha256 digest", asset.Name)
	}
	pkg, err := rulespack.Parse(raw, asset.SHA256)
	if err != nil {
		return nil, err
	}
	if pkg.Manifest.RulesVersion != asset.RulesVersion || pkg.Manifest.Revision != asset.Revision {
		return nil, fmt.Errorf("manifest version %s-r%d does not match asset %s", pkg.Manifest.RulesVersion, pkg.Manifest.Revision, asset.Name)
	}
	return pkg, nil
}

func rulesPackageSummaryFrom(name string, size int64, pkg *rulespack.Package) api.RulesPackageSummary {
	return api.RulesPackageSummary{
		Name:             name,
		RulesVersion:     pkg.Manifest.RulesVersion,
		Revision:         pkg.Manifest.Revision,
		MinKanderVersion: pkg.Manifest.MinKanderVersion,
		Size:             size,
		SHA256:           pkg.SHA256,
		Changelog:        pkg.Manifest.Changelog,
	}
}

func isPrereleaseVersion(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if rulespack.IsDevVersion(trimmed) {
		return false
	}
	trimmed = strings.TrimPrefix(strings.TrimPrefix(trimmed, "v"), "V")
	base, _, _ := strings.Cut(trimmed, "+")
	return strings.Contains(base, "-")
}

func SelectRulesOffer(enabled bool, packages []api.RulesPackageSummary, runningVersion string) api.RulesOffer {
	if !enabled {
		return api.RulesOffer{Enabled: false, Status: api.RulesOfferNone}
	}
	running := strings.TrimSpace(runningVersion)
	if rulespack.IsDevVersion(running) {
		return api.RulesOffer{Enabled: true, Status: api.RulesOfferNone}
	}
	var (
		bestApplicable api.RulesPackageSummary
		hasApplicable  bool
		bestTooOld     api.RulesPackageSummary
		hasTooOld      bool
	)
	runningIsStable := !isPrereleaseVersion(running)
	for _, pkg := range packages {
		if pkg.Revision < 1 || rulespack.ValidateReleaseVersion(pkg.RulesVersion) != nil || rulespack.ValidateReleaseVersion(pkg.MinKanderVersion) != nil {
			continue
		}
		if rulespack.Applicable(running, pkg.RulesVersion, pkg.Revision, pkg.MinKanderVersion) {
			if !hasApplicable || rulespack.CompareVersions(pkg.RulesVersion, pkg.Revision, bestApplicable.RulesVersion, bestApplicable.Revision) > 0 {
				bestApplicable = pkg
				hasApplicable = true
			}
			continue
		}
		if runningIsStable && (isPrereleaseVersion(pkg.RulesVersion) || isPrereleaseVersion(pkg.MinKanderVersion)) {
			continue
		}
		if version.Compare(pkg.MinKanderVersion, running) > 0 {
			if !hasTooOld || rulespack.CompareVersions(pkg.RulesVersion, pkg.Revision, bestTooOld.RulesVersion, bestTooOld.Revision) > 0 {
				bestTooOld = pkg
				hasTooOld = true
			}
		}
	}
	if hasApplicable {
		return api.RulesOffer{Enabled: true, Status: api.RulesOfferAvailable, Package: &bestApplicable}
	}
	if hasTooOld {
		return api.RulesOffer{Enabled: true, Status: api.RulesOfferKanderTooOld, Package: &bestTooOld}
	}
	return api.RulesOffer{Enabled: true, Status: api.RulesOfferNone}
}

func minKanderVersionForRules(serverVersion string, hosts map[string]hostRecord) string {
	minVer := ""
	consider := func(raw string) {
		v := strings.TrimSpace(raw)
		if rulespack.IsDevVersion(v) {
			return
		}
		v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
		if minVer == "" || version.Compare(v, minVer) < 0 {
			minVer = v
		}
	}
	consider(serverVersion)
	for _, h := range hosts {
		consider(h.Version)
	}
	return minVer
}

func selectRulesAssetsToCache(assets []rulesource.Asset, minVersion string) []rulesource.Asset {
	byVersion := map[string]rulesource.Asset{}
	for _, a := range assets {
		if minVersion != "" && version.Compare(a.RulesVersion, minVersion) < 0 {
			continue
		}
		cur, exists := byVersion[a.RulesVersion]
		if !exists || a.Revision > cur.Revision || (a.Revision == cur.Revision && cur.SHA256 == "" && a.SHA256 != "") {
			byVersion[a.RulesVersion] = a
		}
	}
	selected := make([]rulesource.Asset, 0, len(byVersion))
	for _, a := range byVersion {
		selected = append(selected, a)
	}
	slices.SortFunc(selected, func(a, b rulesource.Asset) int {
		if c := version.Compare(b.RulesVersion, a.RulesVersion); c != 0 {
			return c
		}
		return cmp.Compare(b.Revision, a.Revision)
	})
	if len(selected) > maxCachedRulesPackages {
		selected = selected[:maxCachedRulesPackages]
	}
	return selected
}

func (s *Server) minKanderVersionForRules() string {
	s.hosts.mu.Lock()
	minVer := minKanderVersionForRules(s.version, s.hosts.hosts)
	s.hosts.mu.Unlock()
	return minVer
}

func (s *Server) waitRulesTimer(d time.Duration) (<-chan time.Time, func()) {
	if s.rulesAfter != nil {
		return s.rulesAfter(d)
	}
	timer := time.NewTimer(d)
	return timer.C, func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
}

func (s *Server) runRulesUpdates() {
	s.checkRulesUpdatesOnce(s.shutdown)
	for {
		ch, stop := s.waitRulesTimer(s.rulesCheckInterval)
		select {
		case <-s.shutdown.Done():
			stop()
			return
		case <-ch:
			stop()
			s.checkRulesUpdatesOnce(s.shutdown)
		}
	}
}

func (s *Server) fetchRulesReleases(ctx context.Context, etag string) (rulesource.ReleaseListResult, error) {
	if s.rulesListReleases != nil {
		return s.rulesListReleases(ctx, etag)
	}
	client := &rulesource.Client{UserAgent: "kander/" + cmp.Or(s.version, version.String())}
	return client.FetchReleases(ctx, etag)
}

func (s *Server) downloadRulesAsset(ctx context.Context, asset rulesource.Asset) ([]byte, error) {
	if s.rulesDownloadAsset != nil {
		return s.rulesDownloadAsset(ctx, asset)
	}
	client := &rulesource.Client{UserAgent: "kander/" + cmp.Or(s.version, version.String())}
	return client.DownloadAsset(ctx, asset)
}

func (s *Server) checkRulesUpdatesOnce(ctx context.Context) {
	if ctx.Err() != nil || !s.rulesAutoUpdateEnabled() {
		return
	}
	s.rules.checkMu.Lock()
	defer s.rules.checkMu.Unlock()
	if s.rulesCheckDone != nil {
		defer s.rulesCheckDone()
	}
	if ctx.Err() != nil || !s.rulesAutoUpdateEnabled() {
		return
	}

	s.rules.mu.Lock()
	etag := s.rules.state.ETag
	prevAssets := slices.Clone(s.rules.state.Assets)
	s.rules.mu.Unlock()

	res, err := s.fetchRulesReleases(ctx, etag)
	if err != nil {
		if ctx.Err() != nil || s.closing.Load() {
			return
		}
		s.log.Warn("rules package check failed", "error", err)
		s.rules.mu.Lock()
		s.rules.state.LastCheck = s.now()
		s.rules.state.LastError = err.Error()
		if writeErr := s.writeRulesUpdatesStateLocked(); writeErr != nil {
			s.log.Error("write rules updates state", "error", writeErr)
		}
		s.rules.mu.Unlock()
		return
	}

	assets := res.Assets
	newETag := res.ETag
	if res.NotModified {
		assets = prevAssets
		newETag = cmp.Or(res.ETag, etag)
	}

	minVer := s.minKanderVersionForRules()
	selected := selectRulesAssetsToCache(assets, minVer)
	packagesDir := s.rulesPackagesDir()
	if len(selected) > 0 {
		if dirErr := ensureDir(s.data, rulesPackagesDirName); dirErr != nil {
			s.log.Error("create rules packages directory", "error", dirErr)
			s.rules.mu.Lock()
			s.rules.state.LastCheck = s.now()
			s.rules.state.LastError = dirErr.Error()
			_ = s.writeRulesUpdatesStateLocked()
			s.rules.mu.Unlock()
			return
		}
	}

	var checkErrs []string
	failedVersions := map[string]bool{}
	wantedNames := map[string]bool{}

	for _, asset := range selected {
		if ctx.Err() != nil || s.closing.Load() {
			return
		}
		if !rulespack.IsValidSHA256(asset.SHA256) {
			checkErrs = append(checkErrs, fmt.Sprintf("rules package %s lacks a valid sha256 digest", asset.Name))
			failedVersions[asset.RulesVersion] = true
			continue
		}
		s.rules.mu.Lock()
		existing, alreadyCached := s.rules.cached[asset.Name]
		s.rules.mu.Unlock()
		if alreadyCached && existing.SHA256 == asset.SHA256 {
			wantedNames[asset.Name] = true
			continue
		}
		raw, dlErr := s.downloadRulesAsset(ctx, asset)
		if dlErr != nil {
			if ctx.Err() != nil || s.closing.Load() {
				return
			}
			checkErrs = append(checkErrs, dlErr.Error())
			failedVersions[asset.RulesVersion] = true
			continue
		}
		pkg, valErr := validateRulesPackageBytes(raw, asset)
		if valErr != nil {
			checkErrs = append(checkErrs, fmt.Sprintf("rules package %s: %v", asset.Name, valErr))
			failedVersions[asset.RulesVersion] = true
			continue
		}
		if s.rulesWriteFault != nil {
			if faultErr := s.rulesWriteFault(asset.Name, raw); faultErr != nil {
				if ctx.Err() != nil || s.closing.Load() {
					return
				}
				checkErrs = append(checkErrs, faultErr.Error())
				failedVersions[asset.RulesVersion] = true
				continue
			}
		}
		if writeErr := fs.WriteBytesAtomic(packagesDir, filepath.Join(packagesDir, asset.Name), raw, true); writeErr != nil {
			checkErrs = append(checkErrs, fmt.Sprintf("cache rules package %s: %v", asset.Name, writeErr))
			failedVersions[asset.RulesVersion] = true
			continue
		}
		summary := rulesPackageSummaryFrom(asset.Name, int64(len(raw)), pkg)
		s.rules.mu.Lock()
		if s.rules.cached == nil {
			s.rules.cached = map[string]api.RulesPackageSummary{}
		}
		s.rules.cached[asset.Name] = summary
		s.rules.mu.Unlock()
		wantedNames[asset.Name] = true
	}

	if ctx.Err() != nil || s.closing.Load() {
		return
	}

	var toRemove []string
	keptNames := map[string]bool{}
	s.rules.mu.Lock()
	for name, summary := range s.rules.cached {
		if wantedNames[name] || failedVersions[summary.RulesVersion] {
			keptNames[name] = true
			continue
		}
		delete(s.rules.cached, name)
		toRemove = append(toRemove, name)
	}
	s.rules.state.ETag = newETag
	s.rules.state.Assets = assets
	s.rules.state.LastCheck = s.now()
	s.rules.state.LastError = strings.Join(checkErrs, "; ")
	if writeErr := s.writeRulesUpdatesStateLocked(); writeErr != nil {
		s.log.Error("write rules updates state", "error", writeErr)
	}
	s.rules.mu.Unlock()

	for _, name := range toRemove {
		_, _ = fs.RemoveRegularFileIfExists(packagesDir, filepath.Join(packagesDir, name))
	}
	if exists, statErr := fs.DirectoryExists(s.data, packagesDir); statErr == nil && exists {
		if entries, listErr := fs.ListDirectory(s.data, packagesDir); listErr == nil {
			for _, ent := range entries {
				if ent.Kind == fs.KindFile && !keptNames[ent.Name] {
					_, _ = fs.RemoveRegularFileIfExists(packagesDir, filepath.Join(packagesDir, ent.Name))
				}
			}
		}
	}
}
