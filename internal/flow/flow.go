package flow

import "github.com/dualface/kander/v2/internal/config"

const (
	StagePrimary  = "primary"
	StageSecurity = "security"
	StageCombined = "combined"
)

const CombinedRole = config.CombinedReviewRole

type Node struct {
	Tier   string
	Role   string
	Mode   string
	Model  string
	Effort string
}

type Stage struct {
	Name  string
	Nodes []Node
}

type Chart struct {
	Scale      string
	Executions []Node
	Stages     []Stage
}

func BuildChart(cfg *config.Config, scale string) Chart {
	chart := Chart{
		Scale:      scale,
		Executions: executionNodes(cfg, scale),
	}
	if node, ok := combinedNode(cfg, scale); ok {
		chart.Stages = []Stage{{Name: StageCombined, Nodes: []Node{node}}}
		return chart
	}
	for _, stage := range []struct {
		name  string
		roles []string
	}{{StagePrimary, []string{"PMQA"}}, {StageSecurity, []string{"Security"}}} {
		built := Stage{Name: stage.name}
		for _, role := range stage.roles {
			mode, err := config.ReviewStageFor(cfg, scale, role)
			if err != nil || mode == "skip" {
				continue
			}
			node := Node{Role: role}
			if mode != config.ReviewStageSelf {
				node = reviewNode(cfg, scale, role)
			}
			node.Mode = mode
			built.Nodes = append(built.Nodes, node)
		}
		chart.Stages = append(chart.Stages, built)
	}
	return chart
}

func BuildCharts(cfg *config.Config) []Chart {
	out := make([]Chart, 0, len(config.TaskScales))
	for _, scale := range config.TaskScales {
		out = append(out, BuildChart(cfg, scale))
	}
	return out
}

func executionTiersForScale(scale string) []string {
	if scale == "small" {
		return []string{"standard", "routine"}
	}
	return config.ExecutionTierDisplayOrder
}

func executionNodes(cfg *config.Config, scale string) []Node {
	tiers := executionTiersForScale(scale)
	nodes := make([]Node, 0, len(tiers))
	for _, tier := range tiers {
		agent := cfg.KanbanAgents[tier]
		entry := cfg.Models.Kanban[agent]
		model := config.KanbanModelFor(entry, tier)
		effort := ""
		if config.AgentSupportsEffort(agent) {
			effort = config.KanbanEffortFor(entry, tier)
		}
		nodes = append(nodes, Node{Tier: tier, Model: model, Effort: effort})
	}
	return nodes
}

func reviewNode(cfg *config.Config, scale, role string) Node {
	settingsRole := config.ReviewSettingsRole(cfg, scale, role)
	agent := config.ReviewerFor(cfg, scale, settingsRole)
	model, effort := config.ReviewModelFor(cfg, agent, settingsRole, scale)
	if !config.ReviewModelSupportsEffort(cfg, agent) {
		effort = ""
	}
	return Node{Role: role, Model: model, Effort: effort}
}

func combinedNode(cfg *config.Config, scale string) (Node, bool) {
	if config.ReviewModeFor(cfg, scale) != config.ReviewModeCombined {
		return Node{}, false
	}
	required := true
	for _, role := range config.ReviewRoles {
		mode, err := config.ReviewStageFor(cfg, scale, role)
		if err != nil || mode == "skip" || mode == config.ReviewStageSelf {
			return Node{}, false
		}
		required = required && mode == "required"
	}
	if cfg.CombinedReview[scale]["agent"] == "" && config.ReviewerFor(cfg, scale, "PMQA") != config.ReviewerFor(cfg, scale, "Security") {
		return Node{}, false
	}
	node := reviewNode(cfg, scale, CombinedRole)
	node.Mode = "auto"
	if required {
		node.Mode = "required"
	}
	return node, true
}
