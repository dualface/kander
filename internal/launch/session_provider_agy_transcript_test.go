package launch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const agyTestPrompt = "Read the UTF-8 task file /tmp/kander-task-start-123.md and follow it."

// agyBrainDir is the brain directory below the current test home.
func agyBrainDir(t *testing.T) string {
	t.Helper()
	root, err := agyBrainRoot()
	testassert.NoErr(t, err)
	return root
}

// agyHome points the user home at a temporary directory and returns the brain
// directory below it.
func agyHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return agyBrainDir(t)
}

// agyTranscriptLine is the first transcript line agy writes for a user request,
// followed by the newline that ends it.
func agyTranscriptLine(request string) string {
	return agyTranscriptRecord("USER_EXPLICIT", "USER_INPUT", "<USER_REQUEST>\n"+request+"\n</USER_REQUEST>") + "\n"
}

func agyTranscriptRecord(source, kind, content string) string {
	data, err := json.Marshal(map[string]any{"source": source, "type": kind, "content": content, "step_index": 0})
	if err != nil {
		panic(err)
	}
	return string(data)
}

func agyTranscriptPath(root, id string) string {
	return filepath.Join(root, id, ".system_generated", "logs", "transcript.jsonl")
}

func writeAgyTranscript(t *testing.T, root, id, firstLine string) string {
	t.Helper()
	path := agyTranscriptPath(root, id)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testassert.NoErr(t, os.WriteFile(path, []byte(firstLine), 0o600))
	return path
}

func newAgyScan(root string, previous map[string]struct{}, prompt string) *agyTranscriptScan {
	return &agyTranscriptScan{root: root, previous: previous, prompt: prompt, settled: map[string]struct{}{}}
}

// discoverNewAgySession runs Antigravity conversation discovery for a launch
// that sent prompt, with the given wait.
func discoverNewAgySession(previous map[string]struct{}, prompt string, wait time.Duration) (string, error) {
	def := &config.AgentSessionDefinition{Mode: "hook:agy-transcript"}
	l := sessionLaunch{TaskID: "task", Prompt: prompt, Definition: def, Budget: fixedBudget(wait)}
	return discoverLaunchSession(mustSessionProvider(def), l, previous)
}

// frozenDiscoveryClock makes discovery waits take no real time.
func frozenDiscoveryClock(t *testing.T) {
	t.Helper()
	previousNow, previousSleep := nowFn, sleepFn
	t.Cleanup(func() { nowFn, sleepFn = previousNow, previousSleep })
	clock := time.Unix(1_800_000_000, 0)
	nowFn = func() time.Time { return clock }
	sleepFn = func(d time.Duration) { clock = clock.Add(d) }
}

func TestAgyProviderDeclaresOnlyDiscovery(t *testing.T) {
	provider := mustSessionProvider(&config.AgentSessionDefinition{Mode: "hook:agy-transcript"})
	testassert.True(t, provider.Resumable(), "an agy conversation can be resumed")
	_, ok := provider.(sessionDiscoverer)
	testassert.True(t, ok, "agy sessions are discovered after start")
	if _, ok := provider.(sessionAllocator); ok {
		t.Fatal("agy has no id to give before launch")
	}
	discoverer := provider.(sessionDiscoverer)
	if !discoverer.Persists() || discoverer.Wait(sessionLaunch{}) != 30*time.Second {
		t.Fatalf("persists=%v wait=%v", discoverer.Persists(), discoverer.Wait(sessionLaunch{}))
	}
	extended := sessionLaunch{Budget: func(d time.Duration) time.Duration { return max(d, 120*time.Second) }}
	testassert.Eq(t, discoverer.Wait(extended), 120*time.Second, "extended launch timeouts must raise the wait")
}

func TestAgySnapshotToleratesMissingRoot(t *testing.T) {
	agyHome(t)
	def := &config.AgentSessionDefinition{Mode: "hook:agy-transcript"}
	previous, err := sessionDiscoverSnapshot(def, "task", true, nil, "", fixedBudget(time.Second))
	testassert.False(t, err != nil || len(previous) != 0, "previous=%v err=%v", previous, err)
}

func TestAgyDiscoveryPicksTheNewConversationOfTheLaunchInstruction(t *testing.T) {
	root := agyHome(t)
	def := &config.AgentSessionDefinition{Mode: "hook:agy-transcript"}
	// An earlier launch of the same task used the same instruction text.
	writeAgyTranscript(t, root, "0d1c-old", agyTranscriptLine(agyTestPrompt))
	previous, err := sessionDiscoverSnapshot(def, "task", true, nil, "", fixedBudget(time.Second))
	testassert.NoErr(t, err)
	want := map[string]struct{}{"0d1c-old": {}}
	testassert.True(t, reflect.DeepEqual(previous, want), "previous=%v", previous)
	writeAgyTranscript(t, root, "1a2b-mine", agyTranscriptLine(agyTestPrompt))
	writeAgyTranscript(t, root, "3c4d-other-task", agyTranscriptLine("Read the UTF-8 task file /tmp/kander-other-start-456.md and follow it."))
	writeAgyTranscript(t, root, "5e6f-assistant", agyTranscriptRecord("MODEL", "PLANNER_RESPONSE", "<USER_REQUEST>\n"+agyTestPrompt+"\n</USER_REQUEST>")+"\n")
	writeAgyTranscript(t, root, "7a8b-garbage", "not json\n")
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "stray-file"), nil, 0o600))
	l := sessionLaunch{TaskID: "task", Prompt: agyTestPrompt, Definition: def, Budget: fixedBudget(time.Second)}
	got, err := discoverLaunchSession(mustSessionProvider(def), l, previous)
	testassert.False(t, err != nil || got != "1a2b-mine", "got=%q err=%v", got, err)
}

