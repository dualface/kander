// Package i18n owns Kander's embedded message catalogs. Language selection stays
// with config; this package has no dependency on application configuration.
//
// Every language has one general catalog plus optional topic catalogs under
// locales/<topic>/<language>.json, so a feature can grow its own messages
// without pushing a shared catalog past the reviewable file ceiling.
package i18n

import (
	"embed"
	"fmt"

	goi18n "github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

//go:embed locales
var catalogs embed.FS

// catalogFiles are loaded into one bundle; the file's base name picks the language.
var catalogFiles = []string{
	"locales/tiers/en.json", "locales/tiers/zh-CN.json", "locales/tiers/ja.json",
	"locales/assessment/en.json", "locales/assessment/zh-CN.json", "locales/assessment/ja.json",
	"locales/rebind/en.json", "locales/rebind/zh-CN.json", "locales/rebind/ja.json",
	"locales/git-transport/en.json", "locales/git-transport/zh-CN.json", "locales/git-transport/ja.json",
	"locales/launchdiagnostics/en.json", "locales/launchdiagnostics/zh-CN.json", "locales/launchdiagnostics/ja.json",
	"locales/request/en.json", "locales/request/zh-CN.json", "locales/request/ja.json",
	"locales/reviewevidence/en.json", "locales/reviewevidence/zh-CN.json", "locales/reviewevidence/ja.json",
	"locales/decision/en.json", "locales/decision/zh-CN.json", "locales/decision/ja.json",
	"locales/residual/en.json", "locales/residual/zh-CN.json", "locales/residual/ja.json",
	"locales/mouse/en.json", "locales/mouse/zh-CN.json", "locales/mouse/ja.json",
	"locales/install/en.json", "locales/install/zh-CN.json", "locales/install/ja.json",
	"locales/envsnapshot/en.json", "locales/envsnapshot/zh-CN.json", "locales/envsnapshot/ja.json",
	"locales/doctor/en.json", "locales/doctor/zh-CN.json", "locales/doctor/ja.json",
	"locales/setup/en.json", "locales/setup/zh-CN.json", "locales/setup/ja.json",
	"locales/result/en.json", "locales/result/zh-CN.json", "locales/result/ja.json",
	"locales/actions/en.json", "locales/actions/zh-CN.json", "locales/actions/ja.json",
	"locales/en.json", "locales/zh-CN.json", "locales/ja.json",
	"locales/issue/en.json", "locales/issue/zh-CN.json", "locales/issue/ja.json",
	"locales/agentlanguage/en.json", "locales/agentlanguage/zh-CN.json", "locales/agentlanguage/ja.json",
	"locales/orchestrate/en.json", "locales/orchestrate/zh-CN.json", "locales/orchestrate/ja.json",
	"locales/chat/en.json", "locales/chat/zh-CN.json", "locales/chat/ja.json",
	"locales/agentstatus/en.json", "locales/agentstatus/zh-CN.json", "locales/agentstatus/ja.json",
	"locales/welcome/en.json", "locales/welcome/zh-CN.json", "locales/welcome/ja.json",
	"locales/terminal/en.json", "locales/terminal/zh-CN.json", "locales/terminal/ja.json",
	"locales/agent/en.json", "locales/agent/zh-CN.json", "locales/agent/ja.json",
	"locales/dialog/en.json", "locales/dialog/zh-CN.json", "locales/dialog/ja.json",
	"locales/detail/en.json", "locales/detail/zh-CN.json", "locales/detail/ja.json",
	"locales/check/en.json", "locales/check/zh-CN.json", "locales/check/ja.json",
	"locales/flow/en.json", "locales/flow/zh-CN.json", "locales/flow/ja.json",
	"locales/session/en.json", "locales/session/zh-CN.json", "locales/session/ja.json",
	"locales/reviewinterpretation/en.json", "locales/reviewinterpretation/zh-CN.json", "locales/reviewinterpretation/ja.json",
	"locales/pins/en.json", "locales/pins/zh-CN.json", "locales/pins/ja.json",
	"locales/reviewschema/en.json", "locales/reviewschema/zh-CN.json", "locales/reviewschema/ja.json",
	"locales/reviewbatch/en.json", "locales/reviewbatch/zh-CN.json", "locales/reviewbatch/ja.json",
	"locales/archive/en.json", "locales/archive/zh-CN.json", "locales/archive/ja.json",
	"locales/luvus/en.json", "locales/luvus/zh-CN.json", "locales/luvus/ja.json",
	"locales/herdrcore/en.json", "locales/herdrcore/zh-CN.json", "locales/herdrcore/ja.json",
	"locales/dsh/en.json", "locales/dsh/zh-CN.json", "locales/dsh/ja.json",
	"locales/report/en.json", "locales/report/zh-CN.json", "locales/report/ja.json",
	"locales/theme/en.json", "locales/theme/zh-CN.json", "locales/theme/ja.json",
	"locales/recovery/en.json", "locales/recovery/zh-CN.json", "locales/recovery/ja.json",
	"locales/rulesinjection/en.json", "locales/rulesinjection/zh-CN.json", "locales/rulesinjection/ja.json",
	"locales/uninstall/en.json", "locales/uninstall/zh-CN.json", "locales/uninstall/ja.json",
	"locales/server/en.json", "locales/server/zh-CN.json", "locales/server/ja.json",
	"locales/document/en.json", "locales/document/zh-CN.json", "locales/document/ja.json",
	"locales/integrationtarget/en.json", "locales/integrationtarget/zh-CN.json", "locales/integrationtarget/ja.json",
	"locales/refusal/en.json", "locales/refusal/zh-CN.json", "locales/refusal/ja.json",
	"locales/dispatchevidence/en.json", "locales/dispatchevidence/zh-CN.json", "locales/dispatchevidence/ja.json",
	"locales/jsonoutput/en.json", "locales/jsonoutput/zh-CN.json", "locales/jsonoutput/ja.json",
	"locales/forwardcompat/en.json", "locales/forwardcompat/zh-CN.json", "locales/forwardcompat/ja.json",
	"locales/evidencecleanup/en.json", "locales/evidencecleanup/zh-CN.json", "locales/evidencecleanup/ja.json",
	"locales/gc/en.json", "locales/gc/zh-CN.json", "locales/gc/ja.json",
	"locales/policy/en.json", "locales/policy/zh-CN.json", "locales/policy/ja.json",
	"locales/projectrules/en.json", "locales/projectrules/zh-CN.json", "locales/projectrules/ja.json",
	"locales/service/en.json", "locales/service/zh-CN.json", "locales/service/ja.json",
	"locales/host/en.json", "locales/host/zh-CN.json", "locales/host/ja.json",
	"locales/versionrefresh/en.json", "locales/versionrefresh/zh-CN.json", "locales/versionrefresh/ja.json",
	"locales/codemode/en.json", "locales/codemode/zh-CN.json", "locales/codemode/ja.json",
	"locales/reviewmode/en.json", "locales/reviewmode/zh-CN.json", "locales/reviewmode/ja.json",
	"locales/launchsignal/en.json", "locales/launchsignal/zh-CN.json", "locales/launchsignal/ja.json",
}

var localizers = loadLocalizers()

func loadLocalizers() map[string]*goi18n.Localizer {
	bundle := goi18n.NewBundle(language.SimplifiedChinese)
	for _, file := range catalogFiles {
		if _, err := bundle.LoadMessageFileFS(catalogs, file); err != nil {
			panic(fmt.Errorf("load embedded translations %s: %w", file, err))
		}
	}
	return map[string]*goi18n.Localizer{
		"cn": goi18n.NewLocalizer(bundle, "zh-CN"),
		"en": goi18n.NewLocalizer(bundle, "en"),
		"ja": goi18n.NewLocalizer(bundle, "ja"),
	}
}

// Text renders a message. cn remains the public Chinese language code; unknown
// languages fall back to Chinese. Arguments fill V0, V1, ... template variables.
// Missing IDs are returned verbatim so a catalog error cannot crash the CLI.
func Text(lang, id string, args ...any) string {
	if id == "" {
		return ""
	}
	localizer := localizers[lang]
	if localizer == nil {
		localizer = localizers["cn"]
	}
	var data map[string]any
	if len(args) > 0 {
		data = make(map[string]any, len(args))
		for index, value := range args {
			data[fmt.Sprintf("V%d", index)] = value
		}
	}
	text, err := localizer.Localize(&goi18n.LocalizeConfig{MessageID: id, TemplateData: data})
	if err != nil {
		return id
	}
	return text
}

// Has reports whether the catalog defines a message ID, so declarative
// definitions can reject a message ID that would render verbatim.
func Has(id string) bool {
	if id == "" {
		return false
	}
	_, err := localizers["en"].Localize(&goi18n.LocalizeConfig{MessageID: id})
	return err == nil
}
