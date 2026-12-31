package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/rulesource"
	"github.com/dualface/kander/v2/internal/version"
)

type InstallMethod string

const (
	InstallMethodDirect   InstallMethod = "direct"
	InstallMethodHomebrew InstallMethod = "homebrew"
	InstallMethodWinget   InstallMethod = "winget"
	InstallMethodStore    InstallMethod = "store"
)

type UpgradeNote struct {
	Key  string
	Args []any
}

type UpgradeReminder struct {
	Current          string
	Target           string
	TargetPrerelease bool
	Method           InstallMethod
	Formula          string
	Command          string
	Notes            []UpgradeNote
}

type versionKind int

const (
	versionKindNone versionKind = iota
	versionKindStable
	versionKindPrerelease
)

const (
	defaultUpgradeReleaseListURL = rulesource.DefaultReleaseListURL
	maxUpgradeReleaseList        = rulesource.MaxReleaseListBytes
	upgradeCheckTimeout          = 5 * time.Second
	upgradeCheckCacheFile        = "upgrade-check.json"
	upgradeCheckCacheSchema      = 1
	upgradeCheckTTL              = 24 * time.Hour
)

var (
	stableVersionRE     = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	prereleaseVersionRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-(alpha|beta|rc)\.(0|[1-9][0-9]*)$`)
)

var (
	upgradeReleaseListURL = defaultUpgradeReleaseListURL
	upgradeHTTPClient     = newUpgradeHTTPClient(upgradeCheckTimeout)
	upgradeHostAllowed    = isAllowedUpgradeHost
	upgradeClientHome     = config.ClientHome
	upgradeNow            = time.Now
	upgradeDetectMethod   = DetectInstallMethod
	upgradeGOOS           = func() string { return runtime.GOOS }
	upgradeGOARCH         = func() string { return runtime.GOARCH }
)

func newUpgradeHTTPClient(timeout time.Duration) *http.Client {
	return rulesource.NewHTTPClient(timeout, func(u *url.URL) bool {
		return upgradeHostAllowed(u)
	})
}

func isAllowedUpgradeHost(u *url.URL) bool {
	return rulesource.IsAllowedHost(u)
}

func classifyReleaseVersion(raw string) (string, versionKind) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || version.IsDev(trimmed) || !version.Valid(trimmed) {
		return "", versionKindNone
	}
	bare := strings.TrimPrefix(trimmed, "v")
	switch {
	case stableVersionRE.MatchString(bare):
		return bare, versionKindStable
	case prereleaseVersionRE.MatchString(bare):
		return bare, versionKindPrerelease
	default:
		return "", versionKindNone
	}
}

func SelectUpgradeTarget(current, latestStable, latestPrerelease string) (string, bool) {
	cur, curKind := classifyReleaseVersion(current)
	if curKind == versionKindNone {
		return "", false
	}
	stable, stableKind := classifyReleaseVersion(latestStable)
	pre, preKind := classifyReleaseVersion(latestPrerelease)
	if stableKind == versionKindStable && version.Compare(stable, cur) > 0 {
		return stable, false
	}
	if curKind == versionKindPrerelease && preKind == versionKindPrerelease && version.Compare(pre, cur) > 0 {
		return pre, true
	}
	return "", false
}

func SelectUpgradeTargetForInstall(method InstallMethod, formula, current, latestStable, latestPrerelease string) (string, bool) {
	if method != InstallMethodHomebrew {
		return SelectUpgradeTarget(current, latestStable, latestPrerelease)
	}
	cur, curKind := classifyReleaseVersion(current)
	if curKind == versionKindNone {
		return "", false
	}
	stable, stableKind := classifyReleaseVersion(latestStable)
	pre, preKind := classifyReleaseVersion(latestPrerelease)
	switch formula {
	case BrewFormulaStable:
		if stableKind == versionKindStable && version.Compare(stable, cur) > 0 {
			return stable, false
		}
		return "", false
	case BrewFormulaBeta:
		best := ""
		bestPrerelease := false
		if stableKind == versionKindStable && version.Compare(stable, cur) > 0 {
			best = stable
		}
		if preKind == versionKindPrerelease && version.Compare(pre, cur) > 0 {
			if best == "" || version.Compare(pre, best) > 0 {
				best = pre
				bestPrerelease = true
			}
		}
		return best, bestPrerelease
	default:
		return SelectUpgradeTarget(current, latestStable, latestPrerelease)
	}
}

type installation struct {
	method     InstallMethod
	path       string
	formula    string
	brewPrefix string
	packageID  string
}

func runningInstallation() (installation, error) {
	if Packaged() {
		return installation{method: InstallMethodStore}, nil
	}
	exe, err := lookupExecutable()
	if err != nil {
		return installation{}, err
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return installation{}, err
	}
	if prefix, formula, _, ok := cellarKander(resolved); ok {
		return installation{method: InstallMethodHomebrew, path: resolved, formula: formula, brewPrefix: prefix}, nil
	}
	if wg, ok := FindWingetKander(); ok && sameResolvedFile(resolved, wg.Exe) {
		return installation{method: InstallMethodWinget, path: resolved, packageID: wg.PackageID}, nil
	}
	return installation{method: InstallMethodDirect, path: resolved}, nil
}

func DetectInstallMethod() (InstallMethod, string) {
	source, err := runningInstallation()
	if err != nil {
		return InstallMethodDirect, ""
	}
	return source.method, source.formula
}

type upgradeReleaseEntry struct {
	TagName    *string `json:"tag_name"`
	Draft      *bool   `json:"draft"`
	Prerelease *bool   `json:"prerelease"`
}

func parseUpgradeReleases(body []byte) (latestStable, latestPrerelease string, err error) {
	var releases []*upgradeReleaseEntry
	if err := json.Unmarshal(body, &releases); err != nil {
		return "", "", fmt.Errorf("decode release list: %w", err)
	}
	if releases == nil {
		return "", "", errors.New("decode release list: not a JSON array")
	}
	for i, release := range releases {
		if release == nil || release.TagName == nil || *release.TagName == "" || release.Draft == nil || release.Prerelease == nil {
			return "", "", fmt.Errorf("decode release list: item %d lacks tag_name, draft, or prerelease", i)
		}
	}
	for _, release := range releases {
		if *release.Draft {
			continue
		}
		bare, hasV := strings.CutPrefix(*release.TagName, "v")
		if !hasV {
			continue
		}
		ver, kind := classifyReleaseVersion(bare)
		switch kind {
		case versionKindStable:
			if *release.Prerelease {
				continue
			}
			if latestStable == "" || version.Compare(ver, latestStable) > 0 {
				latestStable = ver
			}
		case versionKindPrerelease:
			if !*release.Prerelease {
				continue
			}
			if latestPrerelease == "" || version.Compare(ver, latestPrerelease) > 0 {
				latestPrerelease = ver
			}
		}
	}
	return latestStable, latestPrerelease, nil
}

type upgradeCheckCache struct {
	Schema           int       `json:"schema"`
	CheckedAt        time.Time `json:"checked_at,omitzero"`
	LatestStable     string    `json:"latest_stable,omitempty"`
	LatestPrerelease string    `json:"latest_prerelease,omitempty"`
}

func upgradeCachePath(home string) string {
	return filepath.Join(home, upgradeCheckCacheFile)
}

func readUpgradeCheckCache(home string) (upgradeCheckCache, bool) {
	if home == "" {
		return upgradeCheckCache{}, false
	}
	data, found, err := fs.ReadRegularFileIfExists(home, upgradeCachePath(home))
	if err != nil || !found {
		return upgradeCheckCache{}, false
	}
	var rec upgradeCheckCache
	if err := json.Unmarshal(data, &rec); err != nil {
		return upgradeCheckCache{}, false
	}
	if rec.Schema != upgradeCheckCacheSchema || rec.CheckedAt.IsZero() {
		return upgradeCheckCache{}, false
	}
	if rec.LatestStable != "" {
		if _, kind := classifyReleaseVersion(rec.LatestStable); kind != versionKindStable {
			return upgradeCheckCache{}, false
		}
	}
	if rec.LatestPrerelease != "" {
		if _, kind := classifyReleaseVersion(rec.LatestPrerelease); kind != versionKindPrerelease {
			return upgradeCheckCache{}, false
		}
	}
	return rec, true
}

func writeUpgradeCheckCache(home string, rec upgradeCheckCache) error {
	if home == "" {
		return errors.New("client home is empty")
	}
	if err := os.MkdirAll(filepath.Dir(home), 0o700); err != nil {
		return err
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(home), home, true); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return fs.WriteTextAtomic(home, upgradeCachePath(home), string(data)+"\n", true)
}

func upgradePolicyDisabled() bool {
	p := CurrentHostInstallPolicy()
	return p.IgnoreHomebrewKander || p.NoServer || p.NoWorkerService
}

func fetchUpgradeReleases(ctx context.Context) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, upgradeCheckTimeout)
	defer cancel()
	return fetchUpgradeFile(reqCtx, upgradeHTTPClient, upgradeReleaseListURL, maxUpgradeReleaseList)
}

func fetchUpgradeFile(ctx context.Context, client *http.Client, address string, limit int64) ([]byte, error) {
	accept := ""
	if address == upgradeReleaseListURL {
		accept = "application/vnd.github+json"
	}
	res, err := rulesource.Fetch(ctx, address, rulesource.FetchOptions{
		Client:      client,
		HostAllowed: upgradeHostAllowed,
		Accept:      accept,
		Limit:       limit,
	})
	if err != nil {
		if errors.Is(err, rulesource.ErrOversized) {
			return nil, errors.New(config.Text("upgrade.oversize"))
		}
		return nil, fmt.Errorf("request upgrade check: %w", err)
	}
	return res.Body, nil
}

func CheckUpgradeReminder(ctx context.Context) (*UpgradeReminder, error) {
	if upgradePolicyDisabled() {
		return nil, nil
	}
	current, curKind := classifyReleaseVersion(version.String())
	if curKind == versionKindNone {
		return nil, nil
	}
	method, formula := upgradeDetectMethod()
	if method == InstallMethodStore || method == InstallMethodWinget {
		return nil, nil
	}
	now := upgradeNow().UTC()
	home, homeErr := upgradeClientHome()
	if homeErr == nil {
		if cached, ok := readUpgradeCheckCache(home); ok {
			if age := now.Sub(cached.CheckedAt); age >= 0 && age < upgradeCheckTTL {
				return reminderFromCatalog(upgradeGOOS(), upgradeGOARCH(), method, formula, current, cached.LatestStable, cached.LatestPrerelease), nil
			}
		}
	}
	body, err := fetchUpgradeReleases(ctx)
	if err != nil {
		return nil, err
	}
	latestStable, latestPrerelease, err := parseUpgradeReleases(body)
	if err != nil {
		return nil, err
	}
	if homeErr == nil {
		_ = writeUpgradeCheckCache(home, upgradeCheckCache{
			Schema:           upgradeCheckCacheSchema,
			CheckedAt:        now,
			LatestStable:     latestStable,
			LatestPrerelease: latestPrerelease,
		})
	}
	return reminderFromCatalog(upgradeGOOS(), upgradeGOARCH(), method, formula, current, latestStable, latestPrerelease), nil
}

func reminderFromCatalog(goos, goarch string, method InstallMethod, formula, current, latestStable, latestPrerelease string) *UpgradeReminder {
	target, targetPrerelease := SelectUpgradeTargetForInstall(method, formula, current, latestStable, latestPrerelease)
	if target == "" {
		return nil
	}
	reminder, ok := BuildUpgradeReminder(goos, goarch, method, formula, current, target, targetPrerelease)
	if !ok {
		return nil
	}
	return reminder
}
