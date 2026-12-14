//go:build unix

package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const leaderPID = 4242

func fakeGroup() *launchedProcess {
	return &launchedProcess{cmd: &exec.Cmd{Process: &os.Process{Pid: leaderPID}}}
}

func member(start string) procInfo {
	return procInfo{ppid: 1, pgid: leaderPID, startTime: start, executable: "sleep"}
}

// injectTables serves the tables in order and repeats the last one.
func injectTables(t *testing.T, tables ...map[int]procInfo) *int {
	t.Helper()
	calls := 0
	injectRead(t, func(context.Context) (map[int]procInfo, error) {
		table := tables[min(calls, len(tables)-1)]
		calls++
		return table, nil
	})
	return &calls
}

func injectRead(t *testing.T, read func(context.Context) (map[int]procInfo, error)) {
	t.Helper()
	old := readProcessTable
	readProcessTable = read
	t.Cleanup(func() { readProcessTable = old })
}

func outcomes(e *processEvidence) map[string]string {
	result := map[string]string{}
	for _, m := range e.Members {
		result[fmt.Sprintf("%d/%s", m.PID, m.StartTime)] = m.Outcome
	}
	return result
}

func archivedEvidence(t *testing.T, root, runID string) (*processEvidence, string) {
	t.Helper()
	data, err := board.ReadReviewOriginal(root, runID, board.ReviewProcessEvidence)
	testassert.NoErr(t, err)
	evidence := testkit.UnmarshalJSON[processEvidence](t, data)
	return &evidence, string(data)
}

// reviewerChild replaces the fake codex exit with a script body.
func reviewerChild(t *testing.T, h *reviewHarness, body string) {
	t.Helper()
	writeFake(t, h.fake, strings.Replace(fakeCodex, "exit 0\n", body+"\nexit 0\n", 1))
}

func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		table, err := snapshotProcessTable(context.Background())
		testassert.NoErr(t, err)
		if info, ok := table[pid]; !ok || info.zombie {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("process %d survived", pid)
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(readFile(t, path)))
	testassert.NoErr(t, err)
	return pid
}

// releaseGate holds a background reviewer child on a FIFO until the recheck has observed it, so the child exits
// when the test lets it go and not when a timer runs out under load.
type releaseGate struct {
	t       *testing.T
	fifo    *os.File
	path    string
	pidFile string

	mu       sync.Mutex
	released bool
}

func newReleaseGate(t *testing.T, dir string) *releaseGate {
	t.Helper()
	g := &releaseGate{t: t, path: filepath.Join(dir, "release.fifo"), pidFile: filepath.Join(dir, "gated.pid")}
	testassert.NoErr(t, syscall.Mkfifo(g.path, 0o600))
	// The read-write open keeps the child's open from waiting for a writer and lets the release write without
	// waiting for the child to reach its read.
	fifo, err := os.OpenFile(g.path, os.O_RDWR, 0)
	testassert.NoErr(t, err)
	g.fifo = fifo
	// A failed test must not leave the child blocked either.
	t.Cleanup(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.release()
		_ = g.fifo.Close()
	})
	return g
}

// script starts the gated child in the background and records its PID before the reviewer leader exits.
func (g *releaseGate) script() string {
	return fmt.Sprintf("( read _ <%q ) >/dev/null 2>&1 &\nprintf '%%s\\n' \"$!\" > %q", g.path, g.pidFile)
}

// release lets the child exit. The caller holds g.mu.
func (g *releaseGate) release() {
	if g.released {
		return
	}
	g.released = true
	testassert.CheckNoErr(g.t, testassert.ErrOf(g.fifo.Write([]byte("\n"))), "releasing the gated child")
}

func (g *releaseGate) childPID() int {
	data, err := os.ReadFile(g.pidFile)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0
	}
	return pid
}

func childAlive(table map[int]procInfo, pid int) bool {
	info, ok := table[pid]
	return ok && !info.zombie
}

