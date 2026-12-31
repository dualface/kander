package install

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/rulesource"
	"github.com/dualface/kander/v2/internal/version"
)

const updateLockName = ".kander-update.lock"

type updateRulesResult struct {
	Status       string `json:"status"`
	Previous     string `json:"previous,omitempty"`
	Current      string `json:"current,omitempty"`
	ChangedFiles int    `json:"changed_files"`
	BackedUp     int    `json:"backed_up,omitzero"`
	Message      string `json:"message,omitempty"`
}

type updateResult struct {
	Method  InstallMethod      `json:"method"`
	Current string             `json:"current"`
	Status  string             `json:"status"`
	Target  string             `json:"target,omitempty"`
	Formula string             `json:"formula,omitempty"`
	Command string             `json:"command,omitempty"`
	Message string             `json:"message"`
	Rules   *updateRulesResult `json:"rules,omitempty"`
}

type updater struct {
	download      *http.Client
	brew          func(context.Context, string, ...string) error
	store         func() error
	probe         func(string) string
	rulesClient   *rulesource.Client
	supportsRules func() (bool, string)
}

func RunUpdate(ctx context.Context) error {
	defer config.KeepEmptyOverlay()()
	config.BindEffectiveLanguage()
	u := updater{
		download: newUpgradeHTTPClient(3 * time.Minute),
		brew:     runBrewUpdate,
		store:    openStoreUpdates,
		probe:    probeKanderVersion,
	}
	result, err := u.run(ctx)
	return finishUpdate(result, err, os.Stdout)
}

func finishUpdate(result updateResult, err error, out *os.File) error {
	if err != nil {
		var rulesErr *rulesUpdateError
		if errors.As(err, &rulesErr) {
			if command.JSON() {
				return command.Exit(command.ResultStatus(result, 1))
			}
			if result.Message != "" {
				fmt.Fprintln(out, result.Message)
			}
			return command.Coded("update_failed", errors.New(config.Text("upgrade.rules_failed", rulesErr.Error())))
		}
		return command.Coded("update_failed", errors.New(config.Text("upgrade.failed", err.Error())))
	}
	if command.JSON() {
		return command.Exit(command.Result(result))
	}
	fmt.Fprintln(out, result.Message)
	if result.Rules != nil && result.Rules.Message != "" {
		fmt.Fprintln(out, result.Rules.Message)
	}
	return nil
}

func (u updater) run(ctx context.Context) (updateResult, error) {
	if upgradePolicyDisabled() {
		return updateResult{}, errors.New(config.Text("upgrade.disabled"))
	}
	source, err := runningInstallation()
	if err != nil {
		return updateResult{}, err
	}
	r := updateResult{Method: source.method, Current: version.String(), Formula: source.formula}
	switch source.method {
	case InstallMethodStore:
		if err := u.store(); err != nil {
			return r, fmt.Errorf("Microsoft Store: %w", err)
		}
		r.Status = "store_opened"
		r.Message = config.Text("upgrade.store")
		if err := u.maybeUpdateRules(ctx, &r); err != nil {
			return r, err
		}
		return r, nil
	case InstallMethodWinget:
		r.Status = "manual"
		r.Command = "winget upgrade --id " + source.packageID + " --exact"
		r.Message = config.Text("upgrade.winget", r.Command)
		if err := u.maybeUpdateRules(ctx, &r); err != nil {
			return r, err
		}
		return r, nil
	}
	current, kind := classifyReleaseVersion(r.Current)
	if kind == versionKindNone {
		return r, errors.New(config.Text("upgrade.development", r.Current))
	}
	var label string
	switch source.method {
	case InstallMethodHomebrew:
		label = config.Text("upgrade.method_homebrew", source.formula)
		r.Target, err = u.updateBrew(ctx, source)
	case InstallMethodDirect:
		label = config.Text("upgrade.method_direct")
		r.Target, err = u.updateDirect(ctx, source.path, current)
	default:
		return r, errors.New(config.Text("upgrade.unknown"))
	}
	if err != nil {
		return r, fmt.Errorf("%s: %w", label, err)
	}
	if r.Target == current {
		r.Status = "up_to_date"
		r.Message = config.Text("upgrade.current", label, current)
		if err := u.maybeUpdateRules(ctx, &r); err != nil {
			return r, err
		}
	} else {
		r.Status = "updated"
		r.Message = config.Text("upgrade.updated", label, current, r.Target)
	}
	return r, nil
}

func runBrewUpdate(ctx context.Context, brew string, args ...string) error {
	cmd := exec.CommandContext(ctx, brew, args...)
	if !command.JSON() {
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("brew %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func (u updater) updateBrew(ctx context.Context, source installation) (string, error) {
	brew := filepath.Join(source.brewPrefix, "bin", "brew")
	if err := u.brew(ctx, brew, "update"); err != nil {
		return "", err
	}
	if err := u.brew(ctx, brew, "upgrade", homebrewTapName+"/"+source.formula); err != nil {
		return "", err
	}
	path := filepath.Join(source.brewPrefix, "opt", source.formula, "bin", "kander")
	installed, kind := classifyReleaseVersion(u.probe(path))
	if kind == versionKindNone || version.Compare(installed, version.String()) < 0 {
		return "", errors.New(config.Text("upgrade.verify", path))
	}
	return installed, nil
}

func (u updater) updateDirect(ctx context.Context, path, current string) (string, error) {
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return "", err
	}
	dest := filepath.Join(paths.BinDir, binaryName())
	if !equalFoldPath(path, dest) || homebrewInstalled() || wingetInstalled() {
		return "", errors.New(config.Text("upgrade.unknown"))
	}
	original, err := os.Lstat(dest)
	if err != nil {
		return "", err
	}
	if !original.Mode().IsRegular() || fs.IsReparsePoint(dest) {
		return "", errors.New(config.Text("upgrade.unknown"))
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	body, err := fetchUpgradeReleases(ctx)
	if err != nil {
		return "", err
	}
	stable, pre, err := parseUpgradeReleases(body)
	if err != nil {
		return "", err
	}
	target, _ := SelectUpgradeTarget(current, stable, pre)
	if target == "" {
		return current, nil
	}
	binary, err := u.downloadBinary(ctx, target)
	if err != nil {
		return "", err
	}
	if err := u.replaceDirect(ctx, dest, original, current, target, binary); err != nil {
		return "", err
	}
	return target, nil
}

func (u updater) replaceDirect(ctx context.Context, dest string, original os.FileInfo, current, target string, binary []byte) error {
	dir := filepath.Dir(dest)
	tmp, err := fs.CreatePrivateTempDir(dir, ".kander-update-")
	if err != nil {
		return err
	}
	defer tmp.Close()
	staged := filepath.Join(tmp.Path, binaryName())
	if err := fs.WriteExecutableAtomicInherited(tmp.Path, staged, binary, false); err != nil {
		return err
	}
	if u.probe(staged) != target {
		return errors.New(config.Text("upgrade.verify", target))
	}
	anchor, err := fileAnchor(dest)
	if err != nil {
		return err
	}
	lockFile, err := fs.OpenLockFile(anchor, filepath.Join(dir, updateLockName))
	if err != nil {
		return err
	}
	defer lockFile.Close()
	lock, err := fs.LockExclusiveContext(ctx, lockFile)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	now, err := os.Lstat(dest)
	if err != nil {
		return err
	}
	if !os.SameFile(original, now) || strings.TrimPrefix(u.probe(dest), "v") != current {
		return errors.New(config.Text("upgrade.verify", dest))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeBinary(dest, binary)
}
