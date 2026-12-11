// Package flow describes configured execution and review assignments without performing actions.
package flow

import "github.com/dualface/kander/v2/internal/config"

// Review stage names, in the order the review rules run them.
const (
	StagePrimary  = "primary"  // PMQA
	StageSecurity = "security" // Security, after stage one
	// StageCombined replaces both stages when one review runs PMQA and Security together.
	StageCombined = "combined"
)

// CombinedRole is the role of the node of a combined review stage.
const CombinedRole = "PMQA+Security"

// Node is one process block. Role and Mode are empty for an execution node;
// Tier is set for execution nodes and empty for review nodes.
// Mode is the review stage policy ("required" or "auto") for review roles.
type Node struct {
	Tier   string
	Role   string
	Mode   string
	Model  string
	Effort string
}

// Stage is one review stage and its non-skipped roles, which run in parallel.
// An empty Nodes slice means every role of the stage is skipped (N/A).
type Stage struct {
	Name  string
	Nodes []Node
}

// Chart is the flowchart for one review SIZE scale (large or small).
type Chart struct {
	Scale      string
	Executions []Node
	// Stages holds both review stages in order (primary, then security), or the one
	// combined stage when the scale runs PMQA and Security as one review.
	Stages []Stage
}

// BuildChart reads the options-session configuration for one review SIZE scale.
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
			node := reviewNode(cfg, scale, role)
			node.Mode = mode
			built.Nodes = append(built.Nodes, node)
		}
		chart.Stages = append(chart.Stages, built)
	}
	return chart
}

// BuildCharts returns large then small charts.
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
	agent := config.ReviewerFor(cfg, scale, role)
	model, effort := config.ReviewModelFor(cfg, agent, role, scale)
	if !config.AgentSupportsEffort(agent) {
		effort = ""
	}
	return Node{Role: role, Model: model, Effort: effort}
}

// combinedNode returns the node of a combined review stage. The scale runs one combined review
// when its review mode is combined, neither role is skipped, and both roles select the same
// reviewer; otherwise the two stages stay separate. The node shows the PMQA settings, which the
// combined reviewer runs with, and is required only when both roles are.
func combinedNode(cfg *config.Config, scale string) (Node, bool) {
	if config.ReviewModeFor(cfg, scale) != config.ReviewModeCombined {
		return Node{}, false
	}
	required := true
	for _, role := range config.ReviewRoles {
		mode, err := config.ReviewStageFor(cfg, scale, role)
		if err != nil || mode == "skip" {
			return Node{}, false
		}
		required = required && mode == "required"
	}
	if config.ReviewerFor(cfg, scale, "PMQA") != config.ReviewerFor(cfg, scale, "Security") {
		return Node{}, false
	}
	node := reviewNode(cfg, scale, "PMQA")
	node.Role = CombinedRole
	node.Mode = "auto"
	if required {
		node.Mode = "required"
	}
	return node, true
}
