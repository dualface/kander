package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
)

func gcCommandEnv(t *testing.T, target, answer string) *bytes.Buffer {
	t.Helper()
	prompt := &bytes.Buffer{}
	previousURL, previousTerminal, previousIn, previousOut := gcServerURL, gcTerminal, gcPromptIn, gcPromptOut
	t.Cleanup(func() {
		gcServerURL, gcTerminal, gcPromptIn, gcPromptOut = previousURL, previousTerminal, previousIn, previousOut
	})
	gcServerURL = func() (string, error) { return target, nil }
	gcTerminal = func() bool { return answer != "" }
	gcPromptIn, gcPromptOut = strings.NewReader(strings.TrimPrefix(answer, "tty:")), prompt
	return prompt
}

func offlineData(t *testing.T) (dir string, log []byte) {
	t.Helper()
	dir = FastTempDir(t)
	s, err := Open(Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf3(s.register(api.RegisterProject{Name: "demo"})))
	testassert.NoErr(t, s.Close())

	log = bytes.Repeat([]byte("{\"line\":\"x\"}\n"), (3<<20)/13)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "server.log"), log, 0o600))

	return dir, log
}

const unusedTarget = "http://127.0.0.1:1"

func runGCCommand(args ...string) (int, string, string) {
	return commandtest.Capture(func() int { return commandtest.Run(NewGCCommand(), args...) })
}

func TestServerGCCommandNeedsConfirmation(t *testing.T) {
	dir, log := offlineData(t)
	before := dataFiles(t, dir)
	unchanged := func(label string) {
		t.Helper()
		after := dataFiles(t, dir)
		testassert.True(t, mapsEqual(before, after), "%s: no data file may change", label)
	}
	gcCommandEnv(t, unusedTarget, "tty:y\n")
	code, out, errOut := runGCCommand("--data", dir, "--json")
	testassert.False(t, code != 2 || !strings.Contains(out+errOut, "interactive_required"), "--json without --yes or --dry-run must be refused with interactive_required: %d %s %s", code, out, errOut)

	unchanged("--json")
	gcCommandEnv(t, unusedTarget, "")
	if code, _, _ := runGCCommand("--data", dir); code != 2 {
		t.Fatalf("without a terminal and without --yes: exit %d, want 2", code)
	}
	unchanged("no terminal")
	for _, answer := range []string{"tty:n\n", "tty:\n"} {
		prompt := gcCommandEnv(t, unusedTarget, answer)
		code, stdout, stderr := runGCCommand("--data", dir, "--log-keep", "1MiB")
		testassert.False(t, code != 1 || !strings.Contains(prompt.String(), "[y/N]") || !strings.Contains(stdout, "server.log") || strings.Contains(stdout, "[y/N]"), "answer %q: exit %d, prompt %q, stdout %q, stderr %q", answer, code, prompt.String(), stdout, stderr)

		unchanged("cancelled")
	}
	prompt := gcCommandEnv(t, unusedTarget, "tty:y\n")
	if code, stdout, stderr := runGCCommand("--data", dir, "--log-keep", "1MiB"); code != 0 || !strings.Contains(prompt.String(), "[y/N]") {
		t.Fatalf("confirmed gc: exit %d\n%s\n%s", code, stdout, stderr)
	}
	if kept, _ := os.ReadFile(filepath.Join(dir, "server.log")); len(kept) >= len(log) || len(kept) > 1<<20 {
		t.Fatalf("a confirmed gc must trim server.log to 1 MiB, it has %d bytes", len(kept))
	}
}

func TestServerGCCommandRefusesInvalidValues(t *testing.T) {
	dir, _ := offlineData(t)
	gcCommandEnv(t, unusedTarget, "")
	for _, args := range [][]string{{"--older-than", "30m"}, {"--older-than", "7"}, {"--log-keep", "1KiB"}, {"--log-keep", "64MB"}, {"--project", "bad name"}, {"--project", "unknown"}} {
		code, stdout, stderr := runGCCommand(append([]string{"--data", dir, "--dry-run"}, args...)...)
		testassert.Eq(t, code, 2, "%v: exit %d, want 2\n%s\n%s", args, code, stdout, stderr)
	}
}

