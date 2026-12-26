package config

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func definitionBytes(t *testing.T, doc map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(doc)
	testassert.NoErr(t, err)
	return data
}

func TestValidateAgentDefinitionFileAcceptsMinimalDocument(t *testing.T) {
	_, dir := withTempAgentDir(t)
	def, issues := ValidateAgentDefinitionFile("mine", dir, definitionBytes(t, minimalExternalAgentDoc("mine")))
	testassert.Len(t, issues, 0)
	testassert.Eq(t, def.Name, "mine")
	testassert.Eq(t, def.DefinitionDir, dir)
}

func TestValidateAgentDefinitionFileReportsFields(t *testing.T) {
	_, dir := withTempAgentDir(t)
	cases := map[string]struct {
		mutate func(map[string]any)
		field  string
	}{
		"unknown field":  {func(d map[string]any) { d["bogus"] = 1 }, "bogus"},
		"bad path":       {func(d map[string]any) { d["path"] = "a/b" }, "path"},
		"schema version": {func(d map[string]any) { d["schema_version"] = 1 }, "schema_version"},
		"name mismatch":  {func(d map[string]any) { d["name"] = "other" }, "name"},
		"missing start":  {func(d map[string]any) { delete(d["args"].(map[string]any), "start") }, "args.start"},
		"bad env":        {func(d map[string]any) { d["env"] = map[string]string{"A": "{nope}"} }, "env.A"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			doc := minimalExternalAgentDoc("mine")
			tc.mutate(doc)
			_, issues := ValidateAgentDefinitionFile("mine", dir, definitionBytes(t, doc))
			testassert.True(t, len(issues) > 0, "no issues")
			found := false
			for _, issue := range issues {
				testassert.True(t, issue.Message != "", "empty message: %+v", issue)
				testassert.False(t, strings.Contains(issue.Message+issue.Detail, agentIssueSentinel), "sentinel leaked: %+v", issue)
				found = found || issue.Field == tc.field
			}
			testassert.True(t, found, "field %s not in %+v", tc.field, issues)
		})
	}
}

func TestValidateAgentDefinitionFileSyntaxAndSize(t *testing.T) {
	_, dir := withTempAgentDir(t)
	_, issues := ValidateAgentDefinitionFile("mine", dir, []byte("{not json"))
	testassert.Len(t, issues, 1)
	testassert.Eq(t, issues[0].Field, "")
	_, issues = ValidateAgentDefinitionFile("mine", dir, []byte(`{"schema_version":2} {}`))
	testassert.True(t, len(issues) > 0)
	_, issues = ValidateAgentDefinitionFile("mine", dir, []byte(strings.Repeat(" ", AgentDefinitionFileMaxBytes+1)))
	testassert.Len(t, issues, 1)
	testassert.Contains(t, issues[0].Message, "1 MiB")
}

func TestValidateAgentDefinitionFileIssuesAreLocaleIndependent(t *testing.T) {
	_, dir := withTempAgentDir(t)
	for _, lang := range []string{"en", "zh-CN", "ja"} {
		t.Run(lang, func(t *testing.T) {
			t.Setenv(EnvLang, lang)
			doc := minimalExternalAgentDoc("mine")
			doc["path"] = "a/b"
			_, issues := ValidateAgentDefinitionFile("mine", dir, definitionBytes(t, doc))
			testassert.Len(t, issues, 1)
			testassert.Eq(t, issues[0].Field, "path")
		})
	}
}

func TestSafeAgentFileName(t *testing.T) {
	for _, name := range []string{"codex", "my-agent_2", "a"} {
		testassert.True(t, SafeAgentFileName(name), name)
	}
	for _, name := range []string{"", "Codex", "../x", "a/b", `a\b`, "a.b", "nul", "con", "com1", "lpt9", "a\x00b", "a b", ".", "..", "-x", strings.Repeat("a", 65)} {
		testassert.False(t, SafeAgentFileName(name), "%q", name)
	}
}

func TestEmbeddedAgentJSONOnlyForBuiltins(t *testing.T) {
	data, ok := EmbeddedAgentJSON("codex")
	testassert.True(t, ok)
	testassert.Contains(t, string(data), `"name": "codex"`)
	for _, name := range []string{"nothere", "../index", "index", ""} {
		_, ok := EmbeddedAgentJSON(name)
		testassert.False(t, ok, name)
	}
}

func TestUserAgentDefinitionDirFollowsGlobalSource(t *testing.T) {
	share, dir := withTempAgentDir(t)
	root, got, err := UserAgentDefinitionDir()
	testassert.NoErr(t, err)
	testassert.Eq(t, root, share)
	testassert.Eq(t, got, dir)
}
