package tui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/testassert"
)

func sampleRulesStatus() api.RulesStatus {
	return api.RulesStatus{
		Enabled: true,
		Packages: []api.RulesPackageSummary{
			{
				Name:             "kander-rules-2.1.0-r1.tar.gz",
				RulesVersion:     "2.1.0",
				Revision:         1,
				MinKanderVersion: "2.1.0",
				Size:             1024,
				SHA256:           strings.Repeat("a", 64),
				Changelog:        "- Updated review rules\n- Clarified handoff wording",
			},
		},
		Hosts: []api.RulesStatusHost{
			{
				ClientID:      "c-host1",
				Name:          "lab5900",
				KanderVersion: "2.1.0",
				Online:        true,
				Report: &api.HostRulesRecord{
					ClientID:      "c-host1",
					Name:          "lab5900",
					KanderVersion: "2.1.0",
					Package:       "kander-rules-2.1.0-r1.tar.gz",
					Result:        api.RulesResultInstalled,
					Installed:     &api.RulesInstalledVersion{RulesVersion: "2.1.0", Revision: 1},
					ChangedFiles:  []string{"KANDER-AGENTS.md", "snippets/execute-core.md"},
				},
			},
			{
				ClientID:      "c-host2",
				Name:          "lab3",
				KanderVersion: "2.0.8",
				Online:        true,
			},
			{
				ClientID:      "c-host3",
				Name:          "devbox",
				KanderVersion: "2.1.0-3-g1234abc",
				Online:        true,
			},
		},
	}
}

func TestRulesStatusSummaryClassification(t *testing.T) {
	t.Run("mixed hosts with inferred kander_too_old and dev exclusion", func(t *testing.T) {
		summary := summarizeRulesStatus(sampleRulesStatus())
		testassert.True(t, summary != nil, "expected summary")
		testassert.Eq(t, summary.DisplayVersion, "2.1.0-r1")
		testassert.Eq(t, summary.Succeeded, 1)
		testassert.Eq(t, summary.NotUpdated, 1)
		testassert.Len(t, summary.Hosts, 3)

		byID := map[string]rulesStatusHostRow{}
		for _, h := range summary.Hosts {
			byID[h.ClientID] = h
		}
		testassert.Eq(t, byID["c-host1"].Kind, rulesHostInstalled)
		testassert.Eq(t, byID["c-host2"].Kind, rulesHostKanderTooOld)
		testassert.Eq(t, byID["c-host3"].Kind, rulesHostDev)
	})

	t.Run("only current or dev or unreported does not trigger", func(t *testing.T) {
		st := api.RulesStatus{
			Enabled: true,
			Packages: []api.RulesPackageSummary{
				{
					Name:             "kander-rules-2.1.0-r1.tar.gz",
					RulesVersion:     "2.1.0",
					Revision:         1,
					MinKanderVersion: "2.1.0",
					SHA256:           strings.Repeat("a", 64),
				},
			},
			Hosts: []api.RulesStatusHost{
				{
					ClientID:      "c-1",
					Name:          "h1",
					KanderVersion: "2.1.0",
					Report: &api.HostRulesRecord{
						ClientID: "c-1",
						Name:     "h1",
						Package:  "kander-rules-2.1.0-r1.tar.gz",
						Result:   api.RulesResultCurrent,
					},
				},
				{
					ClientID:      "c-2",
					Name:          "devbox",
					KanderVersion: "dev",
				},
				{
					ClientID:      "c-3",
					Name:          "h3",
					KanderVersion: "2.1.0",
				},
			},
		}
		testassert.True(t, summarizeRulesStatus(st) == nil, "should not trigger for current/dev/unreported only")
	})

	t.Run("stable host not compared against prerelease rules package", func(t *testing.T) {
		st := api.RulesStatus{
			Enabled: true,
			Packages: []api.RulesPackageSummary{
				{
					Name:             "kander-rules-2.2.0-beta.1-r1.tar.gz",
					RulesVersion:     "2.2.0-beta.1",
					Revision:         1,
					MinKanderVersion: "2.2.0-beta.1",
					SHA256:           strings.Repeat("b", 64),
				},
			},
			Hosts: []api.RulesStatusHost{
				{
					ClientID:      "c-stable",
					Name:          "stable-host",
					KanderVersion: "2.1.0",
				},
			},
		}
		testassert.True(t, summarizeRulesStatus(st) == nil, "stable host must not be compared against prerelease package")
	})

	t.Run("failed and unsupported_install trigger and count as not updated", func(t *testing.T) {
		st := api.RulesStatus{
			Enabled: true,
			Packages: []api.RulesPackageSummary{
				{
					Name:             "kander-rules-2.1.0-r1.tar.gz",
					RulesVersion:     "2.1.0",
					Revision:         1,
					MinKanderVersion: "2.1.0",
					SHA256:           strings.Repeat("c", 64),
				},
			},
			Hosts: []api.RulesStatusHost{
				{
					ClientID:      "c-fail",
					Name:          "host-fail",
					KanderVersion: "2.1.0",
					Report: &api.HostRulesRecord{
						ClientID: "c-fail",
						Name:     "host-fail",
						Package:  "kander-rules-2.1.0-r1.tar.gz",
						Result:   api.RulesResultFailed,
						Code:     api.RulesCodeDownloadFailed,
						Message:  "timeout",
					},
				},
				{
					ClientID:      "c-store",
					Name:          "host-store",
					KanderVersion: "2.1.0",
					Report: &api.HostRulesRecord{
						ClientID: "c-store",
						Name:     "host-store",
						Package:  "kander-rules-2.1.0-r1.tar.gz",
						Result:   api.RulesResultUnsupportedInstall,
						Message:  "store install",
					},
				},
			},
		}
		summary := summarizeRulesStatus(st)
		testassert.True(t, summary != nil, "expected summary")
		testassert.Eq(t, summary.Succeeded, 0)
		testassert.Eq(t, summary.NotUpdated, 2)
	})
}

