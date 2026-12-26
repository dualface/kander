package config

import (
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestProjectIDValidationAndFallback(t *testing.T) {
	for raw, ok := range map[any]bool{"p-0123456789abcdef": true, "": true, "p-0123456789ABCDEF": false, "p-123": false, 7: false} {
		project, err := validateProject(map[string]any{"name": "golf", "id": raw, "later": true})
		testassert.Eq(t, err == nil, ok, "%v: %v", raw, err)
		if ok {
			testassert.Eq(t, project, Project{Name: "golf", ID: raw.(string)})
		}
	}
	testassert.Eq(t, EffectiveProjectID(nil), "")
	testassert.Eq(t, EffectiveProjectID(&Config{}), "")
	testassert.Eq(t, EffectiveProjectID(&Config{Project: Project{Name: "golf"}}), ProjectIDForName("golf"))
	testassert.Eq(t, EffectiveProjectID(&Config{Project: Project{Name: "golf", ID: "p-0123456789abcdef"}}), "p-0123456789abcdef")
}

func TestConfigLinesShowTheProjectIDAndARename(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Project = Project{Name: "golf", ID: "p-0123456789abcdef"}
	lines, err := FormatConfigLinesFor(cfg, ServerProject{ID: cfg.Project.ID, Name: "tennis", Binding: "https://example.invalid/app.git"}, "en")
	testassert.NoErr(t, err)
	for _, want := range []string{
		Text("config.project_id") + ": p-0123456789abcdef",
		Text("config.project_renamed", "tennis"),
		Text("config.repository_binding") + ": https://example.invalid/app.git",
	} {
		testassert.True(t, slices.Contains(lines, want), "missing %q in %q", want, lines)
	}
}