// read serves real snapshots. The first snapshot with a short deadline that holds the gated child releases it
// and is returned as taken, so that observation records the child. Later snapshots with a short deadline wait
// until the child is gone. The wait checks for cancellation between polls, and boundedProcessTable stops
// waiting for the caller at the snapshot deadline, so the wait limit is the caller's and not the hook's. The
// recheck takes such snapshots (at most recheckSnapshotLimit each), and so does a single observation without a
// recheck. The pre-check in processGroupHasLiveMembers and the tracker use processTableBudget, so they pass
// through untouched and cannot release the child before the first observation.
func (g *releaseGate) read(ctx context.Context) (map[int]procInfo, error) {
	deadline, bounded := ctx.Deadline()
	shortDeadline := bounded && time.Until(deadline) <= recheckSnapshotLimit
	table, err := snapshotProcessTable(ctx)
	if err != nil || !shortDeadline {
		return table, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	pid := g.childPID()
	if pid == 0 {
		return table, nil
	}
	if !g.released {
		if childAlive(table, pid) {
			g.release()
		}
		return table, nil
	}
	for childAlive(table, pid) && ctx.Err() == nil {
		time.Sleep(5 * time.Millisecond)
		if table, err = snapshotProcessTable(ctx); err != nil {
			return nil, err
		}
	}
	return table, nil
}

func TestChildExitingDuringRecheckIsNotLeftover(t *testing.T) {
	h, root, args := archiveHarness(t)
	gate := newReleaseGate(t, h.root)
	injectRead(t, gate.read)
	reviewerChild(t, h, gate.script())
	code, out, stderr := captureRun(t, args)
	testassert.False(t, code != 0 || !strings.Contains(out, "REPORT BODY"), "%d %q %s", code, out, stderr)
	evidence, _ := archivedEvidence(t, root, "stable")
	testassert.False(t, !evidence.Recheck.Performed || evidence.Cleanup.Sigkill != sigkillNotSent || !evidence.Cleanup.Collected, "%+v", evidence)
	testassert.NotEq(t, len(evidence.Members), 0, "the exiting child must be recorded")
	for _, m := range evidence.Members {
		testassert.Eq(t, m.Outcome, memberExited)
	}
}

// TestChildExitingLateInTheRecheckIsNotLeftover uses a real child that exits on its own about 700 ms after
// the leader, which is after the observations the recheck made before it used the full window. A real clock
// and the real process table drive it, and it runs on macOS too, where the table comes from ps.
func TestChildExitingLateInTheRecheckIsNotLeftover(t *testing.T) {
	h, root, args := archiveHarness(t)
	reviewerChild(t, h, "(sleep 0.7) >/dev/null 2>&1 &")
	code, out, stderr := captureRun(t, args)
	testassert.False(t, code != 0 || !strings.Contains(out, "REPORT BODY"), "%d %q %s", code, out, stderr)
	evidence, _ := archivedEvidence(t, root, "stable")
	testassert.False(t, !evidence.Recheck.Performed || evidence.Cleanup.Sigkill != sigkillNotSent || !evidence.Cleanup.Collected || evidence.Observation.Failed, "%+v", evidence)
	testassert.NotEq(t, len(evidence.Members), 0, "the exiting child must be recorded")
	for _, m := range evidence.Members {
		testassert.Eq(t, m.Outcome, memberExited)
	}
}

func TestLeftoverIsRejectedCollectedAndAttributed(t *testing.T) {
	h, root, args := archiveHarness(t)
	pidFile := filepath.Join(h.root, "child.pid")
	secret := "argv-secret-value"
	privateDir := filepath.Join(h.root, "private dir")
	testassert.NoErr(t, os.Mkdir(privateDir, 0o755))
	helper := filepath.Join(privateDir, "helper")
	writeFake(t, helper, "#!/bin/sh\nexec sleep 20\n")
	reviewerChild(t, h, fmt.Sprintf("%q %s >/dev/null 2>&1 &\nprintf '%%s\\n' \"$!\" > %q", helper, secret, pidFile))
	code, _, stderr := captureRun(t, args)
	location := "reviews/stable/" + board.ReviewProcessEvidence
	testassert.False(t, code != 2 || !strings.Contains(stderr, "background child processes") || !strings.Contains(stderr, location), "%d %s", code, stderr)
	pid := readPID(t, pidFile)
	waitProcessGone(t, pid)
	run, err := board.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.False(t, run.ExecutionStatus != "failed" || !strings.Contains(run.FailureReason, location), "%+v", run)
	testassert.NoErr(t, board.ReviewPublicationComplete(root, "stable"))
	evidence, raw := archivedEvidence(t, root, "stable")
	testassert.False(t, !evidence.Recheck.Performed || evidence.Cleanup.Sigkill != sigkillSent || !evidence.Cleanup.Collected, "%+v", evidence)
	var found *processMember
	for i, m := range evidence.Members {
		if m.PID == pid {
			found = &evidence.Members[i]
		}
	}
	testassert.False(t, found == nil || found.Outcome != memberLeftover || found.PGID != evidence.LeaderPID || found.PPID == 0 || found.StartTime == "" || found.Executable != "sleep" || found.ObservedAt == "", "%+v in %s", found, raw)
	for _, private := range []string{secret, h.root, "private dir"} {
		testassert.NotContains(t, raw, private, "evidence leaks")
	}
}

func TestStandaloneLeftoverPrintsEvidenceWithoutLocation(t *testing.T) {
	h := newCodexHarness(t)
	reviewerChild(t, h, "(sleep 20) >/dev/null 2>&1 &")
	code, _, stderr := h.defaultReview()
	testassert.False(t, code != 2 || !strings.Contains(stderr, "background child processes"), "%d %s", code, stderr)
	line := ""
	for candidate := range strings.SplitSeq(stderr, "\n") {
		if strings.HasPrefix(candidate, "process evidence: {") {
			line = strings.TrimPrefix(candidate, "process evidence: ")
		}
	}
	var evidence processEvidence
	err := json.Unmarshal([]byte(line), &evidence)
	testassert.False(t, err != nil, "%v in %s", err, stderr)
	testassert.False(t, len(evidence.Members) == 0 || evidence.Cleanup.Sigkill != sigkillSent, "%+v", evidence)
	testassert.NotContains(t, stderr, board.ReviewProcessEvidence, "no run, no location")
}

func TestSnapshotFailureRejectsAndRecordsTheFailure(t *testing.T) {
	h, root, args := archiveHarness(t)
	pidFile := filepath.Join(h.root, "child.pid")
	reviewerChild(t, h, fmt.Sprintf("(sleep 20) >/dev/null 2>&1 &\nprintf '%%s\\n' \"$!\" > %q", pidFile))
	injectRead(t, func(context.Context) (map[int]procInfo, error) { return nil, errors.New("snapshot refused") })
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 2 || !strings.Contains(stderr, "could not observe its processes"), "%d %s", code, stderr)
	evidence, _ := archivedEvidence(t, root, "stable")
	testassert.False(t, !evidence.Observation.Failed || !strings.Contains(evidence.Observation.Reason, "snapshot refused") || evidence.Cleanup.Sigkill != sigkillSent, "%+v", evidence)
	waitProcessGone(t, readPID(t, pidFile))
}