func TestRulesStatusBackgroundPollAndErrorSilence(t *testing.T) {
	t.Run("startup poll and 60s tick non-blocking", func(t *testing.T) {
		app := newUpgradeTestApp(t)
		now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
		app.Now = func() time.Time { return now }
		app.ReadRulesStatusSeen = func() string { return "" }
		calls := 0
		release := make(chan struct{})
		app.CheckRulesStatus = func(ctx context.Context) (api.RulesStatus, error) {
			calls++
			if calls == 1 {
				select {
				case <-release:
				case <-ctx.Done():
					return api.RulesStatus{}, ctx.Err()
				}
			}
			return sampleRulesStatus(), nil
		}
		app.startRulesStatusCheck()

		prog := program{app: app}
		cmd := app.takePending()
		testassert.True(t, cmd != nil, "expected startup poll cmd")
		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()

		app.HandleKey("l")
		close(release)
		msg := <-done
		_, _ = prog.Update(msg)
		testassert.Eq(t, calls, 1)
		testassert.True(t, app.rulesStatusBanner() != nil, "expected banner after poll")

		now = now.Add(30 * time.Second)
		app.rulesStatusTick()
		testassert.True(t, app.takeRulesStatus() == nil, "must not poll before 60s")

		now = now.Add(30 * time.Second)
		app.rulesStatusTick()
		cmd2 := app.takeRulesStatus()
		testassert.True(t, cmd2 != nil, "expected poll at 60s")
		_, _ = prog.Update(cmd2())
		testassert.Eq(t, calls, 2)
	})

	t.Run("route_not_found and read failure stay silent", func(t *testing.T) {
		for _, errVal := range []error{
			&api.Error{Code: api.CodeRouteNotFound, Status: 404, Message: "not found"},
			errors.New("connection refused"),
		} {
			app := newUpgradeTestApp(t)
			app.ReadRulesStatusSeen = func() string { return "" }
			app.CheckRulesStatus = func(context.Context) (api.RulesStatus, error) {
				return api.RulesStatus{}, errVal
			}
			app.startRulesStatusCheck()
			cmd := app.takePending()
			testassert.True(t, cmd != nil, "expected cmd")
			_, _ = (program{app: app}).Update(cmd())
			testassert.True(t, app.rulesStatusBanner() == nil, "banner must stay nil")
			testassert.Eq(t, app.CopyNotice, "")
			testassert.True(t, app.RulesStatusDialog == nil, "dialog must stay nil")
		}
	})

	t.Run("quit cancels in-flight poll", func(t *testing.T) {
		app := newUpgradeTestApp(t)
		canceled := make(chan struct{})
		app.CheckRulesStatus = func(ctx context.Context) (api.RulesStatus, error) {
			<-ctx.Done()
			close(canceled)
			return api.RulesStatus{}, ctx.Err()
		}
		app.startRulesStatusCheck()
		cmd := app.takePending()
		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()
		app.requestQuit()
		<-canceled
		<-done
		testassert.True(t, app.RulesStatus == nil, "canceled poll must not set status")
	})
}

