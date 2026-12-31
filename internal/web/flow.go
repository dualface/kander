package web

import (
	"context"
	"net/http"
	"slices"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/flow"
)

type flowBackend interface {
	FlowConfig(ctx context.Context, scope string) (*config.Config, error)
}

func init() { registerRoutes(registerFlow) }

func registerFlow(s *server, mux *http.ServeMux) {
	mux.HandleFunc("GET /api/workflow/flow", s.guarded(s.handleFlow))
}

type flowNodeJSON struct {
	Tier   string `json:"tier,omitempty"`
	Role   string `json:"role,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Agent  string `json:"agent"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

type flowStageJSON struct {
	Name  string         `json:"name"`
	Nodes []flowNodeJSON `json:"nodes"`
}

type flowLoopJSON struct {
	Condition string `json:"condition"`
	Fix       string `json:"fix"`
}

type flowStepJSON struct {
	Kind   string        `json:"kind"`
	Stage  string        `json:"stage,omitempty"`
	Role   string        `json:"role,omitempty"`
	Mode   string        `json:"mode,omitempty"`
	Agent  string        `json:"agent,omitempty"`
	Model  string        `json:"model,omitempty"`
	Effort string        `json:"effort,omitempty"`
	Loop   *flowLoopJSON `json:"loop,omitempty"`
}

type flowChartJSON struct {
	Scale      string          `json:"scale"`
	Executions []flowNodeJSON  `json:"executions"`
	Stages     []flowStageJSON `json:"stages"`
	Steps      []flowStepJSON  `json:"steps"`
}

type flowResponse struct {
	Charts []flowChartJSON `json:"charts"`
}

func (s *server) handleFlow(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	scope := query.Get("scope")
	if scope == "" {
		scope = optionScopeProject
	}
	if scope != optionScopeGlobal && scope != optionScopeProject {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "scope must be global or project")
		return
	}
	scale := query.Get("scale")
	if scale != "" && !slices.Contains(config.TaskScales, scale) {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "scale must be large or small")
		return
	}
	backend, ok := s.backend.(flowBackend)
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "not_available", "the workflow flow is not available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
	defer cancel()
	cfg, err := backend.FlowConfig(ctx, scope)
	if err != nil {
		writeError(w, err)
		return
	}
	var charts []flow.Chart
	if scale == "" {
		charts = flow.BuildCharts(cfg)
	} else {
		charts = []flow.Chart{flow.BuildChart(cfg, scale)}
	}
	response := flowResponse{Charts: make([]flowChartJSON, 0, len(charts))}
	for _, chart := range charts {
		response.Charts = append(response.Charts, toFlowChartJSON(cfg, chart))
	}
	writeJSON(w, http.StatusOK, response)
}

func flowExecutionJSON(cfg *config.Config, node flow.Node) flowNodeJSON {
	return flowNodeJSON{Tier: node.Tier, Agent: cfg.KanbanAgents[node.Tier], Model: node.Model, Effort: node.Effort}
}

func flowReviewJSON(cfg *config.Config, scale string, node flow.Node) flowNodeJSON {
	if node.Mode == config.ReviewStageSelf {
		return flowNodeJSON{Role: node.Role, Mode: node.Mode}
	}
	settingsRole := config.ReviewSettingsRole(cfg, scale, node.Role)
	return flowNodeJSON{Role: node.Role, Mode: node.Mode, Agent: config.ReviewerFor(cfg, scale, settingsRole), Model: node.Model, Effort: node.Effort}
}

func toFlowChartJSON(cfg *config.Config, chart flow.Chart) flowChartJSON {
	out := flowChartJSON{
		Scale: chart.Scale, Executions: make([]flowNodeJSON, 0, len(chart.Executions)),
		Stages: make([]flowStageJSON, 0, len(chart.Stages)),
		Steps:  []flowStepJSON{{Kind: "plan"}, {Kind: "execute"}},
	}
	for _, node := range chart.Executions {
		out.Executions = append(out.Executions, flowExecutionJSON(cfg, node))
	}
	for _, stage := range chart.Stages {
		built := flowStageJSON{Name: stage.Name, Nodes: make([]flowNodeJSON, 0, len(stage.Nodes))}
		for _, node := range stage.Nodes {
			review := flowReviewJSON(cfg, chart.Scale, node)
			built.Nodes = append(built.Nodes, review)
			loop := &flowLoopJSON{Condition: "needs_fix", Fix: "fix"}
			if stage.Name == flow.StageSecurity {
				loop = &flowLoopJSON{Condition: "decide_fix", Fix: "security_fix"}
			}
			out.Steps = append(out.Steps, flowStepJSON{
				Kind: "review", Stage: stage.Name, Role: review.Role, Mode: review.Mode,
				Agent: review.Agent, Model: review.Model, Effort: review.Effort, Loop: loop,
			})
		}
		out.Stages = append(out.Stages, built)
	}
	out.Steps = append(out.Steps, flowStepJSON{Kind: "integrate"}, flowStepJSON{Kind: "done"})
	return out
}
