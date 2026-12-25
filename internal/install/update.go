package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/internal/config"
	"github.com/dualface/kander/internal/fs"
	"github.com/dualface/kander/internal/version"
)

type InstallMethod string

const (
	InstallMethodHomebrew InstallMethod = "homebrew"
	InstallMethodDirect   InstallMethod = "direct"
)

const (
	UpdateNoteExitFirst  = "update.note_exit_first"
	UpdateNoteDataKept   = "update.note_data_kept"
	UpdateNoteImportV2   = "update.note_import_v2"
	UpdateNotePreferBrew = "update.note_prefer_brew"
	UpdateNoteManualDoc  = "update.note_manual_doc"
)

const (
	brewTap             = "dualface/tap"
	brewFormula         = "dualface/tap/kander"
	defaultReleasesURL  = "https://api.github.com/repos/dualface/kander/releases?per_page=100"
	maxReleaseJSON      = 8 << 20
	updateCheckTimeout  = 5 * time.Second
	updateCacheTTL      = 24 * time.Hour
	updateCacheFileName = "update-check.json"
)

type UpdateInfo struct {
	Current       string
	Version       string
	InstallMethod InstallMethod
	ExecPath      string
	Command       string
	NoteKeys      []string
}

type updateCacheRecord struct {
	CheckedAt     time.Time `json:"checked_at"`
	LatestVersion string    `json:"latest_version"`
}

var (
	updateReleasesURL     = defaultReleasesURL
	updateAllowedHost     = allowedUpdateHost
	updateCheckHTTPClient = newUpdateHTTPClient(updateCheckTimeout)
	updateNow             = time.Now
	updateExecutable      = os.Executable
	updateCachePath       = defaultUpdateCachePath
)

func newUpdateHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !updateAllowedHost(req.URL) {
				return errors.New("update check redirected to an untrusted host")
			}
			return nil
		},
	}
}

func allowedUpdateHost(u *url.URL) bool {
	if u == nil || u.Scheme != "https" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "api.github.com", "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		return true
	default:
		return false
	}
}

func supportedUpdatePlatform(goos, goarch string) bool {
	return (goos == "linux" || goos == "darwin" || goos == "windows") &&
		(goarch == "amd64" || goarch == "arm64")
}

func isStableReleaseVersion(value string) bool {
	trimmed := strings.TrimPrefix(strings.TrimSpace(value), "v")
	return trimmed != "" && version.Valid(trimmed) && !strings.Contains(trimmed, "-")
}

func posixSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func windowsUpgradeCommand(goarch, target string) string {
	asset := "kander-windows-" + goarch + ".zip"
	base := "https://github.com/dualface/kander/releases/download/v" + target
	lines := []string{
		"& {",
		"  $ErrorActionPreference = 'Stop'",
		"  $ProgressPreference = 'SilentlyContinue'",
		"  if ($PSVersionTable.PSVersion.Major -lt 6) { [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 }",
		"  $asset = '" + asset + "'",
		"  $base = '" + base + "'",
		"  $dir = Join-Path $env:TEMP ('kander-upgrade-' + [guid]::NewGuid().ToString('N'))",
		"  try {",
		"    New-Item -ItemType Directory -Path $dir -Force | Out-Null",
		"    $zip = Join-Path $dir $asset",
		"    $sum = Join-Path $dir 'checksums.txt'",
		"    Invoke-WebRequest -UseBasicParsing -Uri \"$base/$asset\" -OutFile $zip",
		"    Invoke-WebRequest -UseBasicParsing -Uri \"$base/checksums.txt\" -OutFile $sum",
		"    $m = @(Get-Content $sum | Where-Object { $_ -match ('^([0-9a-fA-F]{64})\\s+\\*?' + [regex]::Escape($asset) + '$') })",
		"    if ($m.Count -ne 1) { throw \"checksum not found for $asset\" }",
		"    $want = ($m[0] -split '\\s+')[0].ToLowerInvariant()",
		"    $got = (Get-FileHash -Path $zip -Algorithm SHA256).Hash.ToLowerInvariant()",
		"    if ($got -ne $want) { throw \"SHA-256 mismatch: got $got, want $want\" }",
		"    $out = Join-Path $dir 'out'",
		"    Expand-Archive -Path $zip -DestinationPath $out -Force",
		"    & (Join-Path $out 'kander.exe') install",
		"  } finally {",
		"    Remove-Item -Path $dir -Recurse -Force -ErrorAction SilentlyContinue",
		"  }",
		"}",
	}
	return strings.Join(lines, "\n")
}

