package launch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
)

const sessionKindOrchestrate = "orchestrate"

type sessionLaunch struct {
	AgentName  string
	AgentDef   config.AgentDefinition
	TaskID     string
	Kind       string
	Model      string
	Effort     string
	Prompt     string
	PromptFile string
	ClientHome string
	CWD        string
	Start      time.Time
	Program    *process.AgentProgram
	Definition *config.AgentSessionDefinition
	Budget     func(time.Duration) time.Duration
}

func (l sessionLaunch) kindValue() string {
	if l.Kind == "" {
		return launchKindCard
	}
	return l.Kind
}

func (l sessionLaunch) agentName() string {
	if l.AgentName != "" {
		return l.AgentName
	}
	return l.AgentDef.Name
}

func (l sessionLaunch) agentDef() config.AgentDefinition {
	if l.AgentDef.Name != "" || l.AgentDef.Path != "" || l.AgentDef.DefinitionDir != "" {
		return l.AgentDef
	}
	if l.AgentName != "" {
		return config.AgentFor(l.AgentName)
	}
	return config.AgentDefinition{}
}

func (l sessionLaunch) budget(wait time.Duration) time.Duration {
	if l.Budget == nil {
		return wait
	}
	return l.Budget(wait)
}

type sessionProvider interface {
	Mode() string
	Resumable() bool
}

type sessionAllocator interface {
	sessionProvider
	Allocate(l sessionLaunch) (string, error)
}

type discoveryFailures struct {
	None    string
	Several string
}

type sessionScan interface {
	Candidates(ctx context.Context) ([]string, error)
}

type sessionScanCloser interface {
	Close()
}

type sessionDiscoverer interface {
	sessionProvider
	Snapshot(l sessionLaunch) (map[string]struct{}, error)
	Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error)
	Wait(l sessionLaunch) time.Duration
	Interval(l sessionLaunch) time.Duration
	Failures() discoveryFailures
	Persists() bool
}

type sessionAllocatorChecker interface {
	sessionAllocator
	RequireAllocator(l sessionLaunch) error
}

type sessionMarkerRepairer interface {
	sessionProvider
	AdoptionScan(task, cwd, taskFile string, floor time.Time) (sessionScan, error)
}

var sessionProviders = map[string]sessionProvider{}

func registerSessionProvider(p sessionProvider) {
	if _, dup := sessionProviders[p.Mode()]; dup {
		panic(fmt.Sprintf("launch: session provider %q registered twice", p.Mode()))
	}
	sessionProviders[p.Mode()] = p
}

func sessionProviderFor(_ *config.Config, agent string, def *config.AgentSessionDefinition) (sessionProvider, error) {
	if def != nil {
		if p, ok := sessionProviders[def.Mode]; ok {
			return p, nil
		}
	}
	return nil, unavailableAgentError(nil, agent)
}

func sessionProviderOf(cfg *config.Config, agent string) (sessionProvider, error) {
	if !config.HasAgent(agent) {
		return nil, unavailableAgentError(nil, agent)
	}
	session := config.AgentFor(agent).Session
	return sessionProviderFor(cfg, agent, &session)
}

func allocateSession(p sessionProvider, l sessionLaunch) (string, error) {
	if allocator, ok := p.(sessionAllocator); ok {
		return allocator.Allocate(l)
	}
	return "", nil
}

func sessionDiscovers(p sessionProvider) bool {
	_, ok := p.(sessionDiscoverer)
	return ok
}

func sessionPersists(p sessionProvider) bool {
	discoverer, ok := p.(sessionDiscoverer)
	return ok && discoverer.Persists()
}

func snapshotSessions(p sessionProvider, l sessionLaunch, discover bool) (map[string]struct{}, error) {
	discoverer, ok := p.(sessionDiscoverer)
	if !ok || !discover {
		return map[string]struct{}{}, nil
	}
	return discoverer.Snapshot(l)
}

func discoverLaunchSession(p sessionProvider, l sessionLaunch, previous map[string]struct{}) (string, error) {
	discoverer, ok := p.(sessionDiscoverer)
	if !ok {
		return "", launchError("launch.unsupported_agent", p.Mode())
	}
	scan, err := discoverer.Scan(l, previous)
	if err != nil {
		return "", err
	}
	if closer, ok := scan.(sessionScanCloser); ok {
		defer closer.Close()
	}
	return waitForSessionCandidates(scan, discoverer.Wait(l), discoverer.Interval(l), discoverer.Failures())
}

func requireSessionAllocator(p sessionProvider, l sessionLaunch) error {
	if checker, ok := p.(sessionAllocatorChecker); ok {
		return checker.RequireAllocator(l)
	}
	return nil
}

func sessionMarkerRepairable(p sessionProvider) bool {
	_, ok := p.(sessionMarkerRepairer)
	return ok
}