func TestAgyScanMatchesOnlyTheExactRequest(t *testing.T) {
	root := agyHome(t)
	for id, line := range map[string]string{
		"exact":         agyTranscriptLine(agyTestPrompt),
		"extra-text":    agyTranscriptLine(agyTestPrompt + " Also do something else."),
		"leading-text":  agyTranscriptLine("Please " + agyTestPrompt),
		"plan-prefix":   agyTranscriptLine("/plan " + agyTestPrompt),
		"no-open-tag":   agyTranscriptRecord("USER_EXPLICIT", "USER_INPUT", agyTestPrompt+"\n</USER_REQUEST>") + "\n",
		"unclosed":      agyTranscriptRecord("USER_EXPLICIT", "USER_INPUT", "<USER_REQUEST>\n"+agyTestPrompt) + "\n",
		"model-source":  agyTranscriptRecord("MODEL", "USER_INPUT", "<USER_REQUEST>\n"+agyTestPrompt+"\n</USER_REQUEST>") + "\n",
		"wrong-type":    agyTranscriptRecord("USER_EXPLICIT", "PLANNER_RESPONSE", "<USER_REQUEST>\n"+agyTestPrompt+"\n</USER_REQUEST>") + "\n",
		"empty-content": agyTranscriptRecord("USER_EXPLICIT", "USER_INPUT", "") + "\n",
	} {
		writeAgyTranscript(t, root, id, line)
	}
	scan := newAgyScan(root, map[string]struct{}{}, agyTestPrompt)
	got, err := scan.Candidates(t.Context())
	testassert.False(t, err != nil || !reflect.DeepEqual(got, []string{"exact"}), "got=%q err=%v", got, err)
	testassert.HasKey(t, scan.settled, "plan-prefix", "a conversation that can never match is not read again")
}

func TestAgyScanAcceptsClientMetadataAfterTheRequest(t *testing.T) {
	root := agyHome(t)
	line := agyTranscriptRecord("USER_EXPLICIT", "USER_INPUT", "<USER_REQUEST>\n"+agyTestPrompt+"\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nworkspace: /tmp/w\n</ADDITIONAL_METADATA>") + "\n"
	writeAgyTranscript(t, root, "with-metadata", line)
	got, err := newAgyScan(root, map[string]struct{}{}, agyTestPrompt).Candidates(t.Context())
	testassert.False(t, err != nil || !reflect.DeepEqual(got, []string{"with-metadata"}), "got=%q err=%v", got, err)
}

func TestAgyScanRetriesAFirstLineStillBeingWritten(t *testing.T) {
	root := agyHome(t)
	line := agyTranscriptLine(agyTestPrompt)
	path := writeAgyTranscript(t, root, "cccc", strings.TrimSuffix(line, "\n"))
	scan := newAgyScan(root, map[string]struct{}{}, agyTestPrompt)
	got, err := scan.Candidates(t.Context())
	testassert.False(t, err != nil || len(got) != 0, "partial first line: got=%q err=%v", got, err)
	testassert.NoKey(t, scan.settled, "cccc", "a partial first line must be read again")
	testassert.NoErr(t, os.WriteFile(path, []byte(line), 0o600))
	got, err = scan.Candidates(t.Context())
	testassert.False(t, err != nil || !reflect.DeepEqual(got, []string{"cccc"}), "complete first line: got=%q err=%v", got, err)
}

func TestAgyScanRetriesAConversationWithoutATranscriptYet(t *testing.T) {
	root := agyHome(t)
	testassert.NoErr(t, os.MkdirAll(filepath.Join(root, "dddd"), 0o700))
	scan := newAgyScan(root, map[string]struct{}{}, agyTestPrompt)
	got, err := scan.Candidates(t.Context())
	testassert.False(t, err != nil || len(got) != 0, "got=%q err=%v", got, err)
	testassert.NoKey(t, scan.settled, "dddd", "a missing transcript must be looked for again")
	writeAgyTranscript(t, root, "dddd", agyTranscriptLine(agyTestPrompt))
	got, err = scan.Candidates(t.Context())
	testassert.False(t, err != nil || !reflect.DeepEqual(got, []string{"dddd"}), "got=%q err=%v", got, err)
}

func TestAgyScanSettlesAnOverlongFirstLine(t *testing.T) {
	root := agyHome(t)
	writeAgyTranscript(t, root, "long", strings.Repeat("x", agyTranscriptHeaderLimit+1))
	scan := newAgyScan(root, map[string]struct{}{}, agyTestPrompt)
	got, err := scan.Candidates(t.Context())
	testassert.False(t, err != nil || len(got) != 0, "got=%q err=%v", got, err)
	testassert.HasKey(t, scan.settled, "long", "a first line past the limit can never be the launch instruction")
}