func TestServerGCCommandRunsOfflineUnderTheLock(t *testing.T) {
	dir, log := offlineData(t)
	gcCommandEnv(t, unusedTarget, "")
	code, stdout, stderr := runGCCommand("--data", dir, "--dry-run", "--json", "--log-keep", "1MiB")
	var plan api.ServerGCReport
	testassert.False(t, code != 0 || json.Unmarshal([]byte(stdout), &plan) != nil || !plan.DryRun || plan.Log == nil || plan.Log.Bytes == 0 || len(plan.Projects) != 1, "offline dry run: exit %d\n%s\n%s", code, stdout, stderr)

	if kept, _ := os.ReadFile(filepath.Join(dir, "server.log")); !bytes.Equal(kept, log) {
		t.Fatal("a dry run must not trim the log")
	}
	code, stdout, stderr = runGCCommand("--data", dir, "--yes", "--json", "--log-keep", "1MiB")
	var result api.ServerGCReport
	testassert.False(t, code != 0 || json.Unmarshal([]byte(stdout), &result) != nil || result.DryRun || result.Log.Bytes != plan.Log.Bytes, "offline run: exit %d\n%s\n%s", code, stdout, stderr)

	kept, _ := os.ReadFile(filepath.Join(dir, "server.log"))
	testassert.True(t, bytes.Equal(kept, log[plan.Log.Bytes:]), "the offline run must keep the planned tail")
}

func TestServerGCCommandUsesTheRunningServer(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	gcCommandEnv(t, f.http.URL, "")
	var hits int
	defer func(previous func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error)) {
		gcCompact = previous
	}(gcCompact)
	gcCompact = func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error) {
		hits++
		return board.CompactionReport{}, nil
	}
	code, stdout, stderr := runGCCommand("--data", f.s.data, "--yes", "--json")
	var result api.ServerGCReport
	testassert.False(t, code != 0 || json.Unmarshal([]byte(stdout), &result) != nil || result.DryRun || hits != 2, "online gc: exit %d, compaction calls %d\n%s\n%s", code, hits, stdout, stderr)

	code, _, _ = runGCCommand("--data", f.s.data, "--yes", "--project", "unknown")
	testassert.Eq(t, code, 2, "an unregistered project: exit %d, want 2", code)

	f.s.gcBusy.Store(true)
	code, stdout, stderr = runGCCommand("--data", f.s.data, "--yes", "--json")
	f.s.gcBusy.Store(false)
	testassert.False(t, code != 2 || !strings.Contains(stdout+stderr, api.CodeGCRunning), "a second gc: exit %d, want 2 with gc_running\n%s\n%s", code, stdout, stderr)

	gcCompact = func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error) {
		return board.CompactionReport{Skipped: []board.SkippedRun{{RunID: "r", Conditions: []board.CompactionCondition{board.CompactionRemoval}, Reason: "removal failed"}}}, nil
	}
	code, stdout, _ = runGCCommand("--data", f.s.data, "--yes")
	testassert.False(t, code != 1 || !strings.Contains(stdout, "removal failed"), "a kept candidate: exit %d, want 1 with the reason\n%s", code, stdout)
}

