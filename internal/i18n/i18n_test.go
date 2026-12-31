package i18n

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"text/template"
)

var argumentPattern = regexp.MustCompile(`\.V([0-9]+)`)

var testCatalogFiles = []string{
	"locales/tiers/%s.json",
	"locales/compact/%s.json",
	"locales/legacygroup/%s.json",
	"locales/assessment/%s.json",
	"locales/project/%s.json",
	"locales/rebind/%s.json",
	"locales/git-transport/%s.json",
	"locales/launchdiagnostics/%s.json",
	"locales/request/%s.json",
	"locales/residual/%s.json",
	"locales/reviewevidence/%s.json",
	"locales/install/%s.json",
	"locales/envsnapshot/%s.json",
	"locales/mouse/%s.json",
	"locales/doctor/%s.json",
	"locales/setup/%s.json",
	"locales/%s.json",
	"locales/issue/%s.json",
	"locales/agentlanguage/%s.json",
	"locales/chat/%s.json",
	"locales/agentstatus/%s.json",
	"locales/welcome/%s.json",
	"locales/terminal/%s.json",
	"locales/agent/%s.json",
	"locales/detail/%s.json",
	"locales/actions/%s.json",
	"locales/result/%s.json",
	"locales/dialog/%s.json",
	"locales/check/%s.json",
	"locales/flow/%s.json",
	"locales/session/%s.json",
	"locales/reviewinterpretation/%s.json",
	"locales/reviewschema/%s.json",
	"locales/reviewbatch/%s.json",
	"locales/pins/%s.json",
	"locales/archive/%s.json",
	"locales/luvus/%s.json",
	"locales/herdrcore/%s.json",
	"locales/dsh/%s.json",
	"locales/report/%s.json",
	"locales/theme/%s.json",
	"locales/recovery/%s.json",
	"locales/rulesinjection/%s.json",
	"locales/uninstall/%s.json",
	"locales/server/%s.json",
	"locales/decision/%s.json",
	"locales/document/%s.json",
	"locales/handoff/%s.json",
	"locales/integrationtarget/%s.json",
	"locales/refusal/%s.json",
	"locales/jsonoutput/%s.json",
	"locales/forwardcompat/%s.json",
	"locales/evidencecleanup/%s.json",
	"locales/gc/%s.json",
	"locales/policy/%s.json",
	"locales/projectrules/%s.json",
	"locales/service/%s.json",
	"locales/host/%s.json",
	"locales/versionrefresh/%s.json",
	"locales/codemode/%s.json",
	"locales/reviewmode/%s.json",
	"locales/launchsignal/%s.json",
	"locales/hook/%s.json",
	"locales/events/%s.json",
	"locales/web/%s.json",
	"locales/deliver/%s.json",
	"locales/next/%s.json",
	"locales/overview/%s.json",
	"locales/migrate/%s.json",
	"locales/upgrade/%s.json",
	"locales/rulesstatus/%s.json",
	"locales/whatsnew/%s.json",
}

func readCatalog(t *testing.T, name string) map[string]string {
	t.Helper()
	messages := map[string]string{}
	for _, format := range testCatalogFiles {
		path := fmt.Sprintf(format, name)
		data, err := catalogs.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var fileMessages map[string]string
		if err := json.Unmarshal(data, &fileMessages); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for id, message := range fileMessages {
			if _, duplicate := messages[id]; duplicate {
				t.Fatalf("duplicate message id %s in %s", id, path)
			}
			messages[id] = message
		}
	}
	return messages
}

func arguments(message string) map[string]bool {
	out := map[string]bool{}
	for _, match := range argumentPattern.FindAllStringSubmatch(message, -1) {
		out[match[1]] = true
	}
	return out
}

