package web

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
)

type fakeFlowBackend struct {
	Backend
	cfg *config.Config
	err error
}

func (f *fakeFlowBackend) FlowConfig(ctx context.Context, scope string) (*config.Config, error) {
	if scope == optionScopeGlobal {
		return (&sessionBackend{}).FlowConfig(ctx, scope)
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.cfg, nil
}

func sampleFlowConfig() *config.Config {
	cfg := config.DefaultConfig()
	cfg.KanbanAgents = map[string]string{"frontier": "claude", "hard": "claude", "standard": "codex", "routine": "codex"}
	cfg.ReviewMode = map[string]string{"large": config.ReviewModeSeparate, "small": config.ReviewModeSeparate}
	cfg.Reviewers = map[string]map[string]string{
		"large": {"PMQA": "codex", "Security": "claude"},
		"small": {"PMQA": "codex", "Security": "claude"},
	}
	cfg.ReviewStages = map[string]map[string]string{
		"large": {"PMQA": "required", "Security": "auto"},
		"small": {"PMQA": "auto", "Security": "skip"},
	}
	return cfg
}

func newFlowHarness(t *testing.T, cfg *config.Config) *harness {
	t.Helper()
	h := newHarnessWrapped(t, func(base *fakeBackend) Backend {
		return &fakeFlowBackend{Backend: base, cfg: cfg}
	})
	h.login()
	return h
}

func TestFlowDefaultReturnsBothScales(t *testing.T) {
	h := newFlowHarness(t, sampleFlowConfig())

	var body flowResponse
	resp := getJSON(t, h, "/api/workflow/flow", &body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/workflow/flow status = %d", resp.StatusCode)
	}
	if len(body.Charts) != 2 || body.Charts[0].Scale != "large" || body.Charts[1].Scale != "small" {
		t.Fatalf("charts = %+v", body.Charts)
	}

	large := body.Charts[0]
	if len(large.Executions) != 4 || large.Executions[0].Tier != "frontier" || large.Executions[0].Agent != "claude" || large.Executions[1].Tier != "hard" || large.Executions[1].Agent != "claude" {
		t.Fatalf("large executions = %+v", large.Executions)
	}
	if len(large.Stages) != 2 || large.Stages[0].Name != "primary" || large.Stages[1].Name != "security" {
		t.Fatalf("large stages = %+v", large.Stages)
	}
	if len(large.Stages[0].Nodes) != 1 || large.Stages[0].Nodes[0].Role != "PMQA" || large.Stages[0].Nodes[0].Agent != "codex" || large.Stages[0].Nodes[0].Mode != "required" {
		t.Fatalf("large primary nodes = %+v", large.Stages[0].Nodes)
	}
	if len(large.Steps) != 6 || large.Steps[0].Kind != "plan" || large.Steps[1].Kind != "execute" || large.Steps[2].Kind != "review" || large.Steps[3].Kind != "review" || large.Steps[4].Kind != "integrate" || large.Steps[5].Kind != "done" {
		t.Fatalf("large steps = %+v", large.Steps)
	}
	if large.Steps[2].Loop == nil || large.Steps[2].Loop.Condition != "needs_fix" || large.Steps[2].Loop.Fix != "fix" {
		t.Fatalf("primary loop = %+v", large.Steps[2].Loop)
	}
	if large.Steps[3].Loop == nil || large.Steps[3].Loop.Condition != "decide_fix" || large.Steps[3].Loop.Fix != "security_fix" {
		t.Fatalf("security loop = %+v", large.Steps[3].Loop)
	}

	small := body.Charts[1]
	if len(small.Executions) != 2 || small.Executions[0].Tier != "standard" || small.Executions[1].Tier != "routine" {
		t.Fatalf("small executions = %+v", small.Executions)
	}
	if len(small.Stages) != 2 || len(small.Stages[0].Nodes) != 1 || small.Stages[1].Nodes == nil || len(small.Stages[1].Nodes) != 0 {
		t.Fatalf("small stages = %+v", small.Stages)
	}
	if len(small.Steps) != 5 {
		t.Fatalf("small steps count = %d, want 5", len(small.Steps))
	}
}

func TestFlowSelfReviewHasNoReviewer(t *testing.T) {
	cfg := sampleFlowConfig()
	cfg.ReviewMode["large"] = config.ReviewModeCombined
	cfg.CombinedReview = map[string]map[string]string{"large": {"agent": "codex", "model": "gpt-5.4", "effort": "high"}}
	cfg.ReviewStages["large"] = map[string]string{"PMQA": "self", "Security": "required"}
	h := newFlowHarness(t, cfg)

	var body flowResponse
	if resp := getJSON(t, h, "/api/workflow/flow?scale=large", &body); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET scale=large status = %d", resp.StatusCode)
	}
	chart := body.Charts[0]
	if len(chart.Stages) != 2 || len(chart.Stages[0].Nodes) != 1 || len(chart.Stages[1].Nodes) != 1 {
		t.Fatalf("stages = %+v", chart.Stages)
	}
	if chart.Stages[0].Nodes[0] != (flowNodeJSON{Role: "PMQA", Mode: "self"}) {
		t.Fatalf("self node = %+v", chart.Stages[0].Nodes[0])
	}
	if step := chart.Steps[2]; step.Role != "PMQA" || step.Mode != "self" || step.Agent != "" || step.Model != "" || step.Effort != "" || step.Loop == nil {
		t.Fatalf("self step = %+v", step)
	}
	want := flowNodeJSON{Role: "Security", Mode: "required", Agent: "codex", Model: "gpt-5.4", Effort: "high"}
	if got := chart.Stages[1].Nodes[0]; got != want {
		t.Fatalf("security node = %+v, want %+v", got, want)
	}
}

