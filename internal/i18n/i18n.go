package i18n

import (
	"embed"
	"encoding/json"
	"fmt"

	goi18n "github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

//go:embed locales
var catalogs embed.FS

var catalogFiles = []string{
	"locales/compact/en.json", "locales/compact/zh-CN.json", "locales/compact/zh-TW.json", "locales/compact/ja.json", "locales/compact/ko.json",
	"locales/legacygroup/en.json", "locales/legacygroup/zh-CN.json", "locales/legacygroup/zh-TW.json", "locales/legacygroup/ja.json", "locales/legacygroup/ko.json",
	"locales/tiers/en.json", "locales/tiers/zh-CN.json", "locales/tiers/zh-TW.json", "locales/tiers/ja.json", "locales/tiers/ko.json",
	"locales/assessment/en.json", "locales/assessment/zh-CN.json", "locales/assessment/zh-TW.json", "locales/assessment/ja.json", "locales/assessment/ko.json",
	"locales/project/en.json", "locales/project/zh-CN.json", "locales/project/zh-TW.json", "locales/project/ja.json", "locales/project/ko.json",
	"locales/rebind/en.json", "locales/rebind/zh-CN.json", "locales/rebind/zh-TW.json", "locales/rebind/ja.json", "locales/rebind/ko.json",
	"locales/git-transport/en.json", "locales/git-transport/zh-CN.json", "locales/git-transport/zh-TW.json", "locales/git-transport/ja.json", "locales/git-transport/ko.json",
	"locales/launchdiagnostics/en.json", "locales/launchdiagnostics/zh-CN.json", "locales/launchdiagnostics/zh-TW.json", "locales/launchdiagnostics/ja.json", "locales/launchdiagnostics/ko.json",
	"locales/request/en.json", "locales/request/zh-CN.json", "locales/request/zh-TW.json", "locales/request/ja.json", "locales/request/ko.json",
	"locales/reviewevidence/en.json", "locales/reviewevidence/zh-CN.json", "locales/reviewevidence/zh-TW.json", "locales/reviewevidence/ja.json", "locales/reviewevidence/ko.json",
	"locales/decision/en.json", "locales/decision/zh-CN.json", "locales/decision/zh-TW.json", "locales/decision/ja.json", "locales/decision/ko.json",
	"locales/residual/en.json", "locales/residual/zh-CN.json", "locales/residual/zh-TW.json", "locales/residual/ja.json", "locales/residual/ko.json",
	"locales/mouse/en.json", "locales/mouse/zh-CN.json", "locales/mouse/zh-TW.json", "locales/mouse/ja.json", "locales/mouse/ko.json",
	"locales/install/en.json", "locales/install/zh-CN.json", "locales/install/zh-TW.json", "locales/install/ja.json", "locales/install/ko.json",
	"locales/envsnapshot/en.json", "locales/envsnapshot/zh-CN.json", "locales/envsnapshot/zh-TW.json", "locales/envsnapshot/ja.json", "locales/envsnapshot/ko.json",
	"locales/doctor/en.json", "locales/doctor/zh-CN.json", "locales/doctor/zh-TW.json", "locales/doctor/ja.json", "locales/doctor/ko.json",
	"locales/setup/en.json", "locales/setup/zh-CN.json", "locales/setup/zh-TW.json", "locales/setup/ja.json", "locales/setup/ko.json",
	"locales/result/en.json", "locales/result/zh-CN.json", "locales/result/zh-TW.json", "locales/result/ja.json", "locales/result/ko.json",
	"locales/actions/en.json", "locales/actions/zh-CN.json", "locales/actions/zh-TW.json", "locales/actions/ja.json", "locales/actions/ko.json",
	"locales/en.json", "locales/zh-CN.json", "locales/zh-TW.json", "locales/ja.json", "locales/ko.json",
	"locales/issue/en.json", "locales/issue/zh-CN.json", "locales/issue/zh-TW.json", "locales/issue/ja.json", "locales/issue/ko.json",
	"locales/agentlanguage/en.json", "locales/agentlanguage/zh-CN.json", "locales/agentlanguage/zh-TW.json", "locales/agentlanguage/ja.json", "locales/agentlanguage/ko.json",
	"locales/chat/en.json", "locales/chat/zh-CN.json", "locales/chat/zh-TW.json", "locales/chat/ja.json", "locales/chat/ko.json",
	"locales/agentstatus/en.json", "locales/agentstatus/zh-CN.json", "locales/agentstatus/zh-TW.json", "locales/agentstatus/ja.json", "locales/agentstatus/ko.json",
	"locales/welcome/en.json", "locales/welcome/zh-CN.json", "locales/welcome/zh-TW.json", "locales/welcome/ja.json", "locales/welcome/ko.json",
	"locales/terminal/en.json", "locales/terminal/zh-CN.json", "locales/terminal/zh-TW.json", "locales/terminal/ja.json", "locales/terminal/ko.json",
	"locales/agent/en.json", "locales/agent/zh-CN.json", "locales/agent/zh-TW.json", "locales/agent/ja.json", "locales/agent/ko.json",
	"locales/dialog/en.json", "locales/dialog/zh-CN.json", "locales/dialog/zh-TW.json", "locales/dialog/ja.json", "locales/dialog/ko.json",
	"locales/detail/en.json", "locales/detail/zh-CN.json", "locales/detail/zh-TW.json", "locales/detail/ja.json", "locales/detail/ko.json",
	"locales/check/en.json", "locales/check/zh-CN.json", "locales/check/zh-TW.json", "locales/check/ja.json", "locales/check/ko.json",
	"locales/flow/en.json", "locales/flow/zh-CN.json", "locales/flow/zh-TW.json", "locales/flow/ja.json", "locales/flow/ko.json",
	"locales/session/en.json", "locales/session/zh-CN.json", "locales/session/zh-TW.json", "locales/session/ja.json", "locales/session/ko.json",
	"locales/reviewinterpretation/en.json", "locales/reviewinterpretation/zh-CN.json", "locales/reviewinterpretation/zh-TW.json", "locales/reviewinterpretation/ja.json", "locales/reviewinterpretation/ko.json",
	"locales/pins/en.json", "locales/pins/zh-CN.json", "locales/pins/zh-TW.json", "locales/pins/ja.json", "locales/pins/ko.json",
	"locales/reviewschema/en.json", "locales/reviewschema/zh-CN.json", "locales/reviewschema/zh-TW.json", "locales/reviewschema/ja.json", "locales/reviewschema/ko.json",
	"locales/reviewbatch/en.json", "locales/reviewbatch/zh-CN.json", "locales/reviewbatch/zh-TW.json", "locales/reviewbatch/ja.json", "locales/reviewbatch/ko.json",
	"locales/archive/en.json", "locales/archive/zh-CN.json", "locales/archive/zh-TW.json", "locales/archive/ja.json", "locales/archive/ko.json",
	"locales/luvus/en.json", "locales/luvus/zh-CN.json", "locales/luvus/zh-TW.json", "locales/luvus/ja.json", "locales/luvus/ko.json",
	"locales/herdrcore/en.json", "locales/herdrcore/zh-CN.json", "locales/herdrcore/zh-TW.json", "locales/herdrcore/ja.json", "locales/herdrcore/ko.json",
	"locales/dsh/en.json", "locales/dsh/zh-CN.json", "locales/dsh/zh-TW.json", "locales/dsh/ja.json", "locales/dsh/ko.json",
	"locales/report/en.json", "locales/report/zh-CN.json", "locales/report/zh-TW.json", "locales/report/ja.json", "locales/report/ko.json",
	"locales/theme/en.json", "locales/theme/zh-CN.json", "locales/theme/zh-TW.json", "locales/theme/ja.json", "locales/theme/ko.json",
	"locales/recovery/en.json", "locales/recovery/zh-CN.json", "locales/recovery/zh-TW.json", "locales/recovery/ja.json", "locales/recovery/ko.json",
	"locales/rulesinjection/en.json", "locales/rulesinjection/zh-CN.json", "locales/rulesinjection/zh-TW.json", "locales/rulesinjection/ja.json", "locales/rulesinjection/ko.json",
	"locales/uninstall/en.json", "locales/uninstall/zh-CN.json", "locales/uninstall/zh-TW.json", "locales/uninstall/ja.json", "locales/uninstall/ko.json",
	"locales/server/en.json", "locales/server/zh-CN.json", "locales/server/zh-TW.json", "locales/server/ja.json", "locales/server/ko.json",
	"locales/document/en.json", "locales/document/zh-CN.json", "locales/document/zh-TW.json", "locales/document/ja.json", "locales/document/ko.json",
	"locales/handoff/en.json", "locales/handoff/zh-CN.json", "locales/handoff/zh-TW.json", "locales/handoff/ja.json", "locales/handoff/ko.json",
	"locales/integrationtarget/en.json", "locales/integrationtarget/zh-CN.json", "locales/integrationtarget/zh-TW.json", "locales/integrationtarget/ja.json", "locales/integrationtarget/ko.json",
	"locales/refusal/en.json", "locales/refusal/zh-CN.json", "locales/refusal/zh-TW.json", "locales/refusal/ja.json", "locales/refusal/ko.json",
	"locales/jsonoutput/en.json", "locales/jsonoutput/zh-CN.json", "locales/jsonoutput/zh-TW.json", "locales/jsonoutput/ja.json", "locales/jsonoutput/ko.json",
	"locales/forwardcompat/en.json", "locales/forwardcompat/zh-CN.json", "locales/forwardcompat/zh-TW.json", "locales/forwardcompat/ja.json", "locales/forwardcompat/ko.json",
	"locales/evidencecleanup/en.json", "locales/evidencecleanup/zh-CN.json", "locales/evidencecleanup/zh-TW.json", "locales/evidencecleanup/ja.json", "locales/evidencecleanup/ko.json",
	"locales/gc/en.json", "locales/gc/zh-CN.json", "locales/gc/zh-TW.json", "locales/gc/ja.json", "locales/gc/ko.json",
	"locales/policy/en.json", "locales/policy/zh-CN.json", "locales/policy/zh-TW.json", "locales/policy/ja.json", "locales/policy/ko.json",
	"locales/projectrules/en.json", "locales/projectrules/zh-CN.json", "locales/projectrules/zh-TW.json", "locales/projectrules/ja.json", "locales/projectrules/ko.json",
	"locales/service/en.json", "locales/service/zh-CN.json", "locales/service/zh-TW.json", "locales/service/ja.json", "locales/service/ko.json",
	"locales/host/en.json", "locales/host/zh-CN.json", "locales/host/zh-TW.json", "locales/host/ja.json", "locales/host/ko.json",
	"locales/versionrefresh/en.json", "locales/versionrefresh/zh-CN.json", "locales/versionrefresh/zh-TW.json", "locales/versionrefresh/ja.json", "locales/versionrefresh/ko.json",
	"locales/codemode/en.json", "locales/codemode/zh-CN.json", "locales/codemode/zh-TW.json", "locales/codemode/ja.json", "locales/codemode/ko.json",
	"locales/reviewmode/en.json", "locales/reviewmode/zh-CN.json", "locales/reviewmode/zh-TW.json", "locales/reviewmode/ja.json", "locales/reviewmode/ko.json",
	"locales/launchsignal/en.json", "locales/launchsignal/zh-CN.json", "locales/launchsignal/zh-TW.json", "locales/launchsignal/ja.json", "locales/launchsignal/ko.json",
	"locales/hook/en.json", "locales/hook/zh-CN.json", "locales/hook/zh-TW.json", "locales/hook/ja.json", "locales/hook/ko.json",
	"locales/events/en.json", "locales/events/zh-CN.json", "locales/events/zh-TW.json", "locales/events/ja.json", "locales/events/ko.json",
	"locales/web/en.json", "locales/web/zh-CN.json", "locales/web/zh-TW.json", "locales/web/ja.json", "locales/web/ko.json",
	"locales/deliver/en.json", "locales/deliver/zh-CN.json", "locales/deliver/zh-TW.json", "locales/deliver/ja.json", "locales/deliver/ko.json",
	"locales/next/en.json", "locales/next/zh-CN.json", "locales/next/zh-TW.json", "locales/next/ja.json", "locales/next/ko.json",
	"locales/overview/en.json", "locales/overview/zh-CN.json", "locales/overview/zh-TW.json", "locales/overview/ja.json", "locales/overview/ko.json",
	"locales/migrate/en.json", "locales/migrate/zh-CN.json", "locales/migrate/zh-TW.json", "locales/migrate/ja.json", "locales/migrate/ko.json",
	"locales/upgrade/en.json", "locales/upgrade/zh-CN.json", "locales/upgrade/zh-TW.json", "locales/upgrade/ja.json", "locales/upgrade/ko.json",
	"locales/rulesstatus/en.json", "locales/rulesstatus/zh-CN.json", "locales/rulesstatus/zh-TW.json", "locales/rulesstatus/ja.json", "locales/rulesstatus/ko.json",
	"locales/whatsnew/en.json", "locales/whatsnew/zh-CN.json", "locales/whatsnew/zh-TW.json", "locales/whatsnew/ja.json", "locales/whatsnew/ko.json",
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
		"tw": goi18n.NewLocalizer(bundle, "zh-TW"),
		"en": goi18n.NewLocalizer(bundle, "en"),
		"ja": goi18n.NewLocalizer(bundle, "ja"),
		"ko": goi18n.NewLocalizer(bundle, "ko"),
	}
}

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

func Messages(dir, lang string) (map[string]string, error) {
	file := lang
	switch lang {
	case "cn":
		file = "zh-CN"
	case "tw":
		file = "zh-TW"
	}
	data, err := catalogs.ReadFile("locales/" + dir + "/" + file + ".json")
	if err != nil {
		return nil, err
	}
	messages := map[string]string{}
	if err := json.Unmarshal(data, &messages); err != nil {
		return nil, fmt.Errorf("decode %s catalog %s: %w", dir, file, err)
	}
	return messages, nil
}

func Has(id string) bool {
	if id == "" {
		return false
	}
	_, err := localizers["en"].Localize(&goi18n.LocalizeConfig{MessageID: id})
	return err == nil
}