func TestAgyScanDoesNotFollowASymbolicLinkTranscript(t *testing.T) {
	testkit.SkipOnWindows(t, "creating symbolic links needs a privilege on Windows")
	root := agyHome(t)
	target := filepath.Join(t.TempDir(), "elsewhere.jsonl")
	testassert.NoErr(t, os.WriteFile(target, []byte(agyTranscriptLine(agyTestPrompt)), 0o600))
	link := agyTranscriptPath(root, "linked")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(link), 0o700))
	testassert.NoErr(t, os.Symlink(target, link))
	got, err := newAgyScan(root, map[string]struct{}{}, agyTestPrompt).Candidates(t.Context())
	testassert.False(t, len(got) != 0 || err == nil, "a linked transcript must be refused: got=%q err=%v", got, err)
}

func TestAgyScanIgnoresASymbolicLinkConversationDirectory(t *testing.T) {
	testkit.SkipOnWindows(t, "creating symbolic links needs a privilege on Windows")
	root := agyHome(t)
	real := filepath.Join(t.TempDir(), "real")
	writeAgyTranscript(t, real, "inner", agyTranscriptLine(agyTestPrompt))
	testassert.NoErr(t, os.MkdirAll(root, 0o700))
	testassert.NoErr(t, os.Symlink(filepath.Join(real, "inner"), filepath.Join(root, "linked-dir")))
	got, err := newAgyScan(root, map[string]struct{}{}, agyTestPrompt).Candidates(t.Context())
	testassert.False(t, err != nil || len(got) != 0, "a linked conversation directory must be ignored: got=%q err=%v", got, err)
}

func TestAgyDiscoveryRejectsSeveralMatchingConversations(t *testing.T) {
	root := agyHome(t)
	writeAgyTranscript(t, root, "aaaa", agyTranscriptLine(agyTestPrompt))
	writeAgyTranscript(t, root, "bbbb", agyTranscriptLine(agyTestPrompt))
	_, err := discoverNewAgySession(map[string]struct{}{}, agyTestPrompt, time.Second)
	testassert.False(t, err == nil || err.Error() != launchError("launch.multiple_new_sessions_appeared_during_launch", "2").Error(), "err=%v", err)
}

func TestAgyDiscoveryTimesOutWithoutAMatchingConversation(t *testing.T) {
	root := agyHome(t)
	writeAgyTranscript(t, root, "aaaa", agyTranscriptLine("Read the UTF-8 task file /tmp/other.md and follow it."))
	frozenDiscoveryClock(t)
	_, err := discoverNewAgySession(map[string]struct{}{}, agyTestPrompt, time.Second)
	testassert.False(t, err == nil || err.Error() != launchError("launch.the_newly_started_session_has_not_appeared_yet").Error(), "err=%v", err)
}

func TestAgyDiscoveryBindsNothingWithoutALaunchInstruction(t *testing.T) {
	root := agyHome(t)
	writeAgyTranscript(t, root, "aaaa", agyTranscriptLine(""))
	frozenDiscoveryClock(t)
	got, err := discoverNewAgySession(map[string]struct{}{}, "", time.Second)
	testassert.False(t, err == nil, "an empty instruction bound %q", got)
}

// writeUnreadableAgyTranscript writes a transcript of the launch that this user
// cannot open.
func writeUnreadableAgyTranscript(t *testing.T, root, id string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file mode 0 does not deny reads on Windows or to root")
	}
	testassert.NoErr(t, os.Chmod(writeAgyTranscript(t, root, id, agyTranscriptLine(agyTestPrompt)), 0))
}

func TestAgyDiscoveryReadsPastAnUnreadableTranscript(t *testing.T) {
	root := agyHome(t)
	writeUnreadableAgyTranscript(t, root, "eeee")
	writeAgyTranscript(t, root, "ffff", agyTranscriptLine(agyTestPrompt))
	got, err := discoverNewAgySession(map[string]struct{}{}, agyTestPrompt, time.Second)
	testassert.False(t, err != nil || got != "ffff", "got=%q err=%v", got, err)
}

func TestAgyDiscoveryReportsTheReadErrorWithoutAMatch(t *testing.T) {
	root := agyHome(t)
	writeUnreadableAgyTranscript(t, root, "eeee")
	frozenDiscoveryClock(t)
	testassert.ErrIs(t, testassert.ErrOf(discoverNewAgySession(map[string]struct{}{}, agyTestPrompt, time.Second)), os.ErrPermission)
}

// scriptedScan returns one scripted result per poll and the last one after that.
type scriptedScan struct {
	results []scanResult
	polls   int
}

type scanResult struct {
	ids []string
	err error
}

func (s *scriptedScan) Candidates(context.Context) ([]string, error) {
	r := s.results[min(s.polls, len(s.results)-1)]
	s.polls++
	return r.ids, r.err
}

var testFailures = discoveryFailures{
	None:    "launch.the_newly_started_session_has_not_appeared_yet",
	Several: "launch.multiple_new_sessions_appeared_during_launch",
}