func TestFlowSpecificScaleAndCombinedReview(t *testing.T) {
	cfg := sampleFlowConfig()
	cfg.ReviewMode["large"] = config.ReviewModeCombined
	cfg.CombinedReview = map[string]map[string]string{
		"large": {"agent": "codex", "model": "gpt-5.4", "effort": "high"},
	}
	h := newFlowHarness(t, cfg)

	var largeBody flowResponse
	resp := getJSON(t, h, "/api/workflow/flow?scale=large", &largeBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET scale=large status = %d", resp.StatusCode)
	}
	if len(largeBody.Charts) != 1 || largeBody.Charts[0].Scale != "large" {
		t.Fatalf("large charts = %+v", largeBody.Charts)
	}
	chart := largeBody.Charts[0]
	if len(chart.Stages) != 1 || chart.Stages[0].Name != "combined" || len(chart.Stages[0].Nodes) != 1 {
		t.Fatalf("combined stages = %+v", chart.Stages)
	}
	node := chart.Stages[0].Nodes[0]
	if node.Role != config.CombinedReviewRole || node.Agent != "codex" || node.Mode != "auto" {
		t.Fatalf("combined node = %+v", node)
	}
	if len(chart.Steps) != 5 || chart.Steps[2].Stage != "combined" || chart.Steps[2].Loop == nil || chart.Steps[2].Loop.Condition != "needs_fix" {
		t.Fatalf("combined steps = %+v", chart.Steps)
	}

	var smallBody flowResponse
	resp2 := getJSON(t, h, "/api/workflow/flow?scale=small", &smallBody)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("GET scale=small status = %d", resp2.StatusCode)
	}
	if len(smallBody.Charts) != 1 || smallBody.Charts[0].Scale != "small" {
		t.Fatalf("small charts = %+v", smallBody.Charts)
	}
}

func TestFlowInvalidScaleNotAvailableAndAuth(t *testing.T) {
	h := newFlowHarness(t, sampleFlowConfig())

	for _, scale := range []string{"medium", "LARGE", "invalid"} {
		resp := h.do(http.MethodGet, "/api/workflow/flow?scale="+scale, "", nil)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_request" {
			t.Fatalf("scale=%s status = %d", scale, resp.StatusCode)
		}
	}

	bare := newHarness(t)
	bare.login()
	resp := bare.do(http.MethodGet, "/api/workflow/flow", "", nil)
	if resp.StatusCode != http.StatusNotImplemented || errorCode(t, resp) != "not_available" {
		t.Fatalf("bare backend status = %d", resp.StatusCode)
	}

	unauthClient := &http.Client{Timeout: 5 * time.Second}
	unauthResp, err := unauthClient.Get(h.server.URL + "/api/workflow/flow")
	if err != nil {
		t.Fatal(err)
	}
	if unauthResp.StatusCode != http.StatusUnauthorized || errorCode(t, unauthResp) != "unauthorized" {
		t.Fatalf("unauth GET /api/workflow/flow status = %d", unauthResp.StatusCode)
	}
}

func TestFlowGlobalUsesScopeFile(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv(config.EnvConfig, t.TempDir()+"/config.json")
	global := sampleFlowConfig()
	global.ReviewStages["large"]["PMQA"] = "self"
	if _, err := config.Save(global); err != nil {
		t.Fatal(err)
	}
	h := newFlowHarness(t, sampleFlowConfig())
	for scope, want := range map[string]string{"global": "self", "project": "required"} {
		var body flowResponse
		resp := getJSON(t, h, "/api/workflow/flow?scale=large&scope="+scope, &body)
		if resp.StatusCode != http.StatusOK || len(body.Charts) != 1 || len(body.Charts[0].Stages) == 0 || len(body.Charts[0].Stages[0].Nodes) == 0 || body.Charts[0].Stages[0].Nodes[0].Mode != want {
			t.Fatalf("scope %s: status %d, charts %+v", scope, resp.StatusCode, body.Charts)
		}
	}
}
