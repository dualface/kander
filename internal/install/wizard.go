package install

import (
	"errors"
	"fmt"
	"os"

	"github.com/charmbracelet/huh"

	"github.com/dualface/kander/v2/internal/config"
)

func isTTY(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func requireInteractive() error {
	if isTTY(os.Stdin) && isTTY(os.Stdout) {
		return nil
	}
	return fmt.Errorf("%s", config.Text("install.requires_terminal"))
}

func applyLanguage(lang string) {
	config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
}

func supportedLanguage(lang string) bool {
	for _, item := range config.Languages {
		if item == lang {
			return true
		}
	}
	return false
}

func runWizard() (Request, error) {
	req := Request{Language: config.ResolveLanguage()}
	if !supportedLanguage(req.Language) {
		req.Language = "en"
	}

	langForm := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().
			Title(config.Text("install.choose_language")).
			Options(
				huh.NewOption(config.Text("install.language_cn"), "cn"),
				huh.NewOption(config.Text("install.language_en"), "en"),
				huh.NewOption(config.Text("install.language_ja"), "ja"),
			).
			Value(&req.Language),
	))
	if err := langForm.Run(); err != nil {
		return req, mapWizardErr(err)
	}
	applyLanguage(req.Language)
	return req, nil
}

func mapWizardErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, huh.ErrUserAborted) {
		return fmt.Errorf("%s", config.Text("install.wizard_cancelled"))
	}
	return err
}

func printResult(result Result) {
	fmt.Println(config.Text("install.installed"))

	if result.DestBinary == "" {
		fmt.Println(config.Text("install.existing_entry", result.RunBinary))
	}
	if result.LegacyRemoved {
		fmt.Fprintln(os.Stderr, config.Text("install.legacy_removed"))
	} else if len(result.Legacy) > 0 {
		fmt.Fprintln(os.Stderr, config.Text("install.legacy_kept"))
	}
	for _, notice := range LegacyCleanupNotices(result.LegacyCleanup) {
		fmt.Fprintln(os.Stderr, notice.Text)
	}
}

// RunInteractive runs the install wizard and hands off to the installed entry.
func RunInteractive() int {
	if err := requireInteractive(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	req, err := runWizard()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	applyGlobalInstallDefaults(&req)
	result, err := Perform(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return finishSuccessfulInstall(result, req.Language)
}

// finishSuccessfulInstall continues with the existing or explicitly installed binary.
func finishSuccessfulInstall(result Result, lang string) int {
	printResult(result)
	if result.DestBinary != "" {
		warnPath(result.RunBinary)
	}
	if err := launchInstalled(result.RunBinary, lang); err != nil {
		fmt.Fprintln(os.Stderr, config.Text("install.failed_handoff", err.Error()))
		return 1
	}
	return 0
}