func TestServerGCCommandRendersRostersAndKeptExitCode(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	okSubj, err := publicationRosterDir("pub-cli-ok", "host-a", api.PublicationRosterBinding{Digest: rosterDigestHex('1'), Count: 1})
	testassert.NoErr(t, err)

	badRel := "invalid-roster-subject"
	testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
		if err := tx.PutRosterPart(rosterKindPublication, okSubj, 0, []byte(`{"ok":true}`)); err != nil {
			return err
		}
		return tx.PutRosterPart(rosterKindPublication, badRel, 0, []byte(`{"bad":true}`))
	}))

	f.clock.advance(48 * time.Hour)

	gcCommandEnv(t, f.http.URL, "")

	code, stdout, stderr := runGCCommand("--data", f.s.data, "--dry-run", "--json", "--older-than", "1h")
	var plan api.ServerGCReport
	testassert.False(t, code != 1 || json.Unmarshal([]byte(stdout), &plan) != nil || !strings.Contains(stdout, `"rosters"`) || len(plan.Projects[0].Rosters.Kept) != 1, "dry-run json with kept roster: exit=%d stdout=%s stderr=%s", code, stdout, stderr)

	t.Setenv(config.EnvLang, os.Getenv(config.EnvLang))
	t.Setenv(config.EnvLangCLI, os.Getenv(config.EnvLangCLI))
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
	for _, lang := range []string{"en", "ja", "cn"} {
		config.ApplyLanguageArgument([]string{"--lang", lang})
		code, stdout, stderr = runGCCommand("--data", f.s.data, "--dry-run", "--older-than", "1h")
		testassert.False(t, code != 1 || !strings.Contains(stdout, badRel) || strings.Contains(stdout, "<no value>") || strings.Contains(stdout, "%!") || strings.Contains(stdout, "{{"), "locale %s text output broken: exit=%d stdout=%q stderr=%q", lang, code, stdout, stderr)
	}
}

func silentListener(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)

	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	return "http://" + l.Addr().String()
}

func discoveryLimits(t *testing.T, probe, patience time.Duration) {
	t.Helper()
	previousProbe, previousPatience := gcProbeTimeout, gcDiscoverPatience
	t.Cleanup(func() { gcProbeTimeout, gcDiscoverPatience = previousProbe, previousPatience })
	gcProbeTimeout, gcDiscoverPatience = probe, patience
}

var gcDiscoverRequest = api.ServerGCRequest{OlderThan: "1h", LogKeep: 1 << 20}

func TestServerGCDiscoveryProbesTheRecordedAddressPastASilentOne(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	gcCommandEnv(t, silentListener(t), "")
	discoveryLimits(t, 200*time.Millisecond, 2*time.Second)
	testassert.NoErr(t, writeJSON(f.s.data, servicectl.ListenRecordName, servicectl.ListenRecord{Listen: f.http.Listener.Addr().String()}))

	started := time.Now()
	execute, closeTarget, err := gcExecutorFor(t.Context(), f.s.data, gcDiscoverRequest)
	elapsed := time.Since(started)
	testassert.False(t, err != nil || elapsed >= time.Second, "discovery: %v after %v", err, elapsed)

	defer closeTarget()

	plan, err := execute(t.Context(), true)
	testassert.False(t, err != nil || len(plan.Projects) != 1 || plan.Projects[0].Name != "demo", "the executor must be the running server: %+v %v", plan, err)
}

func TestServerGCDiscoveryEndsAtItsDeadlineWhenNoAddressAnswers(t *testing.T) {
	f := newGCFixture(t)
	gcCommandEnv(t, silentListener(t), "")
	discoveryLimits(t, 200*time.Millisecond, time.Second)
	recorded := silentListener(t)
	testassert.NoErr(t, writeJSON(f.s.data, servicectl.ListenRecordName, servicectl.ListenRecord{Listen: recorded[len("http://"):]}))

	started := time.Now()
	_, _, err := gcExecutorFor(t.Context(), f.s.data, gcDiscoverRequest)
	elapsed := time.Since(started)
	var failure *command.Failure
	testassert.False(t, !errors.As(err, &failure) || failure.Code != "gc_timeout" || elapsed >= 1500*time.Millisecond, "want a gc_timeout failure within 1.5s: %v after %v", err, elapsed)
}

