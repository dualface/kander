package tui

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestOptionsAgentSwitchDoesNotReplayOldModelDraft(t *testing.T) {
	for _, project := range []bool{false, true} {
		for _, section := range []string{sectionExecution, sectionReview} {
			name := "global/" + section
			if project {
				name = "project/" + section
			}
			t.Run(name, func(t *testing.T) {
				_, panel := openPanel(t)
				_, path := attachTempOverlay(t, panel.session)
				if project {
					if err := panel.session.SetTarget(config.TargetOverlay); err != nil {
						t.Fatal(err)
					}
				}
				pumpPanel(panel, panel.openSection(section))
				binding := panel.bind
				// An edit and selector change can be applied by the same update.
				for i, field := range binding.modelFields {
					if (section == sectionExecution && field.FieldName() == "hard_model") || (section == sectionReview && field.FieldName() == "large_model" && field.Agent == "PMQA") {
						*binding.modelValues[i] = "old-agent-draft"
						break
					}
				}
				if section == sectionReview {
					*binding.reviewers[reviewerFocusKey("PMQA", "large")] = "grok"
				} else {
					*binding.tiers["hard"] = "grok"
				}
				binding.apply(panel)
				if err := panel.persistNow(); err != nil {
					t.Fatal(err)
				}
				raw, err := config.LoadScopeDocument(false)
				if err != nil {
					t.Fatal(err)
				}
				overlay, err := config.ReadOverlayFile(path)
				if err != nil {
					t.Fatal(err)
				}
				loaded, err := config.MergeOverlayOnRaw(raw, overlay)
				if err != nil {
					t.Fatal(err)
				}
				if section == sectionReview {
					model, effort := config.ReviewModelFor(loaded, "grok", "PMQA", "large")
					if config.ReviewerFor(loaded, "large", "PMQA") != "grok" || model != "" || effort != loaded.Models.Review["grok"]["effort"] {
						t.Fatalf("wrong reviewer selection: %q/%q", model, effort)
					}
				} else {
					if loaded.KanbanAgents["hard"] != "grok" || loaded.Models.Kanban["grok"]["hard_model"] != "" {
						t.Fatalf("wrong execution selection: %+v", loaded.Models.Kanban["grok"])
					}
				}
			})
		}
	}
}

func TestOptionsSwitchingBackRestoresTheTypedModel(t *testing.T) {
	for _, project := range []bool{false, true} {
		name := "global"
		if project {
			name = "project"
		}
		t.Run(name, func(t *testing.T) {
			_, panel := openPanel(t)
			attachTempOverlay(t, panel.session)
			if project {
				if err := panel.session.SetTarget(config.TargetOverlay); err != nil {
					t.Fatal(err)
				}
			}
			pumpPanel(panel, panel.openSection(sectionReview))
			modelIndex := func() int {
				for i, field := range panel.bind.modelFields {
					if field.Agent == "PMQA" && field.FieldName() == "large_model" {
						return i
					}
				}
				t.Fatal("no PMQA large model input")
				return -1
			}
			choose := func(agent string) {
				*panel.bind.reviewers[reviewerFocusKey("PMQA", "large")] = agent
				panel.bind.apply(panel)
				pumpPanel(panel, panel.rebuildSection())
			}
			original := config.ReviewerFor(panel.session.Config, "large", "PMQA")
			i := modelIndex()
			setModelValue(panel, i, "typed-model")
			panel.bind.apply(panel)
			pumpPanel(panel, panel.rebuildSection())
			choose("grok")
			choose(original)
			if got := *panel.bind.modelValues[modelIndex()]; got != "typed-model" {
				t.Fatalf("input shows %q", got)
			}
			if model, _ := config.ReviewModelFor(panel.session.Config, original, "PMQA", "large"); model != "typed-model" {
				t.Fatalf("effective model=%q", model)
			}
		})
	}
}

