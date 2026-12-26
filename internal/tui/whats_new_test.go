package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func newWhatsNewTestApp(t *testing.T, rec remote.HostRecord) *App {
	t.Helper()
	app := newApp(false, 5, tuiPageContext(), nil, nil, "dark", 3, nil, nil)
	app.Width = 100
	app.Height = 30
	app.whatsNewAutoArmed = true
	app.ReadHostRecord = func() (remote.HostRecord, error) {
		return rec, nil
	}
	return app
}

func upgradeHostRecord() remote.HostRecord {
	return remote.HostRecord{
		Schema: 1,
		V1Imports: []remote.V1ImportRecord{
			{BoardPath: "/tmp/demo/kanban", Status: remote.V1ImportStatusImported},
		},
	}
}

func TestWhatsNewOpensAfterSuccessfulImportClose(t *testing.T) {
	rec := remote.HostRecord{Schema: 1}
	app := newWhatsNewTestApp(t, rec)
	app.remoteSession = &remote.Session{}

	dialog := &importPromptDialog{
		confirmDialog: confirmDialog{sequence: 1, phase: confirmFinished, failed: false},
	}
	app.ImportPrompt = dialog
	app.ReadHostRecord = func() (remote.HostRecord, error) {
		return upgradeHostRecord(), nil
	}

	app.HandleKey("enter")
	testassert.Nil(t, app.ImportPrompt)
	testassert.NotNil(t, app.WhatsNew, "What's new must open immediately after closing successful import completion")
	testassert.False(t, app.shouldShowWelcome(), "welcome overlay must stay hidden while What's new is open")
}

func TestWhatsNewOpensAfterAsyncInspectNoPrompt(t *testing.T) {
	t.Run("imported record", func(t *testing.T) {
		app := newWhatsNewTestApp(t, upgradeHostRecord())
		app.startImportInspect("/tmp/demo")
		app.maybeOpenWhatsNew()
		testassert.Nil(t, app.WhatsNew, "must not open while import inspect is queued")

		cmd := app.takeImportInspect()
		testassert.NotNil(t, cmd)
		app.maybeOpenWhatsNew()
		testassert.Nil(t, app.WhatsNew, "must not open while import inspect is in flight")

		app.applyImportInspect(importInspectResult{
			seq:      app.importInspectSeq,
			decision: menu.AutoImportDecision{Status: menu.AutoImportNone},
		})
		testassert.NotNil(t, app.WhatsNew, "must open once import inspect finishes with no prompt")
	})

	t.Run("guided timestamp", func(t *testing.T) {
		rec := remote.HostRecord{Schema: 1, V1MigrationGuidedAt: "2026-12-25T10:00:00Z"}
		app := newWhatsNewTestApp(t, rec)
		app.applyImportInspect(importInspectResult{
			seq:      app.importInspectSeq,
			decision: menu.AutoImportDecision{Status: menu.AutoImportAlreadyImported},
		})
		testassert.NotNil(t, app.WhatsNew, "v1_migration_guided_at user must see What's new")
	})

	t.Run("upgraded_from prerelease", func(t *testing.T) {
		rec := remote.HostRecord{Schema: 1, UpgradedFrom: "2.0.0-rc.5"}
		app := newWhatsNewTestApp(t, rec)
		app.applyImportInspect(importInspectResult{
			seq:      app.importInspectSeq,
			decision: menu.AutoImportDecision{Status: menu.AutoImportNone},
		})
		testassert.NotNil(t, app.WhatsNew, "upgraded_from user must see What's new")
	})

	t.Run("blocked on bound project opens after close", func(t *testing.T) {
		app := newWhatsNewTestApp(t, upgradeHostRecord())
		app.remoteSession = &remote.Session{}
		app.applyImportInspect(importInspectResult{
			seq: app.importInspectSeq,
			decision: menu.AutoImportDecision{
				Status: menu.AutoImportBlocked,
				Reason: "active cards",
			},
		})
		testassert.NotNil(t, app.ImportPrompt)
		testassert.Nil(t, app.WhatsNew)

		app.HandleKey("enter")
		testassert.Nil(t, app.ImportPrompt)
		testassert.NotNil(t, app.WhatsNew, "closing blocked import prompt on bound project must open What's new")
	})
}