func TestRulesStatusDialogSanitizationScrollAndSeenPersistence(t *testing.T) {
	t.Setenv("KANDER_CLIENT_HOME", filepath.Join(t.TempDir(), "client"))
	config.BindConfigLanguage(&config.Config{Language: "cn"})
	t.Cleanup(func() { config.BindConfigLanguage(nil) })

	st := sampleRulesStatus()
	st.Packages[0].Changelog = "\x1b[31mRed\x1b[0m\x1b]0;pwn\x07\n" + strings.Repeat("line entry\n", 25)
	st.Hosts = append(st.Hosts, api.RulesStatusHost{
		ClientID:      "c-bad",
		Name:          "evil\x1b[2Jhost\x07",
		KanderVersion: "2.1.0",
		Report: &api.HostRulesRecord{
			ClientID: "c-bad",
			Name:     "evil\x1b[2Jhost\x07",
			Package:  "kander-rules-2.1.0-r1.tar.gz",
			Result:   api.RulesResultFailed,
			Code:     api.RulesCodeDownloadFailed,
			Message:  "bad\x1b[31merr\x1b]52;c;abc\x07",
		},
	})

	app := newUpgradeTestApp(t)
	app.Width, app.Height = 80, 18
	app.CheckRulesStatus = func(context.Context) (api.RulesStatus, error) { return st, nil }
	app.startRulesStatusCheck()
	_, _ = (program{app: app}).Update(app.takePending()())

	testassert.True(t, app.rulesStatusBanner() != nil, "expected banner before dismissal")

	app.HandleKey("n")
	testassert.True(t, app.RulesStatusDialog != nil, "n must open dialog")
	_, rendered := app.renderRulesStatusDialog()
	plain := ansi.Strip(rendered)
	testassert.True(t, strings.Contains(plain, "lab5900"), "host name missing: %s", plain)
	testassert.True(t, strings.Contains(plain, "lab3"), "too-old host missing: %s", plain)
	testassert.True(t, strings.Contains(plain, "v2.0.8") && strings.Contains(plain, "v2.1.0"), "too-old versions missing: %s", plain)
	testassert.True(t, strings.Contains(plain, "开发版，使用内嵌规则"), "dev host text missing: %s", plain)
	testassert.False(t, strings.Contains(rendered, "\x1b]0;pwn"), "OSC control sequence leaked")
	testassert.False(t, strings.Contains(rendered, "\x1b[2J"), "CSI clear sequence leaked")
	testassert.False(t, strings.Contains(rendered, "\x1b]52;"), "OSC 52 sequence leaked")
	testassert.False(t, strings.ContainsRune(plain, '\x07'), "BEL control char leaked")

	testassert.True(t, app.RulesStatusDialog.view.TotalLineCount() > app.RulesStatusDialog.view.Height, "expected scrollable dialog")
	app.HandleKey("down")
	testassert.True(t, app.RulesStatusDialog.view.YOffset > 0, "expected scroll down to advance offset")

	app.HandleKey("esc")
	testassert.True(t, app.RulesStatusDialog == nil, "Esc must close dialog")
	testassert.True(t, app.rulesStatusBanner() == nil, "banner must disappear after closing dialog")

	app2 := newUpgradeTestApp(t)
	app2.CheckRulesStatus = func(context.Context) (api.RulesStatus, error) { return st, nil }
	app2.startRulesStatusCheck()
	_, _ = (program{app: app2}).Update(app2.takePending()())
	testassert.True(t, app2.rulesStatusBanner() == nil, "banner must stay hidden after TUI restart with same digest")

	stDevChanged := st
	stDevChanged.Hosts = append([]api.RulesStatusHost(nil), st.Hosts...)
	stDevChanged.Hosts[2].KanderVersion = "2.1.0-4-g5678def"
	app2.CheckRulesStatus = func(context.Context) (api.RulesStatus, error) { return stDevChanged, nil }
	app2.startRulesStatusCheck()
	_, _ = (program{app: app2}).Update(app2.takePending()())
	testassert.True(t, app2.rulesStatusBanner() == nil, "banner must stay hidden when only dev host version changes")

	stVerChanged := st
	stVerChanged.Hosts = append([]api.RulesStatusHost(nil), st.Hosts...)
	stVerChanged.Hosts[0].KanderVersion = "2.1.1"
	app2.CheckRulesStatus = func(context.Context) (api.RulesStatus, error) { return stVerChanged, nil }
	app2.startRulesStatusCheck()
	_, _ = (program{app: app2}).Update(app2.takePending()())
	testassert.True(t, app2.rulesStatusBanner() == nil, "banner must stay hidden when only host KanderVersion changes with unchanged report")

	stChanged := st
	stChanged.Hosts = append([]api.RulesStatusHost(nil), st.Hosts...)
	stChanged.Hosts[1].Report = &api.HostRulesRecord{
		ClientID: "c-host2",
		Name:     "lab3",
		Package:  "kander-rules-2.1.0-r1.tar.gz",
		Result:   api.RulesResultInstalled,
	}
	app2.CheckRulesStatus = func(context.Context) (api.RulesStatus, error) { return stChanged, nil }
	app2.startRulesStatusCheck()
	_, _ = (program{app: app2}).Update(app2.takePending()())
	testassert.True(t, app2.rulesStatusBanner() != nil, "banner must reappear when a host result changes")
}