// recordSleeps replaces the clock with one that only moves when slept on.
func recordSleeps(t *testing.T) *[]time.Duration {
	t.Helper()
	previousNow, previousSleep := nowFn, sleepFn
	t.Cleanup(func() { nowFn, sleepFn = previousNow, previousSleep })
	clock := time.Unix(1_800_000_000, 0)
	var slept []time.Duration
	nowFn = func() time.Time { return clock }
	sleepFn = func(d time.Duration) {
		slept = append(slept, d)
		clock = clock.Add(d)
	}
	return &slept
}

func TestWaitForSessionCandidatesReturnsTheOnlyCandidateAtOnce(t *testing.T) {
	slept := recordSleeps(t)
	got, err := waitForSessionCandidates(&scriptedScan{results: []scanResult{{ids: []string{"only"}}}}, time.Minute, time.Second, testFailures)
	if err != nil || got != "only" || len(*slept) != 0 {
		t.Fatalf("got=%q err=%v slept=%v", got, err, *slept)
	}
}

func TestWaitForSessionCandidatesFailsAtOnceOnSeveralCandidates(t *testing.T) {
	slept := recordSleeps(t)
	_, err := waitForSessionCandidates(&scriptedScan{results: []scanResult{{ids: []string{"a", "b", "c"}}}}, time.Minute, time.Second, testFailures)
	want := launchError(testFailures.Several, "3").Error()
	if err == nil || err.Error() != want || len(*slept) != 0 {
		t.Fatalf("err=%v want=%q slept=%v", err, want, *slept)
	}
}

func TestWaitForSessionCandidatesRetriesUntilTheWaitEndsWithTheNoneError(t *testing.T) {
	slept := recordSleeps(t)
	scan := &scriptedScan{results: []scanResult{{}}}
	_, err := waitForSessionCandidates(scan, 3*time.Second, time.Second, testFailures)
	want := launchError(testFailures.None).Error()
	testassert.False(t, err == nil || err.Error() != want, "err=%v want=%q", err, want)
	if scan.polls != 3 || !slices.Equal(*slept, []time.Duration{time.Second, time.Second, time.Second}) {
		t.Fatalf("polls=%d slept=%v", scan.polls, *slept)
	}
}

func TestWaitForSessionCandidatesKeepsTheLastScanError(t *testing.T) {
	recordSleeps(t)
	boom := errors.New("scan failed")
	scan := &scriptedScan{results: []scanResult{{err: errors.New("earlier")}, {err: boom}}}
	testassert.ErrIs(t, testassert.ErrOf(waitForSessionCandidates(scan, 2*time.Second, time.Second, testFailures)), boom)
}

func TestWaitForSessionCandidatesFindsACandidateAfterRetries(t *testing.T) {
	slept := recordSleeps(t)
	scan := &scriptedScan{results: []scanResult{{}, {err: errors.New("transient")}, {ids: []string{"late"}}}}
	got, err := waitForSessionCandidates(scan, time.Minute, 250*time.Millisecond, testFailures)
	if err != nil || got != "late" || len(*slept) != 2 {
		t.Fatalf("got=%q err=%v slept=%v", got, err, *slept)
	}
}

func TestWaitForSessionCandidatesWithoutWaitReportsNone(t *testing.T) {
	recordSleeps(t)
	scan := &scriptedScan{results: []scanResult{{ids: []string{"never-read"}}}}
	_, err := waitForSessionCandidates(scan, 0, time.Second, testFailures)
	want := launchError(testFailures.None).Error()
	testassert.False(t, err == nil || err.Error() != want || scan.polls != 0, "err=%v polls=%d", err, scan.polls)
}

// Every discovering provider uses the shared loop and so waits at least one
// poll: its wait is positive even before the launch budget raises it.
func TestSessionProvidersWaitAtLeastOnePoll(t *testing.T) {
	for mode, provider := range sessionProviders {
		discoverer, ok := provider.(sessionDiscoverer)
		if !ok {
			continue
		}
		l := sessionLaunch{Definition: &config.AgentSessionDefinition{Mode: mode, Discovery: devinDiscovery(t)}}
		if discoverer.Wait(l) <= 0 || discoverer.Interval(l) <= 0 {
			t.Errorf("%s: wait=%v interval=%v", mode, discoverer.Wait(l), discoverer.Interval(l))
		}
	}
}