func TestServerGCDiscoveryGoesOfflineAfterOneProbeLimit(t *testing.T) {
	dir, _ := offlineData(t)
	gcCommandEnv(t, silentListener(t), "")
	discoveryLimits(t, 200*time.Millisecond, 30*time.Second)
	started := time.Now()
	_, closeTarget, err := gcExecutorFor(t.Context(), dir, gcDiscoverRequest)
	elapsed := time.Since(started)
	testassert.False(t, err != nil || elapsed >= 1200*time.Millisecond, "discovery: %v after %v", err, elapsed)

	defer closeTarget()

	if second, err := OpenOfflineGC(dir, "test"); !errors.Is(err, ErrDataDirInUse) {
		if second != nil {
			second.Close()
		}
		t.Fatalf("the executor must be offline and hold the lock: %v", err)
	}
}

func TestServerGCProbeReportsATransportTimeout(t *testing.T) {
	dir, _ := offlineData(t)
	discoveryLimits(t, 10*time.Second, time.Second)
	client.SetDefaultTransport(&http.Transport{ResponseHeaderTimeout: 100 * time.Millisecond})
	t.Cleanup(func() { client.SetDefaultTransport(nil) })
	started := time.Now()
	_, err := gcProbeOnce(t.Context(), silentListener(t), dir)
	testassert.False(t, !errors.Is(err, errGCProbeTimeout) || time.Since(started) >= gcProbeTimeout, "want errGCProbeTimeout before the probe limit: %v after %v", err, time.Since(started))
}

func receiptExistsInProject(t *testing.T, p *project, name string) bool {
	t.Helper()
	key := name
	if !strings.HasPrefix(key, "receipts/") {
		key = "receipts/" + key
	}
	_, found, err := p.readReceipt(key)
	testassert.NoErr(t, err)

	return found
}

func TestServerGCExpiresTheReleaseReceiptsOfEndedGroups(t *testing.T) {
	f := newGCFixture(t)
	a := f.project("demo")
	stubCompaction(t, noCompaction)
	ctx := t.Context()
	ended, open := "20261101-ended-group", "20261101-open-group"
	gcArchivedCard(t, a, "ended-one", ended)
	trashed := gcTodoTask(t, a, "ended-two", ended)
	testassert.NoErr(t, testassert.ErrOf(a.Move(ctx, "", trashed.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "test", Decision: "user"}, nil)))

	gcArchivedCard(t, a, "open-one", open)
	gcTodoTask(t, a, "open-two", open)
	old := f.clock.now().UTC().Add(-48 * time.Hour)
	write := func(key, operation string, status int) string {
		return writeReceipt(t, f.s, "demo", receipt{Key: key, Operation: operation, Digest: "d", Status: receiptDone, HTTP: status, CreatedAt: old})
	}
	due := write("release-ended", "group-release:"+ended, http.StatusOK)
	kept := map[string]string{
		write("claim-ended", "group-claim:"+ended, http.StatusOK):                 "a group claim",
		write("release-open", "group-release:"+open, http.StatusOK):               "a group with an open member",
		write("release-failed", "group-release:"+ended, http.StatusConflict):      "a failed release",
		write("release-nobody", "group-release:20261101-no-group", http.StatusOK): "a group no card names",
	}
	p := gcProject(t, f, "demo")
	report, err := f.gc(api.ServerGCRequest{OlderThan: "1h", LogKeep: 1 << 20})
	testassert.False(t, err != nil || report.Incomplete() || report.Projects[0].Receipts.Files != 1, "gc: %+v %v", report, err)
	testassert.False(t, receiptExistsInProject(t, p, due), "the release receipt of an ended group must go")

	for name, why := range kept {
		testassert.True(t, receiptExistsInProject(t, p, name), "the receipt of %s must stay", why)
	}
}