func TestRulesStatusBarPriorityAt80And40Cols(t *testing.T) {
	config.BindConfigLanguage(&config.Config{Language: "en"})
	t.Cleanup(func() { config.BindConfigLanguage(nil) })

	rem, ok := install.BuildUpgradeReminder("linux", "amd64", install.InstallMethodDirect, "", "2.0.8", "2.1.0", false)
	testassert.True(t, ok, "BuildUpgradeReminder")

	t.Run("80 columns shows rules entry and clicks open dialog", func(t *testing.T) {
		app := newUpgradeTestApp(t)
		app.Width, app.Height = 80, 24
		app.ReadRulesStatusSeen = func() string { return "" }
		app.RulesStatus = summarizeRulesStatus(sampleRulesStatus())
		app.UpgradeReminder = rem

		bar := ansi.Strip(app.renderStatusBar(themePalette("dark"), 80, 1))
		testassert.True(t, displayWidth(bar) <= 80, "bar width > 80: %q", bar)
		testassert.True(t, strings.Contains(bar, "u update v2.1.0"), "upgrade entry missing at 80 cols: %q", bar)
		testassert.True(t, strings.Contains(bar, "2.1.0-r1"), "rules entry missing at 80 cols: %q", bar)
		testassert.True(t, strings.Contains(bar, app.Context.StatusChat), "chat missing at 80 cols")
		testassert.True(t, strings.Contains(bar, app.Context.StatusOptions), "options missing at 80 cols")
		testassert.True(t, strings.Contains(bar, app.Context.StatusHelp), "help missing at 80 cols")

		var rulesHit *statusActionHit
		for i := range app.statusHits {
			if app.statusHits[i].action == statusActionRulesStatus {
				rulesHit = &app.statusHits[i]
				break
			}
		}
		testassert.True(t, rulesHit != nil, "expected clickable rules hit at 80 cols")
		app.HandleMouse(rulesHit.x, app.Height-1, mouseBtn1Clicked)
		testassert.True(t, app.RulesStatusDialog != nil, "clicking rules status entry must open dialog")
	})

	t.Run("40 columns preserves fixed entries and upgrade reminder before rules", func(t *testing.T) {
		app := newUpgradeTestApp(t)
		app.Width, app.Height = 40, 24
		app.ReadRulesStatusSeen = func() string { return "" }
		app.RulesStatus = summarizeRulesStatus(sampleRulesStatus())
		app.UpgradeReminder = rem

		bar := ansi.Strip(app.renderStatusBar(themePalette("dark"), 40, 1))
		testassert.True(t, displayWidth(bar) <= 40, "bar width > 40: %q", bar)
		testassert.True(t, strings.Contains(bar, app.Context.StatusChat), "chat missing at 40 cols: %q", bar)
		testassert.True(t, strings.Contains(bar, app.Context.StatusOptions), "options missing at 40 cols: %q", bar)
		testassert.True(t, strings.Contains(bar, app.Context.StatusHelp), "help missing at 40 cols: %q", bar)
		testassert.True(t, strings.Contains(bar, "u v2.1.0"), "upgrade entry must be prioritized over rules at 40 cols: %q", bar)
		testassert.False(t, strings.Contains(bar, "2.1.0-r1"), "rules entry must hide before upgrade at 40 cols: %q", bar)
	})
}