// The hook list in internal/config and the providers here describe the same
// mechanisms: one provider per hook, with the capabilities the flags declare.
// ResolveEmptyReference is not compared: the resolver capability is not ported
// to this branch, and internal/liveness is the only consumer of that flag.
func TestSessionProvidersMatchTheRegisteredHooks(t *testing.T) {
	for _, hook := range config.RegisteredSessionHooks() {
		mode := "hook:" + hook.Name
		provider, ok := sessionProviders[mode]
		if !ok {
			t.Errorf("hook %q has no session provider", hook.Name)
			continue
		}
		def := &config.AgentSessionDefinition{Mode: mode}
		_, allocates := provider.(sessionAllocator)
		_, discovers := provider.(sessionDiscoverer)
		for _, check := range []struct {
			what     string
			provider bool
			flag     bool
		}{
			{"allocate before start", allocates, hook.AllocateBeforeStart},
			{"discover after start", discovers, hook.DiscoverAfterStart},
			{"persist after start", sessionPersists(provider), hook.PersistAfterStart},
			{"config allocate helper", allocates, config.SessionAllocatesBeforeStart(def)},
			{"config discover helper", discovers, config.SessionDiscoversAfterStart(def)},
			{"config persist helper", sessionPersists(provider), config.SessionPersistsAfterStart(def)},
		} {
			testassert.CheckEq(t, check.provider, check.flag, "hook %q: %s is %v in the provider and %v in config", hook.Name, check.what, check.provider, check.flag)
		}
	}
	for mode, provider := range sessionProviders {
		name, isHook := config.ParseSessionHook(mode)
		_, registered := config.LookupSessionHook(mode)
		testassert.CheckFalse(t, isHook && !registered, "provider %q is not registered in config", name)
		testassert.CheckEq(t, provider.Mode(), mode, "provider registered as")
	}
	// discovered is a plain mode, not a hook, with the same discovery flags.
	def := &config.AgentSessionDefinition{Mode: "discovered"}
	testassert.CheckFalse(t, !config.SessionDiscoversAfterStart(def) || !sessionDiscovers(sessionProviders["discovered"]) || !config.SessionPersistsAfterStart(def) || !sessionPersists(sessionProviders["discovered"]), "discovered provider and config flags disagree")
}

func TestOnlyTheNoneProviderIsNotResumable(t *testing.T) {
	for mode, provider := range sessionProviders {
		testassert.CheckEq(t, provider.Resumable(), (mode != "none"))
	}
}

// An unknown agent is reported as an unavailable agent, never as an
// unsupported one.
func TestMissingSessionProviderReportsTheUnavailableAgent(t *testing.T) {
	cfg := config.DefaultConfig()
	want := config.UnavailableAgentError("ghost").Error()
	for name, call := range map[string]func() error{
		"new session": func() error { _, err := newAgentSession("ghost", nil, cfg); return err },
		"arguments": func() error {
			_, err := expandAgentInvocation("ghost", "", "", AgentSession{Agent: "ghost"}, false, cfg)
			return err
		},
	} {
		err := call()
		testassert.CheckFalse(t, err == nil || err.Error() != want || strings.Contains(err.Error(), "unsupported"), "%s: err=%v, want %q", name, err, want)
	}
}

// promptProvider records the launch facts it is handed.
type promptProvider struct{ seen *sessionLaunch }

func (promptProvider) Mode() string    { return "test-prompt" }
func (promptProvider) Resumable() bool { return true }
func (promptProvider) Persists() bool  { return false }
func (promptProvider) Snapshot(sessionLaunch) (map[string]struct{}, error) {
	return map[string]struct{}{}, nil
}
func (p promptProvider) Scan(l sessionLaunch, _ map[string]struct{}) (sessionScan, error) {
	*p.seen = l
	return &scriptedScan{results: []scanResult{{ids: []string{"seen"}}}}, nil
}
func (promptProvider) Wait(sessionLaunch) time.Duration     { return time.Second }
func (promptProvider) Interval(sessionLaunch) time.Duration { return time.Second }
func (promptProvider) Failures() discoveryFailures          { return testFailures }

func TestDiscoveryHandsTheLaunchPromptToTheProvider(t *testing.T) {
	recordSleeps(t)
	var seen sessionLaunch
	provider := promptProvider{seen: &seen}
	sessionProviders[provider.Mode()] = provider
	t.Cleanup(func() { delete(sessionProviders, provider.Mode()) })
	l := sessionLaunch{TaskID: "task-1", Prompt: "read the task file", CWD: "/work"}
	id, err := discoverLaunchSession(provider, l, nil)
	testassert.False(t, err != nil || id != "seen", "id=%q err=%v", id, err)
	testassert.False(t, seen.Prompt != "read the task file" || seen.TaskID != "task-1" || seen.CWD != "/work", "provider saw %+v", seen)
}

func TestRegisteringASessionProviderTwiceFails(t *testing.T) {
	defer func() {
		testassert.NotNil(t, recover(), "a duplicate session provider was accepted")
	}()
	registerSessionProvider(generatedSessionProvider{mode: "generated", resumable: true})
}

type breakpointRig struct {
	mu          sync.Mutex
	now         time.Time
	srv         *server.Server
	httpServer  *httptest.Server
	repoDir     string
	target      *remote.Session
	requester   *remote.Session
	projectName string
	hostName    string
}

func (r *breakpointRig) clock() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now
}

func (r *breakpointRig) advance(d time.Duration) {
	r.mu.Lock()
	r.now = r.now.Add(d)
	r.mu.Unlock()
}

func (r *breakpointRig) heartbeatTarget(t *testing.T) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(r.target.Client.Heartbeat(t.Context(), api.HostHeartbeat{ClientID: r.target.Client.ClientID(), Name: r.hostName, WorkerID: "worker-" + r.hostName, Version: "test", Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: []api.HostProject{{Project: r.projectName, Agents: []string{"codex", "claude"}, Launchers: []string{"tmux-session"}}}}, 0)), "heartbeat failed")
}