func UpgradeInstructions(goos, goarch string, method InstallMethod, execPath, target string) (string, []string, bool) {
	if !supportedUpdatePlatform(goos, goarch) || !isStableReleaseVersion(target) {
		return "", nil, false
	}
	normalizedTarget := strings.TrimPrefix(strings.TrimSpace(target), "v")
	noteKeys := []string{UpdateNoteExitFirst, UpdateNoteDataKept}
	if version.Compare(normalizedTarget, "2.0.0") >= 0 {
		noteKeys = append(noteKeys, UpdateNoteImportV2)
	}
	switch {
	case method == InstallMethodHomebrew && (goos == "darwin" || goos == "linux"):
		return "brew update && brew trust " + brewTap + " && brew upgrade " + brewFormula + " && hash -r", noteKeys, true
	case method == InstallMethodDirect && (goos == "darwin" || goos == "linux"):
		if strings.TrimSpace(execPath) == "" {
			return "", nil, false
		}
		command := "brew update && brew trust " + brewTap + " && kander uninstall --yes && rm -- " + posixSingleQuote(execPath) + " && hash -r && brew install " + brewFormula
		noteKeys = append(noteKeys, UpdateNotePreferBrew, UpdateNoteManualDoc)
		return command, noteKeys, true
	case method == InstallMethodDirect && goos == "windows":
		return windowsUpgradeCommand(goarch, normalizedTarget), noteKeys, true
	default:
		return "", nil, false
	}
}

func defaultUpdateCachePath() (string, error) {
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(paths.ShareDir, updateCacheFileName), nil
}

func readUpdateCache() (updateCacheRecord, bool) {
	path, err := updateCachePath()
	if err != nil {
		return updateCacheRecord{}, false
	}
	anchor, err := fileAnchor(path)
	if err != nil {
		return updateCacheRecord{}, false
	}
	data, ok, err := fs.ReadRegularFileIfExists(anchor, path)
	if err != nil || !ok {
		return updateCacheRecord{}, false
	}
	var record updateCacheRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return updateCacheRecord{}, false
	}
	if record.CheckedAt.IsZero() {
		return updateCacheRecord{}, false
	}
	record.LatestVersion = strings.TrimPrefix(strings.TrimSpace(record.LatestVersion), "v")
	if record.LatestVersion != "" && !isStableReleaseVersion(record.LatestVersion) {
		return updateCacheRecord{}, false
	}
	return record, true
}

func writeUpdateCache(record updateCacheRecord) error {
	path, err := updateCachePath()
	if err != nil {
		return err
	}
	if err := fs.EnsureInheritedDirectoryPath(filepath.Dir(path)); err != nil {
		return err
	}
	anchor, err := fileAnchor(path)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return fs.WriteBytesAtomicInherited(anchor, path, append(payload, '\n'), true)
}

func selectHighestStableRelease(body []byte) (string, error) {
	var releases []struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(body, &releases); err != nil {
		return "", fmt.Errorf("decode releases: %w", err)
	}
	if releases == nil {
		return "", errors.New("decode releases: empty payload")
	}
	best := ""
	for _, release := range releases {
		if release.Draft || release.Prerelease {
			continue
		}
		candidate := strings.TrimPrefix(strings.TrimSpace(release.TagName), "v")
		if !isStableReleaseVersion(candidate) {
			continue
		}
		if best == "" || version.Compare(candidate, best) > 0 {
			best = candidate
		}
	}
	return best, nil
}

func buildUpdateInfo(current, target string) (*UpdateInfo, error) {
	if target == "" || !isStableReleaseVersion(target) || version.Compare(target, current) <= 0 {
		return nil, nil
	}
	exe, err := updateExecutable()
	if err != nil {
		return nil, fmt.Errorf("resolve current executable: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		resolved = exe
	}
	if abs, err := filepath.Abs(resolved); err == nil {
		resolved = abs
	}
	method := InstallMethodDirect
	if isBrewManaged(resolved) {
		method = InstallMethodHomebrew
	}
	command, noteKeys, ok := UpgradeInstructions(runtime.GOOS, runtime.GOARCH, method, resolved, target)
	if !ok {
		return nil, nil
	}
	return &UpdateInfo{
		Current:       current,
		Version:       target,
		InstallMethod: method,
		ExecPath:      resolved,
		Command:       command,
		NoteKeys:      noteKeys,
	}, nil
}

func CheckUpdate(ctx context.Context) (*UpdateInfo, error) {
	if Packaged() {
		return nil, nil
	}
	currentRaw := version.String()
	if !isStableReleaseVersion(currentRaw) {
		return nil, nil
	}
	current := strings.TrimPrefix(strings.TrimSpace(currentRaw), "v")
	if !supportedUpdatePlatform(runtime.GOOS, runtime.GOARCH) {
		return nil, nil
	}
	now := updateNow().UTC()
	if cached, ok := readUpdateCache(); ok {
		elapsed := now.Sub(cached.CheckedAt)
		if elapsed >= 0 && elapsed < updateCacheTTL {
			return buildUpdateInfo(current, cached.LatestVersion)
		}
	}
	checkCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	body, err := updateGet(checkCtx, updateCheckHTTPClient, updateReleasesURL, maxReleaseJSON)
	if err != nil {
		return nil, err
	}
	highest, err := selectHighestStableRelease(body)
	if err != nil {
		return nil, err
	}
	_ = writeUpdateCache(updateCacheRecord{CheckedAt: now, LatestVersion: highest})
	return buildUpdateInfo(current, highest)
}

func updateGet(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "kander/"+version.String())
	response, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request update: %w", err)
	}
	defer response.Body.Close()
	if response.Request == nil || !updateAllowedHost(response.Request.URL) {
		return nil, errors.New("update response came from an untrusted host")
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update server returned HTTP %d", response.StatusCode)
	}
	reader := io.LimitReader(response.Body, limit+1)
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read update response: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, errors.New("update response exceeds size limit")
	}
	return data, nil
}