func TestAbnormalEndsSkipTheRecheck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script string
		code   int
		signal bool
	}{
		{"failed exit", "#!/bin/sh\ncat >/dev/null\n(sleep 20) >/dev/null 2>&1 &\nexit 3\n", 3, false},
		{"timeout", "#!/bin/sh\ncat >/dev/null\nsleep 20\n", 124, false},
		{"interrupt", "#!/bin/sh\ncat >/dev/null\nprintf started > \"$FAKE_CODEX_ARGV\"\nsleep 20\n", 130, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, root, args := archiveHarness(t)
			writeFake(t, h.fake, tc.script)
			if tc.code == 124 {
				t.Setenv("CODEX_REVIEW_MAX_RUNTIME_SECONDS", "1")
			}
			if tc.signal {
				go func() {
					for range 500 {
						if _, err := os.Stat(h.argvLog); err == nil {
							break
						}
						time.Sleep(10 * time.Millisecond)
					}
					_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
				}()
			}
			code, _, stderr := captureRun(t, args)
			testassert.Eq(t, code, tc.code, "%d %s", code, stderr)
			evidence, _ := archivedEvidence(t, root, "stable")
			testassert.False(t, evidence.Recheck.Performed || evidence.Cleanup.Sigkill != sigkillSent || len(evidence.Members) == 0, "%+v", evidence)
			for _, m := range evidence.Members {
				testassert.Eq(t, m.Outcome, memberNotRechecked)
			}
		})
	}
}

