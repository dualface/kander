package launch

import (
	"cmp"
	"context"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

// discoveredSessionProvider runs the declared session.discovery command: the
// ids it lists before the launch are the snapshot, and the one id that is new
// afterwards is the launch's session.
type discoveredSessionProvider struct{}

func init() { registerSessionProvider(discoveredSessionProvider{}) }

func (discoveredSessionProvider) Mode() string    { return "discovered" }
func (discoveredSessionProvider) Resumable() bool { return true }
func (discoveredSessionProvider) Persists() bool  { return true }

func (discoveredSessionProvider) Failures() discoveryFailures {
	return discoveryFailures{
		None:    "launch.the_newly_started_session_has_not_appeared_yet",
		Several: "launch.multiple_new_sessions_appeared_during_launch",
	}
}

func (discoveredSessionProvider) Wait(l sessionLaunch) time.Duration {
	return l.budget(l.Definition.Discovery.Timeout())
}

func (discoveredSessionProvider) Interval(l sessionLaunch) time.Duration {
	return l.Definition.Discovery.Interval()
}

func (discoveredSessionProvider) Snapshot(l sessionLaunch) (map[string]struct{}, error) {
	disc := l.Definition.Discovery
	ctx, cancel := probe.TimeoutContext(l.budget(disc.Timeout()))
	sessions, err := runDiscoveryEnumerate(ctx, l, "snapshot", "", "")
	cancel()
	if err != nil {
		return nil, err
	}
	previous := make(map[string]struct{}, len(sessions))
	for _, id := range sessions {
		previous[id] = struct{}{}
	}
	return previous, nil
}

func (discoveredSessionProvider) Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error) {
	launchStart := ""
	if !l.Start.IsZero() {
		launchStart = l.Start.UTC().Format(time.RFC3339Nano)
	}
	promptFile := l.PromptFile
	ownedPromptFile := false
	if promptFile == "" && l.Prompt != "" && enumerateSessionsFn == nil {
		var err error
		promptFile, err = writeLaunchPromptFile(l.Prompt, cmp.Or(l.TaskID, l.agentName(), "discovery"), l.ClientHome)
		if err != nil {
			return nil, err
		}
		ownedPromptFile = true
	}
	return discoveredScan{
		launch:          l,
		previous:        previous,
		launchStart:     launchStart,
		promptFile:      promptFile,
		ownedPromptFile: ownedPromptFile,
	}, nil
}

// discoveredScan lists the enumerated sessions that are new since the snapshot.
type discoveredScan struct {
	launch          sessionLaunch
	previous        map[string]struct{}
	launchStart     string
	promptFile      string
	ownedPromptFile bool
}

func (s discoveredScan) Close() {
	if s.ownedPromptFile {
		removeLaunchPromptFile(s.promptFile)
	}
}

func (s discoveredScan) Candidates(ctx context.Context) ([]string, error) {
	listed, err := runDiscoveryEnumerate(ctx, s.launch, "scan", s.launchStart, s.promptFile)
	if err != nil {
		return nil, err
	}
	var fresh []string
	for _, id := range listed {
		if _, ok := s.previous[id]; !ok {
			fresh = append(fresh, id)
		}
	}
	return fresh, nil
}

// enumerateSessionsFn is nil in production and may be stubbed in unit tests to
// intercept session enumeration without spawning a subprocess.
var enumerateSessionsFn func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error)

func runDiscoveryEnumerate(ctx context.Context, l sessionLaunch, phase, launchStart, promptFile string) ([]string, error) {
	if enumerateSessionsFn != nil {
		return enumerateSessionsFn(ctx, l.Definition.Discovery, l.Program, l.CWD, l.TaskID)
	}
	return enumerateAgentSessionsWithLaunch(ctx, l, phase, launchStart, promptFile)
}

// enumerateAgentSessions runs the declared enumerate command directly (no
// shell) in the launch project directory and returns the validated ids of the
// records that satisfy every declared match.
func enumerateAgentSessions(ctx context.Context, disc *config.SessionDiscovery, program *process.AgentProgram, cwd, taskID string) ([]string, error) {
	return enumerateAgentSessionsWithLaunch(ctx, sessionLaunch{
		Program:    program,
		CWD:        cwd,
		TaskID:     taskID,
		Definition: &config.AgentSessionDefinition{Mode: "discovered", Discovery: disc},
	}, "snapshot", "", "")
}

func enumerateAgentSessionsWithLaunch(ctx context.Context, l sessionLaunch, phase, launchStart, promptFile string) ([]string, error) {
	disc := l.Definition.Discovery
	execProgram, err := resolveHelperProgram(l, disc.Command[0])
	if err != nil {
		return nil, launchError("launch.session_list_failed", err.Error())
	}
	if execProgram == nil {
		return nil, launchError("launch.session_list_failed", "agent program is unavailable")
	}
	def := l.agentDef()
	expandedArgs := config.ExpandHelperArgs(disc.Command[1:], map[string]string{
		"cwd":          l.CWD,
		"task_id":      l.TaskID,
		"agent":        l.agentName(),
		"phase":        phase,
		"launch_start": launchStart,
		"prompt_file":  promptFile,
		"def_dir":      def.DefinitionDir,
	})
	inv, err := launchInvocation(LaunchPlan{Launcher: direct.Foreground}, *execProgram, expandedArgs)
	if err != nil {
		return nil, launchError("launch.session_list_failed", err.Error())
	}
	if inv.Env == nil {
		inv.Env = map[string]string{}
	}
	agentBin := execProgram.Path
	if l.Program != nil && l.Program.Path != "" {
		agentBin = l.Program.Path
	}
	maps.Copy(inv.Env, helperContextEnv(l.agentName(), agentBin, l.CWD, l.TaskID, l.kindValue()))
	inv.Env[envKanderDiscoveryPhase] = phase
	inv.Env[envKanderLaunchStart] = launchStart
	inv.Env[envKanderPromptFile] = promptFile

	result, err := probe.CaptureWithEnvDirLimit(ctx, inv.Argv[0], inv.Argv[1:], envSlice(inv.Env), l.CWD, disc.OutputLimit())
	if err != nil {
		return nil, launchError("launch.session_list_failed", err.Error())
	}
	if result.Overflow {
		return nil, launchError("launch.session_list_output_limit")
	}
	if result.Code != 0 {
		detail := strings.TrimSpace(result.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(result.Stdout)
		}
		if detail == "" {
			detail = "exit " + strconv.Itoa(result.Code)
		}
		return nil, launchError("launch.session_list_failed", detail)
	}
	return parseSessionList(disc, result.Stdout, l.CWD, l.TaskID)
}

func parseSessionList(disc *config.SessionDiscovery, stdout, cwd, taskID string) ([]string, error) {
	sessions, err := config.ParseSessionList(disc, stdout, cwd, taskID)
	if err != nil {
		return nil, launchError("launch.session_list_invalid")
	}
	return sessions, nil
}