func TestCatalogs(t *testing.T) {
	en, cn, tw, ja, ko := readCatalog(t, "en"), readCatalog(t, "zh-CN"), readCatalog(t, "zh-TW"), readCatalog(t, "ja"), readCatalog(t, "ko")
	catalogs := map[string]map[string]string{"en": en, "cn": cn, "tw": tw, "ja": ja, "ko": ko}
	if len(en) != len(cn) || len(en) != len(tw) || len(en) != len(ja) || len(en) != len(ko) {
		t.Fatalf("catalog sizes differ: en=%d cn=%d tw=%d ja=%d ko=%d", len(en), len(cn), len(tw), len(ja), len(ko))
	}
	for id, english := range en {
		for lang, catalog := range catalogs {
			message, ok := catalog[id]
			if !ok {
				t.Errorf("%s translation missing: %s", lang, id)
				continue
			}
			if !reflect.DeepEqual(arguments(english), arguments(message)) {
				t.Errorf("argument mismatch: %s/%s", lang, id)
			}
			if message == "" {
				t.Errorf("empty translation: %s/%s", lang, id)
			}
			if _, err := template.New(id).Parse(message); err != nil {
				t.Errorf("%s/%s: %v", lang, id, err)
			}
		}
	}
}

func TestReviewEvidenceCatalogKeys(t *testing.T) {
	for _, lang := range []string{"en", "zh-CN", "zh-TW", "ja", "ko"} {
		messages := readCatalog(t, lang)
		if _, ok := messages["review.evidence_metadata_unavailable"]; ok {
			t.Errorf("%s retains the removed diff metadata message", lang)
		}
		if _, ok := messages["review.git_inspection_unavailable"]; ok {
			t.Errorf("%s retains the removed reviewer refusal message", lang)
		}
	}
}

func TestBoardDocumentGateMessagesOmitSizeLabels(t *testing.T) {
	checks := []struct {
		key  string
		want string
	}{
		{key: "board.cannot_read_large_task_report_md", want: "report.md"},
		{key: "board.complete_report_md_before_moving_a_large_task_to", want: "report.md"},
		{key: "board.complete_the_summary_before_moving_a_small_task_to", want: "SUMMARY"},
		{key: "board.large_task_report_md_is_not_valid_utf_8", want: "report.md"},
	}
	forbidden := []string{"large", "Large", "small", "Small", "大任务", "小任务", "大任務", "小任務", "大規模", "小規模", "대규모", "소규모"}
	for _, lang := range []string{"en", "zh-CN", "zh-TW", "ja", "ko"} {
		messages := readCatalog(t, lang)
		for _, tc := range checks {
			msg := messages[tc.key]
			if !strings.Contains(msg, tc.want) {
				t.Errorf("%s/%s = %q, want substring %q", lang, tc.key, msg, tc.want)
			}
			for _, bad := range forbidden {
				if strings.Contains(msg, bad) {
					t.Errorf("%s/%s = %q, must not contain size label %q", lang, tc.key, msg, bad)
				}
			}
		}
	}
}