func TestOwnHelperIsRecordedButNotLeftover(t *testing.T) {
	h := newCursorHarness(t)
	t.Setenv("FAKE_CURSOR_OWN_CHILD", "1")
	code, _, stderr := h.review("cursor", "PMQA", "确认改动正确")
	testassert.False(t, code != 0 || !strings.Contains(stderr, `"outcome":"attributed"`), "%d %s", code, stderr)
}

func TestLateMemberIsLeftover(t *testing.T) {
	calls := injectTables(t,
		map[int]procInfo{100: member("a")},
		map[int]procInfo{100: member("a"), 200: member("b")},
		map[int]procInfo{200: member("b")},
	)
	collection, empty := observeReviewerGroup(fakeGroup(), true)
	got := outcomes(collection.evidence)
	if !collection.lingering || empty || got["100/a"] != memberExited || got["200/b"] != memberLeftover || *calls < 3 {
		t.Fatalf("%+v %v %d", collection, got, *calls)
	}
}

func TestReusedPIDInsideTheGroupIsLeftover(t *testing.T) {
	injectTables(t, map[int]procInfo{100: member("first")}, map[int]procInfo{100: member("second")})
	collection, _ := observeReviewerGroup(fakeGroup(), true)
	got := outcomes(collection.evidence)
	testassert.False(t, !collection.lingering || got["100/first"] != memberExited || got["100/second"] != memberLeftover, "%+v %v", collection, got)
}

func TestReusedPIDOutsideTheGroupIsNotLeftover(t *testing.T) {
	stranger := member("second")
	stranger.pgid = 7
	injectTables(t, map[int]procInfo{100: member("first")}, map[int]procInfo{100: stranger})
	collection, empty := observeReviewerGroup(fakeGroup(), true)
	got := outcomes(collection.evidence)
	testassert.False(t, collection.lingering || !empty || len(got) != 1 || got["100/first"] != memberExited, "%+v %v", collection, got)
}

func TestUnrelatedProcessesStayOutOfTheRecord(t *testing.T) {
	stranger := member("x")
	stranger.pgid = 7
	injectTables(t, map[int]procInfo{1: stranger, 2: stranger})
	collection, empty := observeReviewerGroup(fakeGroup(), true)
	testassert.False(t, collection.lingering || !empty || len(collection.evidence.Members) != 0, "%+v", collection)
}

func TestZombieMemberIsNotLeftover(t *testing.T) {
	dead := member("a")
	dead.zombie = true
	injectTables(t, map[int]procInfo{100: dead})
	collection, empty := observeReviewerGroup(fakeGroup(), true)
	testassert.False(t, collection.lingering || !empty, "%+v", collection)
}

func TestTrackerAttribution(t *testing.T) {
	table := map[int]procInfo{100: member("own"), 200: member("stray")}
	injectTables(t, table)
	tracked := fakeGroup()
	tracked.tracker = newReviewerProcessTree(leaderPID)
	tracked.tracker.ownTree[100] = "own"
	tracked.tracker.observed = true
	collection, empty := observeReviewerGroup(tracked, true)
	got := outcomes(collection.evidence)
	testassert.False(t, !collection.lingering || empty || got["100/own"] != memberAttributed || got["200/stray"] != memberLeftover, "%+v %v", collection, got)

	delete(table, 200)
	collection, empty = observeReviewerGroup(tracked, true)
	testassert.False(t, collection.lingering || empty || collection.evidence.Recheck.DurationMS >= recheckPollInterval.Milliseconds(), "attributed member must end the recheck at once: %+v", collection)

	// A tracker that never finished an observation attributes nothing.
	tracked.tracker.observed = false
	collection, _ = observeReviewerGroup(tracked, true)
	testassert.False(t, !collection.lingering || outcomes(collection.evidence)["100/own"] != memberLeftover, "%+v", collection)
}