func TestWhatsNewSuppressedOnImportSkipDismissFailureAndNonUpgrade(t *testing.T) {
	for _, key := range []string{"n", "esc", "x"} {
		t.Run("import_"+key, func(t *testing.T) {
			origRecord := recordAutoImport
			recordAutoImport = func(menu.AutoImportRecordOptions) error { return nil }
			t.Cleanup(func() { recordAutoImport = origRecord })

			app := newWhatsNewTestApp(t, upgradeHostRecord())
			app.remoteSession = &remote.Session{}
			app.openImportPrompt(menu.AutoImportDecision{
				Status:   menu.AutoImportNeeded,
				BoardDir: "/tmp/demo/kanban",
				Plan:     &menu.AutoImportPlan{BoardDir: "/tmp/demo/kanban"},
			}, false)

			app.HandleKey(key)
			testassert.Nil(t, app.ImportPrompt)
			testassert.Nil(t, app.WhatsNew, "skip/dismiss must suppress What's new for this run")

			app.openHelp()
			app.HandleKey("esc")
			testassert.Nil(t, app.WhatsNew, "suppressed What's new must stay hidden after other overlays close")
		})
	}

	t.Run("import_failed", func(t *testing.T) {
		app := newWhatsNewTestApp(t, upgradeHostRecord())
		app.remoteSession = &remote.Session{}
		app.ImportPrompt = &importPromptDialog{
			confirmDialog: confirmDialog{sequence: 1, phase: confirmFinished, failed: true},
		}
		app.HandleKey("enter")
		testassert.Nil(t, app.ImportPrompt)
		testassert.Nil(t, app.WhatsNew, "import failure must suppress What's new for this run")
	})

	t.Run("fresh_install_not_upgrade_user", func(t *testing.T) {
		app := newWhatsNewTestApp(t, remote.HostRecord{Schema: 1})
		app.applyImportInspect(importInspectResult{
			seq:      app.importInspectSeq,
			decision: menu.AutoImportDecision{Status: menu.AutoImportNone},
		})
		testassert.Nil(t, app.WhatsNew, "non-upgrade user must not see auto What's new")
	})

	t.Run("already_dismissed", func(t *testing.T) {
		rec := upgradeHostRecord()
		rec.WhatsNewDismissed = whatsNewVersion
		app := newWhatsNewTestApp(t, rec)
		app.applyImportInspect(importInspectResult{
			seq:      app.importInspectSeq,
			decision: menu.AutoImportDecision{Status: menu.AutoImportNone},
		})
		testassert.Nil(t, app.WhatsNew, "dismissed user must not see auto What's new")
	})
}

func TestWhatsNewWaitsForOtherOverlaysAndShowsOncePerRun(t *testing.T) {
	app := newWhatsNewTestApp(t, upgradeHostRecord())
	app.openHelp()

	app.applyImportInspect(importInspectResult{
		seq:      app.importInspectSeq,
		decision: menu.AutoImportDecision{Status: menu.AutoImportNone},
	})
	testassert.Nil(t, app.WhatsNew, "must wait while Help is open")

	app.HandleKey("esc")
	testassert.False(t, app.Help)
	testassert.NotNil(t, app.WhatsNew, "must open once blocking overlay closes")

	app.HandleKey("esc")
	testassert.Nil(t, app.WhatsNew)

	app.openHelp()
	app.HandleKey("esc")
	testassert.Nil(t, app.WhatsNew, "must not re-open in the same run after being closed")
}