func newBreakpointRig(t *testing.T) *breakpointRig {
	t.Helper()
	prevWorker := ensureRemoteWorker
	ensureRemoteWorker = func(string) (string, error) { return "", nil }
	t.Cleanup(func() { ensureRemoteWorker = prevWorker })

	rig := &breakpointRig{
		now:         time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
		projectName: "bp-project",
		hostName:    "host-bp",
	}
	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:     rig.clock,
	})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	rig.srv = srv
	rig.httpServer = httpServer

	// Initialize a minimal git repo with an origin remote so the project
	// supports distributed start orders.
	repoDir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"remote", "add", "origin", "https://example.invalid/bp-project.git"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		out, err := cmd.CombinedOutput()
		testassert.False(t, err != nil, "git %v: %v\n%s", args, err, out)
	}
	rig.repoDir = repoDir
	t.Setenv(board.EnvBoardDir, filepath.Join(t.TempDir(), "forbidden-board"))

	openSession := func(homeName string) *remote.Session {
		t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), homeName))
		cfg := config.DefaultConfig()
		cfg.Server.URL = httpServer.URL
		cfg.Project.Name = rig.projectName
		s, err := remote.Open(t.Context(), cfg, repoDir)
		testassert.NoErr(t, err, "open %s session: %v", homeName, err)
		return s
	}
	rig.target = openSession("target-home")
	rig.requester = openSession("requester-home")
	rig.heartbeatTarget(t)
	return rig
}

func (r *breakpointRig) acceptOrder(t *testing.T, slug string) (api.Task, api.StartOrder) {
	t.Helper()
	task := readyCard(t, r.requester, slug, "")
	order, err := r.requester.Project.CreateStartOrder(t.Context(), "", api.NewStartOrder{TaskID: task.TaskID, Host: r.hostName})
	testassert.NoErr(t, err, "CreateStartOrder(%s): %v", slug, err)
	accepted, err := r.target.Project.AcceptStartOrder(t.Context(), "", order.ID)
	testassert.NoErr(t, err, "AcceptStartOrder(%s): %v", slug, err)
	testassert.False(t, accepted.State != api.StartOrderAccepted || accepted.Generation != 0, "expected accepted unbound order, got %+v", accepted)
	return task, accepted
}

// TestStartOrderBreakpointFreezeBeforeClaimBind covers the PMQA-001 crash cut
// between local freezeRemoteLaunch (saving durable claim-pending receipt with
// frozen ClaimKey) and server Claim: the order stays accepted/unbound (gen=0)
// and worker settle (FailStartOrder) cleanly transitions it to failed.
func TestStartOrderBreakpointFreezeBeforeClaimBind(t *testing.T) {
	rig := newBreakpointRig(t)
	task, order := rig.acceptOrder(t, "bp-freeze-before-bind")

	req := api.ClaimRequest{
		ClientID:       rig.target.Client.ClientID(),
		ExecutionID:    "exec-freeze-cut",
		Owner:          "codex",
		PolicyRevision: rig.target.PolicyRevision(),
		BranchMode:     rig.target.BranchMode(),
		StartOrderID:   order.ID,
		Start:          &api.StartInput{Session: "codex pending"},
	}
	journal, _, err := rig.target.BeginAction("bp-freeze-cut", task.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, freezeRemoteLaunch(journal, task.TaskID, req, nil, false, ""))
	testassert.NoErr(
		// Crash cut BEFORE claimJournaled: persist and release journal lock.
		t, journal.Close())

	saved, found, err := rig.target.PeekAction("bp-freeze-cut", task.TaskID)
	testassert.False(t, err != nil || !found || saved.Phase != "claim-pending" || saved.ClaimKey == "", "expected frozen claim-pending journal on disk, got found=%v val=%+v err=%v", found, saved, err)
	currentOrder, err := rig.target.Project.StartOrder(t.Context(), order.ID)
	testassert.NoErr(t, err)
	testassert.False(t, currentOrder.State != api.StartOrderAccepted || currentOrder.Generation != 0, "crash before Claim must leave order accepted and unbound, got %+v", currentOrder)
	// Worker settle reports pre-claim failure cleanly on unbound order.
	failed, err := rig.target.Project.FailStartOrder(t.Context(), "", order.ID, api.StartOrderFailure{Code: "launch_failed", Message: "crashed after freeze before claim"})
	testassert.NoErr(t, err, "FailStartOrder on unbound order failed")
	testassert.False(t, failed.State != api.StartOrderFailed || failed.Generation != 0, "expected failed unbound order, got %+v", failed)
}