func TestReusedHelperPIDInheritsNoAttribution(t *testing.T) {
	injectTables(t,
		map[int]procInfo{100: member("own"), 200: member("stray")},
		map[int]procInfo{100: member("reused")},
	)
	tracked := fakeGroup()
	tracked.tracker = newReviewerProcessTree(leaderPID)
	tracked.tracker.ownTree[100] = "own"
	tracked.tracker.observed = true
	collection, _ := observeReviewerGroup(tracked, true)
	got := outcomes(collection.evidence)
	testassert.False(t, !collection.lingering || got["100/reused"] != memberLeftover, "%+v %v", collection, got)
}

func TestTrackerAttributesAHelperByIncarnation(t *testing.T) {
	helper := member("second")
	helper.ppid = leaderPID
	injectTables(t, map[int]procInfo{100: helper})
	tree := newReviewerProcessTree(leaderPID)
	tree.ownTree[100] = "first"
	tree.observe()
	testassert.Eq(t, tree.ownTree[100], "second")
}

func TestEvidenceIsRecordedBeforeSIGKILL(t *testing.T) {
	cmd := exec.Command("sleep", "20")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	testassert.NoErr(t, cmd.Start())
	lp := &launchedProcess{cmd: cmd, waitDone: make(chan struct{})}
	go func() {
		lp.waitErr = cmd.Wait()
		close(lp.waitDone)
	}()
	var states []string
	testassert.NoErr(t, testassert.ErrOf(stopProcessTree(lp, false, func(e *processEvidence) {
		alive := syscall.Kill(cmd.Process.Pid, 0) == nil && !processExited(lp)
		states = append(states, fmt.Sprintf("%s/%d/%v", e.Cleanup.Sigkill, len(e.Members), alive))
	})))
	want := []string{sigkillPending + "/1/true", sigkillSent + "/1/false"}
	testassert.True(t, slices.Equal(states, want), "%v", states)
}

func processExited(lp *launchedProcess) bool {
	select {
	case <-lp.waitDone:
		return true
	default:
		return false
	}
}

func TestEveryProcessFailureNamesTheEvidence(t *testing.T) {
	h, root, args := archiveHarness(t)
	writeFake(t, h.fake, "#!/bin/sh\ncat >/dev/null\n(sleep 20) >/dev/null 2>&1 &\nexit 3\n")
	code, _, stderr := captureRun(t, args)
	location := "reviews/stable/" + board.ReviewProcessEvidence
	testassert.False(t, code != 3 || !strings.Contains(stderr, location), "%d %s", code, stderr)
	run, err := board.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.Contains(t, run.FailureReason, location)
}

func TestStagedEvidenceSurvivesAnInterruptedGate(t *testing.T) {
	_, root, args := archiveHarness(t)
	options, remaining, err := parseArchiveOptions(args)
	testassert.NoErr(t, err)
	agent, rest, err := splitAgentArgs(remaining)
	testassert.NoErr(t, err)
	ctx, err := validateContextMode(agent, rest, false, "")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(archiveInvocation(&ctx, options, rest, root, board.FindingsSchemaReceiver)))
	testassert.NoErr(t, ctx.archive.phase("running", "started"))
	pending := &processEvidence{Schema: 1, Cleanup: processCleanup{Sigkill: sigkillPending}}
	testassert.NoErr(t, retainProcessEvidence(ctx, pending))
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 2 || !strings.Contains(stderr, "reviews/stable/"+board.ReviewProcessEvidence), "%d %s", code, stderr)
	run, err := board.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.False(t, run.ExecutionStatus != "interrupted" || !strings.Contains(run.FailureReason, board.ReviewProcessEvidence), "%+v", run)
	evidence, _ := archivedEvidence(t, root, "stable")
	testassert.Eq(t, evidence.Cleanup.Sigkill, sigkillPending)
}

