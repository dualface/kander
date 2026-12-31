package install

import (
	"context"
	"errors"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/rulesource"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/version"
)

type rulesUpdateError struct {
	err error
}

func (e *rulesUpdateError) Error() string { return e.err.Error() }
func (e *rulesUpdateError) Unwrap() error { return e.err }

func (u updater) maybeUpdateRules(ctx context.Context, r *updateResult) error {
	supports := u.supportsRules
	if supports == nil {
		supports = SupportsOnlineRulesUpdate
	}
	if ok, _ := supports(); !ok {
		return nil
	}
	rulesRes, err := u.updateRules(ctx, r.Current)
	if err != nil {
		r.Rules = &updateRulesResult{
			Status:       "failed",
			Previous:     rulesRes.Previous,
			ChangedFiles: 0,
			Message:      config.Text("upgrade.rules_failed", err.Error()),
		}
		return &rulesUpdateError{err: err}
	}
	r.Rules = &rulesRes
	return nil
}

func (u updater) effectiveRulesClient() *rulesource.Client {
	if u.rulesClient != nil {
		return u.rulesClient
	}
	downloadClient := u.download
	if downloadClient == nil {
		downloadClient = upgradeHTTPClient
	}
	return &rulesource.Client{
		ReleaseListURL: upgradeReleaseListURL,
		ListClient:     upgradeHTTPClient,
		DownloadClient: downloadClient,
		HostAllowed:    upgradeHostAllowed,
	}
}

func isPrereleaseUpdateVersion(v string) bool {
	base, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(v), "v"), "+")
	return strings.Contains(base, "-")
}

func (u updater) updateRules(ctx context.Context, runningVersion string) (updateRulesResult, error) {
	running := strings.TrimSpace(runningVersion)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return updateRulesResult{}, err
	}
	activeSource, err := ActiveRulesSource(paths)
	if err != nil {
		return updateRulesResult{}, err
	}

	var (
		hasInstalled bool
		installedVer string
		installedRev int
		needsRepair  bool
		prevVersion  = running
	)
	if activeSource.Kind == RulesSourcePackage && activeSource.Version != nil {
		hasInstalled = true
		installedVer = activeSource.Version.RulesVersion
		installedRev = activeSource.Version.Revision
		prevVersion = activeSource.Version.DisplayVersion()
		report, err := InspectPackageRules(paths, *activeSource.Version)
		if err != nil {
			return updateRulesResult{}, err
		}
		needsRepair = len(report.Missing) > 0 || len(report.Modified) > 0
	}

	client := u.effectiveRulesClient()
	listRes, err := client.FetchReleases(ctx, "")
	if err != nil {
		return updateRulesResult{Previous: prevVersion}, err
	}

	runningIsStable := !isPrereleaseUpdateVersion(running)
	var firstHigherErr error
	for _, asset := range listRes.Assets {
		if asset.SHA256 == "" || strings.TrimSpace(asset.DownloadURL) == "" {
			continue
		}
		if runningIsStable && asset.Prerelease {
			continue
		}
		verCmp := version.Compare(asset.RulesVersion, running)
		if verCmp < 0 {
			continue
		}
		if verCmp == 0 && asset.Revision < 1 {
			continue
		}
		if hasInstalled {
			cmp := rulespack.CompareVersions(asset.RulesVersion, asset.Revision, installedVer, installedRev)
			if cmp < 0 {
				continue
			}
			if cmp == 0 && !needsRepair {
				return updateRulesResult{
					Status:       "up_to_date",
					Previous:     prevVersion,
					Current:      prevVersion,
					ChangedFiles: 0,
					Message:      config.Text("upgrade.rules_current", prevVersion),
				}, nil
			}
		}

		higherVersion := verCmp > 0
		data, err := client.DownloadAsset(ctx, asset)
		if err != nil {
			if higherVersion {
				if firstHigherErr == nil {
					firstHigherErr = err
				}
				continue
			}
			return updateRulesResult{Previous: prevVersion}, err
		}
		pkg, err := rulespack.Parse(data, asset.SHA256)
		if err != nil {
			if higherVersion {
				if !errors.Is(err, rulespack.ErrUnsupportedSchema) && firstHigherErr == nil {
					firstHigherErr = err
				}
				continue
			}
			return updateRulesResult{Previous: prevVersion}, err
		}
		if !rulespack.Applicable(running, pkg.Manifest.RulesVersion, pkg.Manifest.Revision, pkg.Manifest.MinKanderVersion) {
			continue
		}
		installRes, err := InstallRulesPackage(ctx, paths, pkg)
		if errors.Is(err, ErrRulesPackageAlreadyCurrent) {
			return updateRulesResult{
				Status:       "up_to_date",
				Previous:     prevVersion,
				Current:      prevVersion,
				ChangedFiles: 0,
				Message:      config.Text("upgrade.rules_current", prevVersion),
			}, nil
		}
		if err != nil {
			return updateRulesResult{Previous: prevVersion}, err
		}
		changed := len(installRes.Added) + len(installRes.Updated) + len(installRes.Removed)
		newVersion := installRes.Version.DisplayVersion()
		msg := config.Text("upgrade.rules_updated", prevVersion, newVersion, changed)
		if len(installRes.BackedUp) > 0 {
			msg = config.Text("upgrade.rules_updated_backed_up", prevVersion, newVersion, changed, len(installRes.BackedUp))
		}
		return updateRulesResult{
			Status:       "updated",
			Previous:     prevVersion,
			Current:      newVersion,
			ChangedFiles: changed,
			BackedUp:     len(installRes.BackedUp),
			Message:      msg,
		}, nil
	}

	if firstHigherErr != nil {
		return updateRulesResult{Previous: prevVersion}, firstHigherErr
	}
	if needsRepair {
		return updateRulesResult{Previous: prevVersion}, errors.New(config.Text("upgrade.rules_repair_missing", prevVersion))
	}

	return updateRulesResult{
		Status:       "up_to_date",
		Previous:     prevVersion,
		Current:      prevVersion,
		ChangedFiles: 0,
		Message:      config.Text("upgrade.rules_current", prevVersion),
	}, nil
}