func waitForSessionCandidates(scan sessionScan, wait, interval time.Duration, failures discoveryFailures) (string, error) {
	deadline := nowFn().Add(wait)
	var last error
	for {
		remaining := deadline.Sub(nowFn())
		if remaining <= 0 {
			if last == nil {
				last = launchError(failures.None)
			}
			return "", last
		}
		ctx, cancel := probe.TimeoutContext(remaining)
		candidates, err := scan.Candidates(ctx)
		cancel()
		switch {
		case err != nil:
			last = err
		case len(candidates) == 1:
			return candidates[0], nil
		case len(candidates) > 1:
			return "", launchError(failures.Several, strconv.Itoa(len(candidates)))
		default:
			last = launchError(failures.None)
		}
		if !nowFn().Before(deadline) {
			return "", last
		}
		sleepFn(interval)
	}
}

type discoveredSessionState struct {
	provider sessionProvider
	launch   sessionLaunch
	previous map[string]struct{}
}

func snapshotDiscoveredSession(cfg *config.Config, launch sessionLaunch, session AgentSession) (*discoveredSessionState, error) {
	if launch.AgentDef.Session.Mode != "discovered" || session.Reference != "" {
		return nil, nil
	}
	provider, err := sessionProviderFor(cfg, launch.AgentName, launch.Definition)
	if err != nil {
		return nil, err
	}
	previous, err := snapshotSessions(provider, launch, true)
	if err != nil {
		return nil, err
	}
	return &discoveredSessionState{provider: provider, launch: launch, previous: previous}, nil
}

func (d *discoveredSessionState) paneSession(prompt, promptFile string) func() (AgentSession, error) {
	if d == nil {
		return nil
	}
	launchFacts := d.launch
	launchFacts.Prompt = prompt
	launchFacts.PromptFile = promptFile
	launchStart := nowFn()
	return func() (AgentSession, error) {
		launchFacts.Start = launchStart
		ref, err := discoverLaunchSession(d.provider, launchFacts, d.previous)
		if err != nil {
			return AgentSession{}, err
		}
		return AgentSession{Agent: launchFacts.AgentName, Reference: ref}, nil
	}
}

func readFirstJSONLine(root, path string, limit int64) (line []byte, retry bool, err error) {
	file, err := fs.OpenRegularFileIfExists(root, path)
	if err != nil {
		return nil, false, err
	}
	if file == nil {
		return nil, true, nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return nil, false, err
	}
	first, _, complete := bytes.Cut(data, []byte("\n"))
	if !complete {
		return nil, int64(len(data)) < limit, nil
	}
	return first, false, nil
}

func scanUnseenSessions(ids iter.Seq[string], previous, settled map[string]struct{}, check func(string) (match, retry bool, err error)) ([]string, error) {
	var sessions []string
	var readErr error
	for id := range ids {
		if _, ok := previous[id]; ok {
			continue
		}
		if _, ok := settled[id]; ok {
			continue
		}
		match, retry, err := check(id)
		if err != nil {
			readErr = err
			continue
		}
		if match {
			sessions = append(sessions, id)
		} else if !retry {
			settled[id] = struct{}{}
		}
	}
	if len(sessions) == 0 && readErr != nil {
		return nil, readErr
	}
	slices.Sort(sessions)
	return sessions, nil
}

type generatedSessionProvider struct {
	mode      string
	resumable bool
}

type allocatedSessionProvider struct{}

func init() {
	registerSessionProvider(generatedSessionProvider{mode: "generated", resumable: true})
	registerSessionProvider(generatedSessionProvider{mode: "none", resumable: false})
	registerSessionProvider(allocatedSessionProvider{})
}

func (p generatedSessionProvider) Mode() string    { return p.mode }
func (p generatedSessionProvider) Resumable() bool { return p.resumable }

func (generatedSessionProvider) Allocate(sessionLaunch) (string, error) { return newUUID(), nil }

func (allocatedSessionProvider) Mode() string    { return "allocated" }
func (allocatedSessionProvider) Resumable() bool { return true }

func (allocatedSessionProvider) Allocate(l sessionLaunch) (string, error) {
	return allocateAgentSession(l)
}

func (allocatedSessionProvider) RequireAllocator(l sessionLaunch) error {
	cmd0 := l.Definition.Allocate.Command[0]
	prog, err := resolveHelperProgram(l, cmd0)
	if err != nil {
		return err
	}
	if prog == nil {
		return agentNotInPathError(cmd0)
	}
	return nil
}

type sessionDirectoryMismatch struct{ error }

func matchesSessionDirectory(actual, expected string) bool {
	if !filepath.IsAbs(actual) {
		return false
	}
	want, err := os.Stat(expected)
	if err != nil || !want.IsDir() {
		return false
	}
	got, err := os.Stat(actual)
	return err == nil && got.IsDir() && os.SameFile(got, want)
}