func TestReviewModelEditRefreshesCoupledInheritance(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		name := "inherited-reviewer"
		if pinned {
			name = "pinned-reviewer"
		}
		t.Run(name, func(t *testing.T) {
			_, panel := openPanel(t)
			dir, path := attachTempOverlay(t, panel.session)
			overlay := map[string]any{}
			config.OverlaySet(overlay, "existing-model", "models", "review_roles", "PMQA", "large_model")
			if pinned {
				config.OverlaySet(overlay, "codex", "reviewers", "large", "PMQA")
			}
			if err := panel.session.AttachOverlay(config.OverlayLocation{ProjectRoot: dir, Path: path}, overlay); err != nil {
				t.Fatal(err)
			}
			if err := panel.session.SetTarget(config.TargetOverlay); err != nil {
				t.Fatal(err)
			}
			pumpPanel(panel, panel.openSection(sectionReview))
			key := ""
			for i, field := range panel.bind.modelFields {
				if field.Agent == "PMQA" && field.FieldName() == "large_model" {
					*panel.bind.modelValues[i] = "edited-model"
					key = modelFocusKey(field)
					break
				}
			}
			panel.bind.apply(panel)
			if key == "" || panel.rebuildFocus != key {
				t.Fatal("coupled override did not request rebuild at the edited model")
			}
			pumpPanel(panel, panel.rebuildSection())
			if !panel.session.FieldOverridden("reviewers", "large", "PMQA") {
				t.Fatal("reviewer remains inherited")
			}
			for i, field := range panel.bind.modelFields {
				if field.Agent == "PMQA" && field.FieldName() == "large_effort" && strings.HasPrefix(*panel.bind.modelValues[i], "(") {
					t.Fatal("paired effort still shows an inherited marker")
				}
			}
		})
	}
}

func TestOptionsPassingOverAnAgentKeepsItsSavedModels(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgent, cfg.KanbanAgents["hard"] = "codex", "codex"
	cfg.Models.Kanban["claude"]["hard_model"] = ""
	cfg.Models.Kanban["claude"]["hard_effort"] = ""
	_, panel := openPanel(t, cfg)
	attachTempOverlay(t, panel.session)
	storedClaude := func() any {
		t.Helper()
		raw, err := config.LoadScopeDocument(false)
		if err != nil {
			t.Fatal(err)
		}
		entry, _ := config.OverlayGet(raw, "models", "kanban", "claude")
		return entry
	}
	before := storedClaude()
	pumpPanel(panel, panel.openSection(sectionExecution))
	*panel.bind.tiers["hard"] = "claude"
	panel.bind.apply(panel)
	pumpPanel(panel, panel.rebuildSection())
	*panel.bind.tiers["hard"] = "grok"
	panel.bind.apply(panel)
	if err := panel.persistNow(); err != nil {
		t.Fatal(err)
	}
	if after := storedClaude(); !reflect.DeepEqual(after, before) {
		t.Fatalf("saved %#v, was %#v", after, before)
	}
}

func TestOptionsPassingOverAnAgentKeepsItsProjectOverrides(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgent, cfg.KanbanAgents["hard"] = "codex", "codex"
	_, panel := openPanel(t, cfg)
	dir, path := attachTempOverlay(t, panel.session)
	if err := os.WriteFile(path, []byte(`{"models":{"kanban":{"claude":{"hard_model":"hand-model"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	storedClaude := func() any {
		t.Helper()
		overlay, err := config.ReadOverlayFile(path)
		if err != nil {
			t.Fatal(err)
		}
		entry, _ := config.OverlayGet(overlay, "models", "kanban", "claude")
		return entry
	}
	overlay, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := panel.session.AttachOverlay(config.OverlayLocation{ProjectRoot: dir, Path: path, Exists: true}, overlay); err != nil {
		t.Fatal(err)
	}
	if err := panel.session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	before := storedClaude()
	pumpPanel(panel, panel.openSection(sectionExecution))
	*panel.bind.tiers["hard"] = "claude"
	panel.bind.apply(panel)
	pumpPanel(panel, panel.rebuildSection())
	*panel.bind.tiers["hard"] = "grok"
	panel.bind.apply(panel)
	if err := panel.persistNow(); err != nil {
		t.Fatal(err)
	}
	if after := storedClaude(); !reflect.DeepEqual(after, before) {
		t.Fatalf("saved %#v, was %#v", after, before)
	}
}