// TestStartOrderBreakpointBoundClaimPendingRecoversViaRollback covers the
// PMQA-001 crash cut after server Claim bound Generation=1 while the durable
// receipt is still claim-pending (AgentCommandPending): FailStartOrder is
// refused on the bound order, and recoverRemoteLaunch replays the frozen
// ClaimKey, proves no executor was delivered, and rolls back the generation,
// failing the order with OrderReasonRolledBack.
func TestStartOrderBreakpointBoundClaimPendingRecoversViaRollback(t *testing.T) {
	rig := newBreakpointRig(t)
	task, order := rig.acceptOrder(t, "bp-bound-claim-pending")

	req := api.ClaimRequest{
		ClientID:       rig.target.Client.ClientID(),
		ExecutionID:    "exec-bound-pending",
		Owner:          "codex",
		PolicyRevision: rig.target.PolicyRevision(),
		BranchMode:     rig.target.BranchMode(),
		StartOrderID:   order.ID,
		Start:          &api.StartInput{Session: "codex pending"},
	}
	journal, _, err := rig.target.BeginAction("bp-bound-pending", task.TaskID)
	testassert.NoErr(t, err)
	journal.Value.ExecutionID = req.ExecutionID
	testassert.NoErr(t, freezeRemoteLaunch(journal, task.TaskID, req, nil, false, ""))
	grant, err := claimJournaled(t.Context(), rig.target, journal, nil)
	if err != nil {
		_ = journal.Close()
		t.Fatal(err)
	}
	testassert.
		// Crash cut BEFORE advancing receipt to launching.
		NoErr(t, journal.Close())

	// Bound order refuses worker FailStartOrder.
	if _, err := rig.target.Project.FailStartOrder(t.Context(), "", order.ID, api.StartOrderFailure{Code: "launch_failed"}); !api.IsCode(err, api.CodeStartOrderRefused) {
		t.Fatalf("expected CodeStartOrderRefused on bound order, got %v", err)
	}
	// Recovery child reopens the frozen claim-pending journal and rolls back.
	reopened, fresh, err := rig.target.BeginAction("bp-bound-pending", task.TaskID)
	testassert.False(t, err != nil || fresh, "expected reopened existing journal, fresh=%v err=%v", fresh, err)
	defer reopened.Close()
	testassert.Err(t, recoverRemoteLaunch(t.Context(), rig.target, reopened), "expected reconciled-no-executor error from recoverRemoteLaunch")
	testassert.Eq(t, reopened.Value.Phase, "failed", "expected journal phase=failed after unlaunched rollback,")
	afterOrder, err := rig.target.Project.StartOrder(t.Context(), order.ID)
	testassert.NoErr(t, err)
	testassert.False(t, afterOrder.State != api.StartOrderFailed || afterOrder.Reason == nil || afterOrder.Reason.Code != api.OrderReasonRolledBack || afterOrder.Generation != grant.Claim.Generation, "expected failed(launch_rolled_back) bound order, got %+v", afterOrder)
}

// TestStartOrderBreakpointBoundLaunchingUnresolvedAndTakeoverRetires covers the
// PMQA-001 crash cut after saving the durable launching receipt (before confirm):
//   - worker FailStartOrder is refused on the bound order;
//   - recoverRemoteLaunch conservatively marks the journal unresolved without
//     rolling back or double-launching;
//   - standalone retirement after lease TTL expiry proceeds via explicit
//     user-authorized Takeover, superseding the order (OrderReasonSuperseded) and
//     advancing the card to Generation 2.
func TestStartOrderBreakpointBoundLaunchingUnresolvedAndTakeoverRetires(t *testing.T) {
	rig := newBreakpointRig(t)
	task, order := rig.acceptOrder(t, "bp-bound-launching")

	req := api.ClaimRequest{
		ClientID:       rig.target.Client.ClientID(),
		ExecutionID:    "exec-bound-launching",
		Owner:          "codex",
		PolicyRevision: rig.target.PolicyRevision(),
		BranchMode:     rig.target.BranchMode(),
		StartOrderID:   order.ID,
		Start:          &api.StartInput{Session: "codex pending"},
	}
	journal, _, err := rig.target.BeginAction("bp-bound-launching", task.TaskID)
	testassert.NoErr(t, err)
	journal.Value.ExecutionID = req.ExecutionID
	testassert.NoErr(t, freezeRemoteLaunch(journal, task.TaskID, req, nil, false, ""))
	grant, err := claimJournaled(t.Context(), rig.target, journal, nil)
	if err != nil {
		_ = journal.Close()
		t.Fatal(err)
	}
	// Crash after the command boundary but before ExecutionConfirm.
	journal.Value.Phase = "launching"
	journal.Value.AgentCommand = remote.AgentCommandSent
	if err := journal.SaveDurable(); err != nil {
		_ = journal.Close()
		t.Fatal(err)
	}
	testassert.NoErr(t, journal.Close())

	// Worker settle cannot fail a bound order.
	if _, err := rig.target.Project.FailStartOrder(t.Context(), "", order.ID, api.StartOrderFailure{Code: "launch_failed"}); !api.IsCode(err, api.CodeStartOrderRefused) {
		t.Fatalf("expected CodeStartOrderRefused on bound launching order, got %v", err)
	}

	// Recovery child sees Phase=launching, marks journal unresolved, and refuses
	// to roll back or start a second executor.
	reopened, fresh, err := rig.target.BeginAction("bp-bound-launching", task.TaskID)
	testassert.False(t, err != nil || fresh, "expected reopened existing journal, fresh=%v err=%v", fresh, err)
	err = recoverRemoteLaunch(t.Context(), rig.target, reopened)
	var unresolved *UnresolvedError
	if !errors.As(err, &unresolved) {
		_ = reopened.Close()
		t.Fatalf("expected UnresolvedError from recoverRemoteLaunch on launching journal, got %v", err)
	}
	if reopened.Value.Phase != "unresolved" {
		_ = reopened.Close()
		t.Fatalf("expected journal phase=unresolved, got %+v", reopened.Value)
	}
	testassert.NoErr(t, reopened.Close())

	// Even after advancing past HostOnlineWindow + StartOrderAcceptWindow + lease TTL,
	// automatic server sweep does NOT expire or host-lost-fail a bound order.
	rig.advance(180 * time.Second)
	rig.heartbeatTarget(t)
	stillBound, err := rig.requester.Project.StartOrder(t.Context(), order.ID)
	testassert.NoErr(t, err)
	testassert.False(t, stillBound.State != api.StartOrderAccepted || stillBound.Generation != grant.Claim.Generation, "bound order must remain accepted until explicit takeover, got %+v", stillBound)

	// Standalone retirement proceeds via explicit user-authorized Takeover once
	// the lease TTL expired, superseding the bound order and advancing to gen 2.
	shown, err := rig.requester.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	takeoverGrant, err := rig.requester.Project.Takeover(t.Context(), "", task.TaskID, api.ClaimRequest{
		ClientID:           rig.requester.Client.ClientID(),
		ExecutionID:        "exec-standalone-takeover",
		Owner:              "claude",
		PolicyRevision:     rig.requester.PolicyRevision(),
		BranchMode:         rig.requester.BranchMode(),
		Decision:           "user:authorized standalone takeover after launching crash",
		ExpectedGeneration: grant.Claim.Generation,
		ExpectedRevision:   shown.Revision,
	})
	testassert.NoErr(t, err, "standalone Takeover after lease TTL expiry failed")
	testassert.Eq(t, takeoverGrant.Claim.Generation, grant.Claim.Generation+1, "expected takeover generation=%d, got %d", grant.Claim.Generation+1, takeoverGrant.Claim.Generation)
	superseded, err := rig.requester.Project.StartOrder(t.Context(), order.ID)
	testassert.NoErr(t, err)
	testassert.False(t, superseded.State != api.StartOrderFailed || superseded.Reason == nil || superseded.Reason.Code != api.OrderReasonSuperseded, "expected bound order failed(superseded) after standalone Takeover, got %+v", superseded)
}