func TestRulesStatusHelpAndLocales(t *testing.T) {
	app := newUpgradeTestApp(t)
	found := false
	for _, group := range app.boardHelpGroups() {
		for _, entry := range group.Entries {
			if entry.Keys == "n" {
				found = true
				break
			}
		}
	}
	testassert.True(t, found, "key n must be listed in help")

	keys := []string{
		"rules_status.help_entry",
		"rules_status.keys_hint",
		"rules_status.no_changelog",
		"rules_status.result_current",
		"rules_status.result_dev",
		"rules_status.result_failed",
		"rules_status.result_failed_detail",
		"rules_status.result_failed_msg",
		"rules_status.result_installed",
		"rules_status.result_installed_files",
		"rules_status.result_kander_too_old",
		"rules_status.result_unreported",
		"rules_status.result_unsupported",
		"rules_status.result_unsupported_msg",
		"rules_status.section_changelog",
		"rules_status.section_hosts",
		"rules_status.status_entry",
		"rules_status.status_entry_short",
		"rules_status.title",
		"upgrade.rules_current",
		"upgrade.rules_failed",
		"upgrade.rules_updated",
		"upgrade.rules_updated_backed_up",
	}
	for _, lang := range []string{"en", "cn", "tw", "ja", "ko"} {
		config.BindConfigLanguage(&config.Config{Language: lang})
		for _, key := range keys {
			val := config.Text(key, "A", "B", "C", "D")
			testassert.True(t, val != "" && val != key, "missing translation for %s in %s: %q", key, lang, val)
		}
	}
	config.BindConfigLanguage(nil)
}

func TestRulesStatusHTTPClientAndVisual80And40(t *testing.T) {
	t.Setenv("KANDER_CLIENT_HOME", filepath.Join(t.TempDir(), "client"))
	config.BindConfigLanguage(&config.Config{Language: "cn"})
	t.Cleanup(func() { config.BindConfigLanguage(nil) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == api.RulesStatusRoute {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(sampleRulesStatus())
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	cli, err := client.New(srv.URL, "c-test-tui")
	testassert.NoErr(t, err)

	app := newUpgradeTestApp(t)
	app.Context = tuiPageContext()
	app.CheckRulesStatus = cli.RulesStatus
	app.startRulesStatusCheck()
	_, _ = (program{app: app}).Update(app.takePending()())

	testassert.True(t, app.rulesStatusBanner() != nil, "expected banner from fake HTTP server")

	for _, width := range []int{80, 40} {
		app.Width, app.Height = width, 20
		bar := ansi.Strip(app.renderStatusBar(themePalette("dark"), width, 1))
		testassert.True(t, displayWidth(bar) <= width, "status bar overflow at %d cols: %q", width, bar)
		t.Logf("STATUSBAR(%d): %s", width, bar)

		app.openRulesStatusDialog()
		_, dialog := app.renderRulesStatusDialog()
		plainDialog := ansi.Strip(dialog)
		testassert.True(t, strings.Contains(plainDialog, "2.1.0-r1"), "dialog missing version at %d cols", width)
		testassert.True(t, strings.Contains(plainDialog, "lab5900"), "dialog missing lab5900 at %d cols", width)
		testassert.True(t, strings.Contains(plainDialog, "lab3"), "dialog missing lab3 at %d cols", width)
		t.Logf("DIALOG(%d):\n%s", width, plainDialog)
		app.RulesStatusDialog = nil
	}
}