func TestRecheckStaysInsideItsLimit(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	for _, tc := range []struct {
		name   string
		read   func(context.Context) (map[int]procInfo, error)
		failed bool
	}{
		{"hung snapshot", func(context.Context) (map[int]procInfo, error) { <-block; return nil, nil }, true},
		{"slow snapshot", func(context.Context) (map[int]procInfo, error) {
			time.Sleep(recheckSnapshotLimit - 100*time.Millisecond)
			return map[int]procInfo{100: member("a")}, nil
		}, false},
		{"fast snapshot", func(context.Context) (map[int]procInfo, error) {
			return map[int]procInfo{100: member("a")}, nil
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			injectRead(t, tc.read)
			started := time.Now()
			collection, _ := observeReviewerGroup(fakeGroup(), true)
			elapsed := time.Since(started)
			testassert.False(t, elapsed > reviewerRecheckLimit, "recheck took %v", elapsed)
			testassert.False(t, !collection.lingering || collection.evidence.Observation.Failed != tc.failed, "%+v", collection)
		})
	}
}

func TestMemberRecordsAreCappedWithLeftoversFirst(t *testing.T) {
	first := map[int]procInfo{}
	for pid := 1; pid <= processEvidenceMaxMembers+36; pid++ {
		first[pid] = member("a")
	}
	last := processEvidenceMaxMembers + 1000
	injectTables(t, first, map[int]procInfo{last: member("b")})
	collection, _ := observeReviewerGroup(fakeGroup(), true)
	e := collection.evidence
	if len(e.Members) != processEvidenceMaxMembers || e.OmittedMembers != 37 || e.Members[0].PID != last || e.Members[0].Outcome != memberLeftover {
		t.Fatalf("%d %d %+v", len(e.Members), e.OmittedMembers, e.Members[0])
	}
}

func TestParseProcStat(t *testing.T) {
	tail := " S 10 20 20 0 -1 4194304 1 2 3 4 5 6 7 8 20 0 1 0 987654 12345 67"
	for _, tc := range []struct {
		record, executable string
	}{
		{"42 (sleep)" + tail, "sleep"},
		{"42 (my tool (x))" + tail, "my tool (x)"},
		{"42 (dir/name)" + tail, "name"},
	} {
		info, ok := parseProcStat(tc.record)
		testassert.False(t, !ok || info.ppid != 10 || info.pgid != 20 || info.zombie || info.startTime != "987654" || info.executable != tc.executable, "%q: %+v %v", tc.record, info, ok)
	}
	if info, ok := parseProcStat("42 (sleep) Z 10 20"); !ok || !info.zombie || info.startTime != "" {
		t.Fatalf("%+v %v", info, ok)
	}
	testassert.False(t, testassert.OkOf(parseProcStat("garbage")), "garbage accepted")
}

func TestParsePsLine(t *testing.T) {
	const start = "Sat Nov  1 04:05:06 2026"
	for _, tc := range []struct {
		line string
		pid  int
		info procInfo
	}{
		{"  501   1 501 S    " + start + " /usr/bin/ssh", 501, procInfo{ppid: 1, pgid: 501, startTime: "Sat Nov 1 04:05:06 2026", executable: "ssh"}},
		{"  77  12  77 Ss+  " + start + " /Applications/My App.app/Contents/MacOS/My App Helper", 77, procInfo{ppid: 12, pgid: 77, startTime: "Sat Nov 1 04:05:06 2026", executable: "My App Helper"}},
		{"  78  12  77 R    " + start + " node", 78, procInfo{ppid: 12, pgid: 77, startTime: "Sat Nov 1 04:05:06 2026", executable: "node"}},
		{"  79  12  77 Z    -", 79, procInfo{ppid: 12, pgid: 77, zombie: true}},
	} {
		pid, info, ok := parsePsLine(tc.line)
		testassert.False(t, !ok || pid != tc.pid || info != tc.info, "%q: %d %+v %v", tc.line, pid, info, ok)
	}
	for _, line := range []string{"", "ps: warning", "a b c d", "1 2"} {
		_, _, ok := parsePsLine(line)
		testassert.False(t, ok, "%q accepted", line)
	}
}

func TestProcessTableHasIdentity(t *testing.T) {
	table, err := snapshotProcessTable(context.Background())
	testassert.NoErr(t, err)
	self, ok := table[os.Getpid()]
	testassert.False(t, !ok || self.startTime == "" || self.executable == "" || strings.Contains(self.executable, "/"), "%+v %v", self, ok)
}