// Both observers reopen the same receipt after the starter releases its lock.
func TestStartOrderBreakpointRecoveryMatchesStopProof(t *testing.T) {
	for _, phase := range []string{"claim-pending", "launching", "prompt-attempted", "unresolved", "unknown"} {
		for _, window := range []string{"", "tmux:$1:@1:%1"} {
			for _, command := range []string{"", remote.AgentCommandPending, remote.AgentCommandSent} {
				t.Run(phase+"/"+window+"/"+command, func(t *testing.T) {
					checkRecoveryStopProof(t, phase, window, command)
				})
			}
		}
	}
}

func checkRecoveryStopProof(t *testing.T, phase, window, command string) {
	rig := newBreakpointRig(t)
	task, order := rig.acceptOrder(t, "bp-matrix")
	session := rig.target
	journal, _, err := session.BeginAction("task-launch", task.TaskID)
	testassert.NoErr(t, err)
	req := api.ClaimRequest{
		ClientID: session.Client.ClientID(), ExecutionID: journal.Value.ExecutionID, Owner: "codex",
		PolicyRevision: session.PolicyRevision(), BranchMode: session.BranchMode(),
		StartOrderID: order.ID, Start: &api.StartInput{Session: "codex pending"},
	}
	testassert.NoErr(t, freezeRemoteLaunch(journal, task.TaskID, req, nil, false, ""))
	testassert.NoErr(t, testassert.ErrOf(claimJournaled(t.Context(), session, journal, nil)))
	journal.Value.Phase, journal.Value.Window, journal.Value.AgentCommand = phase, window, command
	testassert.NoErr(t, journal.SaveDurable())
	testassert.NoErr(t, journal.Close())
	want := (phase == "claim-pending" || phase == "launching") && window == "" && command == remote.AgentCommandPending
	proof, err := session.TaskLaunchStopProof(t.Context(), remote.Credential{TaskID: task.TaskID, ExecutionID: req.ExecutionID})
	testassert.False(t, err != nil || proof.Stopped != want, "proof=%+v err=%v, want stopped=%t", proof, err, want)
	reopened, fresh, err := session.BeginAction("task-launch", task.TaskID)
	testassert.False(t, err != nil || fresh, "reopen: fresh=%t err=%v", fresh, err)
	defer reopened.Close()
	err = recoverRemoteLaunch(t.Context(), session, reopened)
	if want {
		after, readErr := session.Project.StartOrder(t.Context(), order.ID)
		testassert.False(t, readErr != nil || after.State != api.StartOrderFailed || after.Reason == nil || after.Reason.Code != api.OrderReasonRolledBack || reopened.Value.Phase != "failed", "rollback: order=%+v readErr=%v recovery=%v", after, readErr, err)
		return
	}
	requireUnresolved(t, err)
	testassert.Eq(t, reopened.Value.Phase, "unresolved", "phase")
}