func TestWhatsNewKeysMouseDismissAndManualOpen(t *testing.T) {
	t.Run("enter_esc_and_other_keys", func(t *testing.T) {
		dismissed := false
		app := newWhatsNewTestApp(t, remote.HostRecord{Schema: 1})
		app.DismissWhatsNew = func(string) error {
			dismissed = true
			return nil
		}

		app.HandleKey("w")
		testassert.NotNil(t, app.WhatsNew, "w must open What's new even for non-upgrade user")

		for _, ignored := range []string{"q", "?", "w", "a", "o", "u", "n"} {
			app.HandleKey(ignored)
			testassert.NotNil(t, app.WhatsNew, "key %q must not close What's new", ignored)
		}

		app.HandleKey("enter")
		testassert.Nil(t, app.WhatsNew)
		testassert.False(t, dismissed, "enter must not record dismissed")

		app.HandleKey("w")
		testassert.NotNil(t, app.WhatsNew)
		app.HandleKey("esc")
		testassert.Nil(t, app.WhatsNew)
		testassert.False(t, dismissed, "esc must not record dismissed")
	})

	t.Run("outside_click_closes_without_dismiss", func(t *testing.T) {
		dismissed := false
		app := newWhatsNewTestApp(t, remote.HostRecord{Schema: 1})
		app.DismissWhatsNew = func(string) error {
			dismissed = true
			return nil
		}
		app.openWhatsNew()
		box, _ := app.renderWhatsNew()

		app.HandleMouse(box.X+1, box.Y+1, mouseBtn1Clicked)
		testassert.NotNil(t, app.WhatsNew, "click inside must not close")

		app.HandleMouse(0, 0, mouseBtn1Clicked)
		testassert.Nil(t, app.WhatsNew, "click outside must close like Esc")
		testassert.False(t, dismissed, "outside click must not record dismissed")
	})

	t.Run("x_dismisses_and_persists", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("KANDER_CLIENT_HOME", home)
		testassert.NoErr(t, remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
			r.V1MigrationGuidedAt = "2026-12-25T10:00:00Z"
			return nil
		}))

		app := newApp(false, 5, tuiPageContext(), nil, nil, "dark", 3, nil, nil)
		app.Width = 100
		app.Height = 30
		app.whatsNewAutoArmed = true
		app.maybeOpenWhatsNew()
		testassert.NotNil(t, app.WhatsNew)

		app.HandleKey("x")
		testassert.Nil(t, app.WhatsNew)
		testassert.Eq(t, app.CopyNotice, "", "successful dismiss must not show error notice")

		rec, err := remote.ReadHostRecord(home)
		testassert.NoErr(t, err)
		testassert.Eq(t, rec.WhatsNewDismissed, whatsNewVersion)

		nextApp := newApp(false, 5, tuiPageContext(), nil, nil, "dark", 3, nil, nil)
		nextApp.whatsNewAutoArmed = true
		nextApp.maybeOpenWhatsNew()
		testassert.Nil(t, nextApp.WhatsNew, "subsequent launch must not auto-open after x")

		nextApp.HandleKey("w")
		testassert.NotNil(t, nextApp.WhatsNew, "w must still open after x")
	})

	t.Run("upgraded_from_reopens_after_enter_esc_and_stays_dismissed_across_upgrades", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("KANDER_CLIENT_HOME", home)
		testassert.NoErr(t, remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
			r.Version = "2.0.0-rc.5"
			r.SetVersion("2.0.0-rc.6")
			return nil
		}))

		for _, key := range []string{"enter", "esc"} {
			app := newApp(false, 5, tuiPageContext(), nil, nil, "dark", 3, nil, nil)
			app.Width = 100
			app.Height = 30
			app.whatsNewAutoArmed = true
			app.maybeOpenWhatsNew()
			testassert.NotNil(t, app.WhatsNew, "upgraded_from must auto-open before %s", key)
			app.HandleKey(key)
			testassert.Nil(t, app.WhatsNew)
		}

		app := newApp(false, 5, tuiPageContext(), nil, nil, "dark", 3, nil, nil)
		app.Width = 100
		app.Height = 30
		app.whatsNewAutoArmed = true
		app.maybeOpenWhatsNew()
		testassert.NotNil(t, app.WhatsNew, "must still auto-open after enter/esc closes")
		app.HandleKey("x")
		testassert.Nil(t, app.WhatsNew)

		testassert.NoErr(t, remote.RecordHostVersion(home, "2.0.0-rc.7"))
		testassert.NoErr(t, remote.RecordHostVersion(home, "2.0.0"))

		afterUpgrade := newApp(false, 5, tuiPageContext(), nil, nil, "dark", 3, nil, nil)
		afterUpgrade.Width = 100
		afterUpgrade.Height = 30
		afterUpgrade.whatsNewAutoArmed = true
		afterUpgrade.maybeOpenWhatsNew()
		testassert.Nil(t, afterUpgrade.WhatsNew, "dismissed user must not see What's new again after upgrading to newer rc or 2.0.0")
	})

	t.Run("x_write_failure_closes_and_shows_status_error", func(t *testing.T) {
		app := newWhatsNewTestApp(t, upgradeHostRecord())
		app.DismissWhatsNew = func(string) error {
			return errors.New("disk full")
		}
		app.openWhatsNew()
		app.HandleKey("x")
		testassert.Nil(t, app.WhatsNew, "dialog must close even if recording fails")
		testassert.Contains(t, app.CopyNotice, "disk full")
		rendered := ansi.Strip(app.View())
		testassert.Contains(t, rendered, "disk full")
	})

	t.Run("w_opens_over_empty_board_welcome", func(t *testing.T) {
		app := newWhatsNewTestApp(t, remote.HostRecord{Schema: 1})
		testassert.True(t, app.shouldShowWelcome())
		app.HandleKey("w")
		testassert.NotNil(t, app.WhatsNew)
		testassert.False(t, app.shouldShowWelcome())
	})
}