func TestGroupReleaseDueNeedsACompleteScan(t *testing.T) {
	for name, damage := range map[string]func(tx *board.Tx, member, other string) error{
		"unreadable text": func(tx *board.Tx, _, other string) error {
			return tx.PutDocumentNoBump(other, "spec.md", []byte{0xff, 0xfe})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGCFixture(t)
			a := f.project("demo")
			group := "20261101-ended-group"
			gcArchivedCard(t, a, "ended-one", group)
			member := gcArchivedCard(t, a, "ended-two", group)
			other := gcArchivedCard(t, a, "unrelated", "")
			p := gcProject(t, f, "demo")
			r := receipt{Operation: "group-release:" + group, Status: receiptDone, HTTP: http.StatusOK, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)}
			testassert.NoErr(t, p.readTx(t.Context(), func(rd *board.ReadTx) error {
				due, err := receiptDueSQLite(r, f.clock.now(), time.Hour, &receiptBindingFacts{r: rd})
				if err != nil || !due {
					t.Fatalf("complete board: %v %v", due, err)
				}
				return nil
			}))
			testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
				return damage(tx, member, other)
			}))
			testassert.NoErr(t, p.readTx(t.Context(), func(rd *board.ReadTx) error {
				due, err := receiptDueSQLite(r, f.clock.now(), time.Hour, &receiptBindingFacts{r: rd})
				if err != nil || due {
					t.Fatalf("the receipt must stay: %v %v", due, err)
				}
				return nil
			}))
		})
	}
}

func TestServerGCReleaseReceiptReplayCannotChangeTheLease(t *testing.T) {
	f := newGCFixture(t)
	a := f.project("demo")
	stubCompaction(t, noCompaction)
	ctx := t.Context()
	group := "20261101-ended-group"
	one := gcTodoTask(t, a, "coordinator-one", group)
	two := gcTodoTask(t, a, "coordinator-two", group)
	claim := api.GroupClaim{BranchMode: "main-develop", ExecutionID: "coordinator", Request: board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "public-session", Basis: "gc fixture", Members: []string{one.TaskID, two.TaskID}}}
	grant, err := a.ClaimGroup(ctx, "", group, claim, nil)
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	release := api.GroupRelease{GroupID: group, Reason: "done", Decision: "user:release"}
	testassert.NoErr(t, testassert.ErrOf(a.ReleaseGroup(ctx, "release-key", group, release, proof)))

	for _, id := range []string{one.TaskID, two.TaskID} {
		testassert.NoErr(t, testassert.ErrOf(a.Move(ctx, "", id, api.Move{State: "archived", Result: "cancelled", Reason: "test", Decision: "user"}, nil)))
	}
	p := gcProject(t, f, "demo")
	releaseReceipt := ""
	for name, value := range receiptFiles(t, f.s, "demo") {
		if value == "done group-release:"+group {
			releaseReceipt = name
		}
	}
	testassert.NotEq(t, releaseReceipt, "", "the release wrote no receipt")

	var before []byte
	testassert.NoErr(t, p.readTx(ctx, func(rd *board.ReadTx) error {
		sc, found, err := rd.GetGroupClaim(group)
		if err != nil || !found {
			t.Fatalf("read group claim: found=%t err=%v", found, err)
		}
		before = sc.Payload
		return nil
	}))

	f.clock.advance(2 * time.Hour)
	if report, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20}); err != nil || receiptExistsInProject(t, p, releaseReceipt) {
		t.Fatalf("the release receipt must go: %+v %v", report, err)
	}
	_, err = a.ReleaseGroup(ctx, "release-key", group, release, proof)
	var refused *api.Error
	testassert.False(t, !errors.As(err, &refused) || refused.Status < 300 || refused.Status >= 500, "the replayed release must be refused with a non-2xx answer below 500: %v", err)
	testassert.NoErr(t, p.readTx(ctx, func(rd *board.ReadTx) error {
		sc, found, err := rd.GetGroupClaim(group)
		if err != nil || !found || !bytes.Equal(before, sc.Payload) {
			t.Fatalf("the lease record changed:\n%s\n%s", before, sc.Payload)
		}
		if strings.TrimSpace(string(sc.Payload)) == "" {
			t.Fatal("the lease record is empty")
		}
		return nil
	}))
}
