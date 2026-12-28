package menu

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
)

type agentState struct {
	Path      string
	Version   string
	Batch     bool
	Execution bool
	Review    bool
	reviewer  *agentState
}

type AgentSnapshot struct {
	states map[string]agentState
}

func agentLabels() map[string]string {
	names := config.AgentNames()
	labels := make(map[string]string, len(names))
	for _, name := range names {
		labels[name] = config.AgentDisplayName(name)
	}
	return labels
}

func currentPaths() (config.InstallPaths, error) {
	return config.CurrentInstallPaths()
}

func lookPath(name string) string {
	found, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return found
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func findCommands() map[string]string {
	return map[string]string{"kander": lookPath("kander")}
}

func commandMissingMessage(name string) string {
	return config.Text(
		"menu.is_not_in_path_add_local_bin_to_path", name,
	)
}

func agentVersion(parent context.Context, program *process.AgentProgram) string {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	version, err := probe.AgentVersion(ctx, *program)
	if err != nil {
		return ""
	}
	return version
}

func agentUsable(state agentState) bool {
	return state.Path != "" && state.Version != ""
}

func findAgents(configs ...*config.Config) map[string]agentState {
	return ProbeAgents(context.Background()).states
}

func ProbeAgents(ctx context.Context) AgentSnapshot {
	reviewSet := map[string]struct{}{}
	for _, name := range config.ReviewAgentNames() {
		reviewSet[name] = struct{}{}
	}

	names := config.AgentNames()
	states := make([]agentState, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			states[i] = probeAgent(ctx, name, reviewSet)
		})
	}
	wg.Wait()
	agents := make(map[string]agentState, len(names))
	for i, name := range names {
		agents[name] = states[i]
	}
	return AgentSnapshot{states: agents}
}

func probeAgent(ctx context.Context, name string, reviewSet map[string]struct{}) agentState {
	if ctx.Err() != nil {
		return agentState{}
	}
	def := config.AgentFor(name)
	program, _ := config.ResolveAgentProgram(def)
	state := agentState{
		Execution: true,
		Review:    false,
	}
	if _, ok := reviewSet[name]; ok {
		state.Review = true
	}
	if program != nil {
		state.Path = program.Path
		state.Version = agentVersion(ctx, program)
		state.Batch = program.Batch
	}
	if state.Review && ctx.Err() == nil {
		reviewPath := config.ReviewExecutable(name)
		if reviewPath != def.Path {
			reviewer := agentState{Review: true}
			if program, err := config.ResolveReviewProgram(def); err == nil && program != nil {
				reviewer.Path = program.Path
				reviewer.Version = agentVersion(ctx, program)
				reviewer.Batch = program.Batch
			}
			state.reviewer = &reviewer
		}
	}
	return state
}

func reviewGatePresent() (bool, string) {
	if found := lookPath("kander"); found != "" {
		return true, found
	}
	return false, config.Text(
		"menu.kander_is_not_in_path_add_local_bin_to",
	)
}

func reviewerState(state agentState) agentState {
	if state.reviewer != nil {
		return *state.reviewer
	}
	return state
}
func reviewerUsable(state agentState) bool { return state.Review && agentUsable(reviewerState(state)) }
