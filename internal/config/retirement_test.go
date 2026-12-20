package config

import (
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRetirementIgnoresOnlyOrchestratorKeysInEachLayer(t *testing.T) {
	repo := setupRepo(t)
	for mask := 0; mask < 16; mask++ {
		scope := scopeDocument(t)
		delete(scope, "orchestrator_agent")
		delete(scope["models"].(map[string]any), "orchestrator")
		scope["future"] = map[string]any{"keep": "value"}
		overlay := map[string]any{"models": map[string]any{"chat": map[string]any{"codex": map[string]any{"model": "chat-only"}}}, "future_overlay": "keep"}
		original, _, err := validateLayers(scope, overlay)
		testassert.NoErr(t, err)
		var want [2][]string
		for i, raw := range []map[string]any{scope, overlay} {
			if mask&(1<<(i*2)) != 0 {
				raw["orchestrator_agent"] = "legacy-agent"
				want[i] = append(want[i], "orchestrator_agent")
			}
			if mask&(2<<(i*2)) != 0 {
				raw["models"].(map[string]any)["orchestrator"] = map[string]any{"codex": map[string]any{"model": "old-route", "effort": "bad-legacy"}}
				want[i] = append(want[i], "models.orchestrator")
			}
		}
		initial := map[string][]byte{repo.scope: writeJSONFile(t, repo.scope, scope), repo.overlay: writeJSONFile(t, repo.overlay, overlay)}
		for range 2 {
			keys, err := InspectRetirementKeys(repo.main)
			testassert.NoErr(t, err)
			if !slices.Equal(keys.Scope, want[0]) || !slices.Equal(keys.Overlay, want[1]) {
				t.Fatalf("mask %d: %+v", mask, keys)
			}
		}
		layers := []*jsonTree{}
		for _, path := range []string{repo.scope, repo.overlay} {
			data, err := os.ReadFile(path)
			testassert.NoErr(t, err)
			testassert.DeepEq(t, data, initial[path])
			tree, err := parseJSONTree(data)
			testassert.NoErr(t, err)
			layer, _ := retirementLayer(tree)
			layers = append(layers, layer)
		}
		effective, merged, err := validateLayerTreesWith(layers[0], layers[1], LauncherNames)
		testassert.NoErr(t, err)
		if !reflect.DeepEqual(original, effective) || !merged.has("future", "keep") || !merged.has("future_overlay") || merged.has("orchestrator_agent") || merged.has("models", "orchestrator") {
			t.Fatalf("mask %d: retirement changed an unrelated setting", mask)
		}
	}
}
