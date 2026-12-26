package install

import (
	"fmt"
	"strings"
)

const (
	homebrewTapName    = "dualface/tap"
	homebrewHomeURL    = "https://brew.sh"
	upgradeDocsURLTmpl = "https://github.com/dualface/kander/blob/v%s/docs/install-and-permissions.md#upgrades"
)

func upgradeDocsURL(target string) string {
	return fmt.Sprintf(upgradeDocsURLTmpl, strings.TrimPrefix(target, "v"))
}

func windowsDirectUpgrade(goarch, target string) (string, []UpgradeNote, bool) {
	if goarch != "amd64" && goarch != "arm64" {
		return "", nil, false
	}
	tag := "v" + strings.TrimPrefix(target, "v")
	asset := "kander-windows-" + goarch + ".zip"
	cmd := strings.Join([]string{
		"& {",
		"  $ErrorActionPreference = 'Stop'",
		"  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12",
		fmt.Sprintf("  $v = '%s'", tag),
		fmt.Sprintf("  $f = '%s'", asset),
		`  $b = "https://github.com/dualface/kander/releases/download/$v"`,
		`  $d = Join-Path $env:TEMP "kander-upgrade-$v"`,
		"  if (Test-Path $d) { Remove-Item $d -Recurse -Force }",
		"  New-Item -ItemType Directory -Path $d -Force | Out-Null",
		"  $z = Join-Path $d $f",
		"  $c = Join-Path $d 'checksums.txt'",
		`  Invoke-WebRequest -UseBasicParsing -Uri "$b/$f" -OutFile $z`,
		`  Invoke-WebRequest -UseBasicParsing -Uri "$b/checksums.txt" -OutFile $c`,
		`  $e = (Get-Content $c | ForEach-Object { if ($_ -match ('^([0-9a-fA-F]{64})\s+\*?' + [regex]::Escape($f) + '$')) { $Matches[1].ToLower() } } | Select-Object -First 1)`,
		"  $a = (Get-FileHash -Algorithm SHA256 $z).Hash.ToLower()",
		`  if (-not $e -or $a -ne $e) { throw "SHA-256 mismatch: expected $e, got $a" }`,
		"  Expand-Archive -Path $z -DestinationPath $d -Force",
		"  & (Join-Path $d 'kander.exe') install",
		"}",
	}, "\n")
	notes := []UpgradeNote{
		{Key: "upgrade.note_windows_powershell"},
	}
	return cmd, notes, true
}

func BuildUpgradeReminder(goos, goarch string, method InstallMethod, installedFormula, current, target string, targetPrerelease bool) (*UpgradeReminder, bool) {
	current = strings.TrimPrefix(strings.TrimSpace(current), "v")
	target = strings.TrimPrefix(strings.TrimSpace(target), "v")
	if current == "" || target == "" {
		return nil, false
	}
	targetFormula := BrewFormulaStable
	if targetPrerelease {
		targetFormula = BrewFormulaBeta
	}
	notes := []UpgradeNote{
		{Key: "upgrade.note_exit_first"},
		{Key: "upgrade.note_data_preserved"},
	}
	var cmd string
	switch method {
	case InstallMethodHomebrew:
		if goos != "darwin" && goos != "linux" {
			return nil, false
		}
		installed := installedFormula
		if installed == "" {
			installed = BrewFormulaStable
		}
		if installed == targetFormula {
			cmd = fmt.Sprintf("brew update && brew trust %s && brew upgrade %s/%s && hash -r", homebrewTapName, homebrewTapName, targetFormula)
		} else {
			cmd = fmt.Sprintf("brew update && brew trust %s && brew uninstall %s && hash -r && brew install %s/%s", homebrewTapName, installed, homebrewTapName, targetFormula)
			notes = append(notes, UpgradeNote{Key: "upgrade.note_brew_switch", Args: []any{installed, targetFormula}})
		}
		return &UpgradeReminder{
			Current:          current,
			Target:           target,
			TargetPrerelease: targetPrerelease,
			Method:           method,
			Formula:          installed,
			Command:          cmd,
			Notes:            notes,
		}, true
	case InstallMethodDirect:
		switch goos {
		case "darwin", "linux":
			cmd = fmt.Sprintf("brew update && brew trust %s && kander uninstall --yes && hash -r && brew install %s/%s", homebrewTapName, homebrewTapName, targetFormula)
			notes = append(notes,
				UpgradeNote{Key: "upgrade.note_recommend_brew", Args: []any{homebrewHomeURL}},
				UpgradeNote{Key: "upgrade.note_manual_docs", Args: []any{upgradeDocsURL(target)}},
			)
			return &UpgradeReminder{
				Current:          current,
				Target:           target,
				TargetPrerelease: targetPrerelease,
				Method:           method,
				Command:          cmd,
				Notes:            notes,
			}, true
		case "windows":
			winCmd, winNotes, ok := windowsDirectUpgrade(goarch, target)
			if !ok {
				return nil, false
			}
			notes = append(notes, winNotes...)
			return &UpgradeReminder{
				Current:          current,
				Target:           target,
				TargetPrerelease: targetPrerelease,
				Method:           method,
				Command:          winCmd,
				Notes:            notes,
			}, true
		default:
			return nil, false
		}
	default:
		return nil, false
	}
}