func TestWhatsNewThreeLanguagesFit100x30AndNarrowScrolls(t *testing.T) {
	preserveLanguageSelection(t)

	cases := []struct {
		lang     string
		docLink  string
		mustHave []string
	}{
		{
			lang:    "cn",
			docLink: "https://github.com/dualface/kander/blob/main/docs/whats-new-2.0-cn.md",
			mustHave: []string{
				"2.0 改用后台服务保存看板，新增跨项目总览、多机执行和任务自动接力。",
				"自动接力",
				"跨项目总览",
				"Web 看板",
				"多机执行",
				"模型路由与审查",
				"相比 1.x 的主要变化",
				"Enter/Esc",
				"x",
			},
		},
		{
			lang:    "tw",
			docLink: "https://github.com/dualface/kander/blob/main/docs/whats-new-2.0-tw.md",
			mustHave: []string{
				"2.0 改用背景服務儲存看板，新增跨專案總覽、多機執行與任務自動接力。",
				"自動接力",
				"跨專案總覽",
				"Web 看板",
				"多機執行",
				"模型路由與審查",
				"相比 1.x 的主要變化",
				"Enter/Esc",
				"x",
			},
		},
		{
			lang:    "en",
			docLink: "https://github.com/dualface/kander/blob/main/docs/whats-new-2.0.md",
			mustHave: []string{
				"Kander 2.0 moves boards to a background server",
				"Automatic handoff",
				"kander web",
				"Changes from 1.x",
				"Enter/Esc",
				"x",
			},
		},
		{
			lang:    "ja",
			docLink: "https://github.com/dualface/kander/blob/main/docs/whats-new-2.0-ja.md",
			mustHave: []string{
				"Kander 2.0：ボードをサーバー管理へ移行し",
				"自動リレー",
				"kander web",
				"1.x からの主な変更点",
				"Enter/Esc",
				"x",
			},
		},
		{
			lang:    "ko",
			docLink: "https://github.com/dualface/kander/blob/main/docs/whats-new-2.0-ko.md",
			mustHave: []string{
				"Kander 2.0은 보드를 서버로 옮기고 프로젝트 통합, 멀티 호스트, 자동 이어받기를 지원합니다.",
				"자동 이어받기",
				"kander web",
				"1.x와의 주요 차이점",
				"Enter/Esc",
				"x",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			config.BindConfigLanguage(&config.Config{Language: tc.lang})
			app := newWhatsNewTestApp(t, remote.HostRecord{Schema: 1})
			app.Width = 100
			app.Height = 30
			app.openWhatsNew()
			_, rendered := app.renderWhatsNew()
			plain := ansi.Strip(rendered)

			testassert.True(t, app.WhatsNew.view.TotalLineCount() <= app.WhatsNew.view.Height,
				"lang %s must fit 100x30 without scrolling: total=%d height=%d",
				tc.lang, app.WhatsNew.view.TotalLineCount(), app.WhatsNew.view.Height)

			for _, want := range tc.mustHave {
				testassert.Contains(t, plain, want)
			}
			testassert.Contains(t, plain, tc.docLink)

			app.Width = 56
			app.Height = 16
			_, _ = app.renderWhatsNew()
			testassert.True(t, app.WhatsNew.view.TotalLineCount() > app.WhatsNew.view.Height,
				"lang %s should scroll on 56x16: total=%d height=%d",
				tc.lang, app.WhatsNew.view.TotalLineCount(), app.WhatsNew.view.Height)

			app.HandleKey("down")
			testassert.True(t, app.WhatsNew.view.YOffset > 0, "down must scroll")
			app.HandleKey("home")
			testassert.Eq(t, app.WhatsNew.view.YOffset, 0, "home must return to top")
			app.HandleKey("end")
			testassert.True(t, app.WhatsNew.view.YOffset > 0, "end must scroll to bottom")
		})
	}
}

func TestWhatsNewListedInHelp(t *testing.T) {
	preserveLanguageSelection(t)

	for _, lang := range []string{"cn", "tw", "en", "ja", "ko"} {
		config.BindConfigLanguage(&config.Config{Language: lang})
		app := newWhatsNewTestApp(t, remote.HostRecord{Schema: 1})
		groups := app.boardHelpGroups()
		found := false
		for _, entry := range groups[0].Entries {
			if entry.Keys == "w" && strings.TrimSpace(entry.Desc) != "" {
				found = true
				break
			}
		}
		testassert.True(t, found, "help must list w for lang %s", lang)
	}
}

func TestWhatsNewDoesNotBlockBackgroundInspectContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app := newWhatsNewTestApp(t, upgradeHostRecord())
	app.importInspectCancel = cancel
	_ = ctx
	app.maybeOpenWhatsNew()
	testassert.Nil(t, app.WhatsNew, "in-flight inspect cancel must defer What's new")
}