func TestLaunchPromptsDoNotInlineDeliveryPolicy(t *testing.T) {
	message, err := os.ReadFile(filepath.Join("..", "..", "rules", "templates", "prompt", "start.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(message), "Delivery Self-Check") || strings.Contains(string(message), "KANDER-CODE-RULES.md") {
		t.Fatalf("the start prompt duplicates policy from the rules file: %s", message)
	}
}

func TestDialogTopicKeysMatch(t *testing.T) {
	keys := func(lang string) map[string]struct{} {
		data, err := catalogs.ReadFile("locales/dialog/" + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var messages map[string]string
		if err := json.Unmarshal(data, &messages); err != nil {
			t.Fatal(err)
		}
		out := map[string]struct{}{}
		for id := range messages {
			out[id] = struct{}{}
		}
		return out
	}
	en, cn, tw, ja, ko := keys("en"), keys("zh-CN"), keys("zh-TW"), keys("ja"), keys("ko")
	if !reflect.DeepEqual(en, cn) || !reflect.DeepEqual(en, tw) || !reflect.DeepEqual(en, ja) || !reflect.DeepEqual(en, ko) {
		t.Fatalf("dialog topic keys differ: en=%d cn=%d tw=%d ja=%d ko=%d", len(en), len(cn), len(tw), len(ja), len(ko))
	}
}

func TestText(t *testing.T) {
	for _, tc := range []struct {
		lang, id string
		args     []any
		want     string
	}{
		{"en", "cli.error_unknown_command", []any{"demo"}, "unknown command demo"},
		{"cn", "cli.error_unknown_command", []any{"demo"}, "未知命令 demo"},
		{"tw", "cli.error_unknown_command", []any{"demo"}, "未知命令 demo"},
		{"ja", "cli.error_unknown_command", []any{"demo"}, "未知のコマンド demo"},
		{"ko", "cli.error_unknown_command", []any{"demo"}, "알 수 없는 명령 demo"},
		{"unknown", "cli.error_unknown_command", []any{"demo"}, "未知命令 demo"},
		{"en", "config.unknown_task_scale", []any{"a\"b"}, "unknown task scale: \"a\\\"b\""},
		{"cn", "install.rule_replace_missing", []any{"{{.V9}} <&>"}, "规则文件已不存在: {{.V9}} <&>"},
		{"en", "missing.id", nil, "missing.id"},
		{"en", "", nil, ""},
	} {
		if got := Text(tc.lang, tc.id, tc.args...); got != tc.want {
			t.Errorf("%s/%s = %q, want %q", tc.lang, tc.id, got, tc.want)
		}
	}
}

func TestCatalogCallSites(t *testing.T) {
	messages := readCatalog(t, "en")
	files := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		if f.Name.Name == "i18n" {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			offset := 0
			name := ""
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				name = fun.Name
			case *ast.SelectorExpr:
				qualifier, ok := fun.X.(*ast.Ident)
				if !ok {
					return true
				}
				if qualifier.Name != "config" && qualifier.Name != "i18n" && qualifier.Name != "command" && !(f.Name.Name == "remote" && fun.Sel.Name == "transportFailure") {
					return true
				}
				name = fun.Sel.Name
				if qualifier.Name == "i18n" {
					offset = 1
				}
			}
			prefixes := []string{""}
			switch name {
			case "transportFailure", "localGitFailure", "integrationFailure", "RefusalText":
				if f.Name.Name != "remote" {
					return true
				}
				switch name {
				case "transportFailure":
					prefixes = []string{"remote.", "remote.local_"}
				case "localGitFailure":
					prefixes = []string{"remote.local_"}
				case "RefusalText":
					prefixes = []string{"remote.local_execution."}
				}
			case "Text", "t", "text", "Usage", "launchError", "launchPaneError", "notifyError", "probeError", "takeoverError", "windowError", "kanbanError", "configErrorf":
			case "newGate", "wrapFS", "configErrorfWrap":
				offset = 1
			default:
				return true
			}
			if len(call.Args) <= offset {
				return true
			}
			literal, ok := call.Args[offset].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			id, _ := strconv.Unquote(literal.Value)
			if id == "" {
				return true
			}
			for _, prefix := range prefixes {
				key := prefix + id
				message, ok := messages[key]
				if !ok {
					t.Errorf("%s: unknown message %q", files.Position(call.Pos()), key)
					continue
				}
				expected := len(arguments(message))
				actual := len(call.Args) - offset - 1
				if expected != actual {
					t.Errorf("%s: %s takes %d arguments, got %d", files.Position(call.Pos()), key, expected, actual)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCatalogsOnlyRecommendSupportedTaskCommands(t *testing.T) {
	for _, lang := range []string{"en", "zh-CN", "zh-TW", "ja", "ko"} {
		messages := readCatalog(t, lang)
		for _, retired := range []string{"config.orchestrator_agent", "config.orchestrator_model", "review.schema.extend-plan.add_members", "review.schema.disposition.authorization", "deliver.task_group_member", "remote.rebind_yes_requires_rebind", "remote.rebind_server_old"} {
			if _, found := messages[retired]; found {
				t.Errorf("%s retains %s", lang, retired)
			}
		}
		for key, message := range messages {
			for _, fragment := range []string{"kander coordinator", "kander dispatch", "kander orchestrate", "kander group ", "--kind sync", "--kind wrap-up", "--kind fix", "snippets/execute-group-member.md", "add_members", "kander policy", "kander events", "kander server projects", "--rebind"} {
				if strings.Contains(message, fragment) {
					t.Errorf("%s %s still recommends %q", lang, key, fragment)
				}
			}
		}
		for _, key := range []string{"remote.local_takeover_source_missing", "remote.takeover_source_missing", "launch.start_unfinished_stopped"} {
			if !strings.Contains(messages[key], "--base") {
				t.Errorf("%s %s omits the single-task baseline", lang, key)
			}
		}
	}
}
