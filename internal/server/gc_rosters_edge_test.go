package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/servergcroster"
)

// PMQA-001: Exclusive board.lock held (with journal.lock free) must stop the
// roster stage immediately with board.lock_busy and zero deletions.
func TestServerGCRostersStopsOnExclusiveBoardLockOnly(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	old := f.clock.now().UTC().Add(-48 * time.Hour)
	_, pubAbs, _ := seedPublicationRoster(t, p.root, "pub-boardlock", "host-a", rosterDigestHex('1'), []time.Time{old})

	lockPath := filepath.Join(p.board, ".kander", "locks", "board.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		t.Fatal(err)
	}
	lockFile, err := fs.OpenLockFile(p.board, lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer lockFile.Close()
	lock, held, err := fs.TryLockExclusive(lockFile)
	if err != nil || !held {
		t.Fatalf("acquire board.lock: held=%v err=%v", held, err)
	}
	defer lock.Unlock()

	steps := recordServerGCRosterSteps(t)
	rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	gp := rep.Projects[0]
	if !rep.Incomplete() || gp.Rosters.Rosters != 0 || gp.Rosters.Files != 0 || !fileExists(filepath.Join(pubAbs, "parts", "0.json")) {
		t.Fatalf("held board.lock must stop roster stage with zero deletions: %+v", gp)
	}
	var sawLockBusyErr bool
	for _, e := range gp.Errors {
		if strings.Contains(e, "staged rosters skipped, board.lock_busy:") {
			sawLockBusyErr = true
		}
	}
	if !sawLockBusyErr {
		t.Fatalf("expected board.lock_busy roster error, got %v", gp.Errors)
	}
	var sawStopped bool
	for _, rec := range *steps {
		if ev, ok := rec.event.(servergcroster.Evaluate); ok && ev.LockBusy && servergcroster.IsStopped(rec.after, serverGCRosterParams) {
			sawStopped = true
		}
	}
	if !sawStopped {
		t.Fatalf("expected Evaluate{LockBusy:true} -> Stopped, steps=%+v", *steps)
	}
}

// PMQA-002: Matching atomic-write temp remnants from interrupted writes are
// reclaimed once expired and no transaction is pending, while non-matching
// temp files stay Kept.
func TestServerGCRostersReclaimsAtomicRemnantsAndKeepsUnknownTmp(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	old := f.clock.now().UTC().Add(-48 * time.Hour)
	const group = "20261214-gc-remnant-group"

	tid := api.IntegrationID("refs/heads/v2-remnant")
	_, intAbs, baseBytes := seedIntegrationRoster(t, p.root, tid, rosterDigestHex('a'), group, "host-a", 1, &old, []time.Time{old})
	headTmpBytes := writeTimedFile(t, filepath.Join(intAbs, ".head.json.999.1700000000000000000.tmp"), []byte("{partial-head"), old)
	partTmpBytes := writeTimedFile(t, filepath.Join(intAbs, "parts", ".0.json.999.1700000000000000000.tmp"), []byte("{partial-part"), old)

	badRel, badAbs, _ := seedPublicationRoster(t, p.root, "pub-bad-tmp", "host-a", rosterDigestHex('b'), []time.Time{old})
	writeTimedFile(t, filepath.Join(badAbs, "parts", ".unknown.txt.999.1700000000000000000.tmp"), []byte("junk"), old)

	plan, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: true, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	wantBytes := baseBytes + headTmpBytes + partTmpBytes
	if plan.Projects[0].Rosters.Rosters != 1 || plan.Projects[0].Rosters.Files != 4 || plan.Projects[0].Rosters.Bytes != wantBytes || len(plan.Projects[0].Rosters.Kept) != 1 || plan.Projects[0].Rosters.Kept[0].ID != badRel {
		t.Fatalf("dry-run atomic remnant plan mismatch: %+v", plan.Projects[0].Rosters)
	}

	rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Incomplete() || rep.Projects[0].Rosters.Rosters != 1 || rep.Projects[0].Rosters.Files != 4 || rep.Projects[0].Rosters.Bytes != wantBytes {
		t.Fatalf("run atomic remnant report mismatch: %+v", rep.Projects[0].Rosters)
	}
	if _, err := os.Stat(intAbs); !os.IsNotExist(err) {
		t.Fatalf("integration leaf with atomic remnants should be removed: %v", err)
	}
	if _, err := os.Stat(badAbs); err != nil {
		t.Fatalf("publication leaf with non-matching temp file must stay intact: %v", err)
	}
}

// PMQA-003: A transient directory-removal failure after all files were deleted
// leaves a structurally valid empty leaf that converges cleanly on a subsequent
// GC pass once aged past --older-than, releasing directory quota.
func TestServerGCRostersEmptyLeafAfterDirRemovalFailureConverges(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	old := f.clock.now().UTC().Add(-48 * time.Hour)

	rel, abs, wantBytes := seedPublicationRoster(t, p.root, "pub-dirfail", "host-a", rosterDigestHex('c'), []time.Time{old})

	// Round 1: files unlink cleanly, then removing the leaf directory fails transiently.
	prevRemove := rosterRemoveStep
	rosterRemoveStep = func(name string) error {
		if name == rel {
			return errors.New("injected leaf rmdir failure")
		}
		return nil
	}
	rep1, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	rosterRemoveStep = prevRemove
	if err != nil {
		t.Fatal(err)
	}
	gp1 := rep1.Projects[0]
	if !rep1.Incomplete() || gp1.Rosters.Files != 1 || gp1.Rosters.Bytes != wantBytes || gp1.Rosters.Rosters != 0 || len(gp1.Rosters.Kept) != 1 || gp1.Rosters.Kept[0].ID != rel {
		t.Fatalf("round 1 expected 1 file deleted and leaf Kept: %+v", gp1)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("empty leaf %s should still exist after round 1 failure: %v", abs, err)
	}

	// While the empty leaf's directory ModTime is within --older-than, round 2 skips cleanly without Kept.
	now := f.clock.now().UTC()
	if err := os.Chtimes(abs, now, now); err != nil {
		t.Fatal(err)
	}
	repYoung, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if repYoung.Incomplete() || repYoung.Projects[0].Rosters.Rosters != 0 || len(repYoung.Projects[0].Rosters.Kept) != 0 {
		t.Fatalf("young empty leaf must skip silently without Kept: %+v", repYoung.Projects[0])
	}

	// Once aged past --older-than, round 3 reclaims the empty leaf and frees directory quota.
	f.clock.advance(2 * time.Hour)
	rep2, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	gp2 := rep2.Projects[0]
	if rep2.Incomplete() || gp2.Rosters.Rosters != 1 || gp2.Rosters.Files != 0 || len(gp2.Rosters.Kept) != 0 {
		t.Fatalf("round 3 must converge and remove empty leaf: %+v", gp2)
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Fatalf("empty leaf %s should be removed on convergence: %v", abs, err)
	}
	usage, err := rosterStagingUsage(p.root, "")
	if err != nil || usage.dirs != 0 {
		t.Fatalf("expected 0 remaining staged roster dirs after convergence, got %+v err=%v", usage, err)
	}
}

// PMQA-004: Truncated JSON in head.json or parts/*.json enters Rosters.Kept
// and makes kander server gc exit 1 without deleting the damaged files, while
// legitimate partial uploads remain eligible for cleanup.
func TestServerGCRostersTruncatedJSONKeptAndPartialUploadReclaimed(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	old := f.clock.now().UTC().Add(-48 * time.Hour)
	const group = "20261214-gc-trunc-group"

	// 1. Truncated integration head.json -> Kept.
	tBadHead := api.IntegrationID("refs/heads/v2-badhead")
	badHeadRel, badHeadAbs, _ := seedIntegrationRoster(t, p.root, tBadHead, rosterDigestHex('1'), group, "host-a", 1, &old, []time.Time{old})
	writeTimedFile(t, filepath.Join(badHeadAbs, "head.json"), []byte(`{"Group":`), old)

	// 2. Truncated integration parts/0.json -> Kept.
	tBadPart := api.IntegrationID("refs/heads/v2-badpart")
	badPartRel, badPartAbs, _ := seedIntegrationRoster(t, p.root, tBadPart, rosterDigestHex('2'), group, "host-a", 1, &old, []time.Time{old})
	writeTimedFile(t, filepath.Join(badPartAbs, "parts", "0.json"), []byte(`{"group_id":`), old)

	// 3. Legitimate partial integration upload (Count: 3, Next: 1, only parts/0.json uploaded) -> reclaimed.
	tPartial := api.IntegrationID("refs/heads/v2-partial")
	partialDir, err := rosterDirectory(tPartial, rosterDigestHex('3'), group, holder{clientID: "host-a", generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	partialAbs := filepath.Join(p.root, servicePath(partialDir))
	headRaw, _ := json.MarshalIndent(integrationRosterHead{
		Group: group, Client: "host-a", Actor: "coord-" + group, Execution: "exec-partial",
		Generation: 1, Count: 3, Next: 1,
	}, "", "  ")
	writeTimedFile(t, filepath.Join(partialAbs, "head.json"), append(headRaw, '\n'), old)
	partRaw, _ := json.MarshalIndent(api.IntegrationRosterPart{
		GroupID: group, ActorExecutionID: "coord-" + group, ExecutionID: "exec-partial",
		Count: 3, Index: 0,
		Members: []api.IntegrationMember{{TaskID: "20261214-seed-task", DeliveryCommit: rosterCommitHex('a'), Revision: 1, Generation: 1}},
	}, "", "  ")
	writeTimedFile(t, filepath.Join(partialAbs, "parts", "0.json"), append(partRaw, '\n'), old)

	gcCommandEnv(t, f.http.URL, "")
	code, stdout, stderr := runGCCommand("--data", f.s.data, "--yes", "--json", "--older-than", "1h")
	var rep api.ServerGCReport
	if code != 1 || json.Unmarshal([]byte(stdout), &rep) != nil {
		t.Fatalf("expected exit 1 with JSON report: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	gp := rep.Projects[0]
	if !rep.Incomplete() || gp.Rosters.Rosters != 1 || len(gp.Rosters.Kept) != 2 {
		t.Fatalf("expected 1 partial upload reclaimed and 2 truncated rosters Kept: %+v", gp.Rosters)
	}
	keptIDs := []string{gp.Rosters.Kept[0].ID, gp.Rosters.Kept[1].ID}
	if !strings.Contains(strings.Join(keptIDs, ","), badHeadRel) || !strings.Contains(strings.Join(keptIDs, ","), badPartRel) {
		t.Fatalf("expected both truncated rosters in Kept, got %v", keptIDs)
	}
	if !fileExists(filepath.Join(badHeadAbs, "head.json")) || !fileExists(filepath.Join(badPartAbs, "parts", "0.json")) {
		t.Fatal("truncated JSON files must stay untouched on disk")
	}
	if _, err := os.Stat(partialAbs); !os.IsNotExist(err) {
		t.Fatalf("valid expired partial upload should be reclaimed: %v", err)
	}
}

// PMQA-005: On the same integration target, an active integration protects ONLY
// its own bound roster leaf while expired orphaned leaves from other groups or
// generations on the same target are reclaimed.
func TestServerGCRostersActiveIntegrationMatchesExactBoundLeaf(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	old := f.clock.now().UTC().Add(-48 * time.Hour)

	const targetRef = "refs/heads/v2"
	const activeGroup = "20261214-active-group"
	const orphanGroup = "20261214-orphan-group"

	targetID, activeDigest := seedBoundIntegrationRecord(t, p.root, targetRef, activeGroup, "host-active", 2, "pushing")
	// 1. Exact active bound leaf -> must be skipped cleanly (not deleted, not Kept).
	_, activeAbs, _ := seedIntegrationRoster(t, p.root, targetID, activeDigest, activeGroup, "host-active", 2, &old, []time.Time{old})
	// 2. Expired orphan from a different group on the SAME target -> must be reclaimed.
	_, orphanGroupAbs, b1 := seedIntegrationRoster(t, p.root, targetID, rosterDigestHex('d'), orphanGroup, "host-other", 1, &old, []time.Time{old})
	// 3. Expired orphan from an older generation of the SAME group on the SAME target -> must be reclaimed.
	_, orphanGenAbs, b2 := seedIntegrationRoster(t, p.root, targetID, activeDigest, activeGroup, "host-active", 1, &old, []time.Time{old})

	rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	gp := rep.Projects[0]
	if rep.Incomplete() || gp.Rosters.Rosters != 2 || gp.Rosters.Files != 4 || gp.Rosters.Bytes != b1+b2 || len(gp.Rosters.Kept) != 0 {
		t.Fatalf("expected 2 unrelated leaves reclaimed and active leaf skipped silently: %+v", gp)
	}
	if _, err := os.Stat(activeAbs); err != nil {
		t.Fatalf("active bound integration leaf must stay intact: %v", err)
	}
	for _, gone := range []string{orphanGroupAbs, orphanGenAbs} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("unrelated expired leaf %s on same target must be reclaimed: %v", gone, err)
		}
	}
}

// PMQA-006: After a settled paged integration's staged roster is reclaimed by
// server gc (and even after the original coordinator lease has expired),
// retrying POST .../integrations/{id}/rosters/{digest}/claim with the same
// idempotency key replays the stored IntegrationGrant with HTTP 200.
func TestServerGCPagedIntegrationClaimReplayAfterRosterGC(t *testing.T) {
	f := newGCFixture(t)
	a := f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	// Bind a remote on the project so claimIntegration accepts it.
	p.mu.Lock()
	p.info.Remote = "git@example.invalid:demo.git"
	p.mu.Unlock()

	const group = "20261214-gc-replay-group"
	const targetRef = "refs/heads/v2"
	targetID := api.IntegrationID(targetRef)
	task := claimQuotaTask(t, a, "gc-replay-task", group)
	lease := claimQuotaGroup(t, a, group, []string{task.Task.TaskID})

	// Build a valid paged integration request and upload its staged roster part.
	fullInput := api.IntegrationRequest{
		Purpose:          "deliver",
		TargetRef:        targetRef,
		GroupID:          group,
		ActorExecutionID: lease.Claim.ExecutionID,
		ExecutionID:      "int-replay-exec-1",
		BaseCommit:       rosterCommitHex('0'),
		ExpectedTarget:   rosterCommitHex('0'),
		Commit:           rosterCommitHex('1'),
		Decision:         "user approved delivery",
		Members:          []api.IntegrationMember{{TaskID: task.Task.TaskID, DeliveryCommit: rosterCommitHex('2'), Revision: task.Task.Revision, Generation: task.Claim.Generation}},
	}
	digest, err := api.IntegrationRosterDigest(fullInput)
	if err != nil {
		t.Fatal(err)
	}
	part := api.IntegrationRosterPart{
		GroupID:          group,
		ActorExecutionID: lease.Claim.ExecutionID,
		ExecutionID:      fullInput.ExecutionID,
		Count:            1,
		Index:            0,
		Members:          fullInput.Members,
	}
	if status, apiErr := postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, digest, "gc-host", lease, part); status != http.StatusOK {
		t.Fatalf("upload part 0: HTTP %d %+v", status, apiErr)
	}

	// Persist a completed integration-claim receipt + settled current.json
	// matching the exact scope and request digest of a settled paged claim.
	const claimKey = "idem-paged-claim-replay-1"
	headInput := fullInput
	headInput.Members, headInput.Edges = nil, nil
	operation := "integration-claim:" + targetID
	scope := receiptScope{key: claimKey, holder: holderDigest(holder{token: lease.Token})}
	wantGrant := api.IntegrationGrant{
		Integration: api.Integration{
			ID:                  targetID,
			Phase:               "reserved",
			Status:              api.ClaimActive,
			ClientID:            "gc-host",
			AuthorityGeneration: lease.Claim.Generation,
			Generation:          1,
			Revision:            1,
			Request:             fullInput,
		},
		RenewInterval: api.DurationOf(f.s.renew),
		TTL:           api.DurationOf(f.s.ttl),
	}
	bodyRaw, err := json.Marshal(wantGrant)
	if err != nil {
		t.Fatal(err)
	}
	storedRec := receipt{
		Schema:    receiptSchema,
		Key:       claimKey,
		Operation: operation,
		Digest:    requestDigest(operation, fullInput),
		Status:    receiptDone,
		HTTP:      http.StatusOK,
		Body:      bodyRaw,
		CreatedAt: f.clock.now().UTC(),
	}
	if err := writeJSON(p.root, scope.receipt(operation).rel(), storedRec); err != nil {
		t.Fatal(err)
	}
	// Mark integration as settled ("integrated") and expire the staged roster files.
	seedIntegrationRecord(t, p.root, targetID, "integrated")
	rosterDir, err := rosterDirectory(targetID, digest, group, holder{clientID: "gc-host", generation: lease.Claim.Generation})
	if err != nil {
		t.Fatal(err)
	}
	rosterAbs := filepath.Join(p.root, servicePath(rosterDir))
	old := f.clock.now().UTC().Add(-48 * time.Hour)
	for _, relFile := range []string{"head.json", filepath.Join("parts", "0.json")} {
		if err := os.Chtimes(filepath.Join(rosterAbs, relFile), old, old); err != nil {
			t.Fatal(err)
		}
	}
	// Advance clock well past coordinator lease TTL so the lease is expired too.
	f.clock.advance(48 * time.Hour)

	// Server GC reclaims the settled staged roster directory.
	gcRep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if gcRep.Incomplete() || gcRep.Projects[0].Rosters.Rosters != 1 {
		t.Fatalf("expected GC to reclaim settled roster: %+v", gcRep.Projects[0])
	}
	if _, err := os.Stat(rosterAbs); !os.IsNotExist(err) {
		t.Fatalf("staged roster %s should have been deleted by GC: %v", rosterAbs, err)
	}

	// Same-key retry after GC and lease expiry MUST replay the stored IntegrationGrant (HTTP 200).
	postClaim := func(reqDigest string, body api.IntegrationRequest) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/projects/"+a.ID()+"/integrations/"+targetID+"/rosters/"+reqDigest+"/claim", bytes.NewReader(raw))
		req.Header.Set(api.HeaderProtocol, "8")
		req.Header.Set(api.HeaderClientID, "gc-host")
		req.Header.Set(api.HeaderClaimGen, fmt.Sprint(lease.Claim.Generation))
		req.Header.Set(api.HeaderClaimToken, lease.Token)
		req.Header.Set(api.HeaderIdempotencyKey, claimKey)
		rw := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(rw, req)
		return rw
	}
	rw := postClaim(digest, headInput)
	if rw.Code != http.StatusOK {
		t.Fatalf("same-key claim replay after roster GC: HTTP %d body=%s", rw.Code, rw.Body.String())
	}
	var gotGrant api.IntegrationGrant
	if err := json.Unmarshal(rw.Body.Bytes(), &gotGrant); err != nil {
		t.Fatal(err)
	}
	if gotGrant.Integration.ID != targetID || gotGrant.Integration.Request.ExecutionID != fullInput.ExecutionID || len(gotGrant.Integration.Request.Members) != 1 || gotGrant.Token == "" {
		t.Fatalf("replayed grant incomplete: %+v", gotGrant)
	}

	// Mutating Commit under the same key must NOT replay the stored grant.
	changed := headInput
	changed.Commit = rosterCommitHex('f')
	rwChanged := postClaim(digest, changed)
	if rwChanged.Code == http.StatusOK {
		t.Fatalf("mismatched request must not replay stored grant: HTTP %d body=%s", rwChanged.Code, rwChanged.Body.String())
	}
}

// PMQA-008: Complete Go shell negative controls for AgeDue and Damaged facts
// in servergcroster.Evaluate.
func TestServerGCRosterKernelAgeAndDamagedNegativeControls(t *testing.T) {
	t.Run("mutating Evaluate AgeDue flag deletes young roster on disk", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		young := f.clock.now().UTC().Add(-10 * time.Minute)
		_, pubAbs, _ := seedPublicationRoster(t, p.root, "pub-neg-age", "host-a", rosterDigestHex('a'), []time.Time{young})

		prev := serverGCRosterStepFunc
		serverGCRosterStepFunc = func(s servergcroster.State, e servergcroster.Event, pr servergcroster.Params) (servergcroster.State, bool) {
			if ev, ok := e.(servergcroster.Evaluate); ok {
				ev.AgeDue = true
				return prev(s, ev, pr)
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCRosterStepFunc = prev }()

		if _, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(pubAbs); !os.IsNotExist(err) {
			t.Fatal("negative control failed: mutating Evaluate.AgeDue did not delete young roster")
		}
	})

	t.Run("mutating Evaluate Damaged flag deletes damaged roster instead of keeping it", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		const group = "20261214-gc-negdmg-group"
		tid := api.IntegrationID("refs/heads/v2-negdmg")
		_, intAbs, _ := seedIntegrationRoster(t, p.root, tid, rosterDigestHex('b'), group, "host-a", 1, &old, []time.Time{old})
		// Corrupt integrations/<target>/current.json marks the candidate damaged after leaf inspection.
		writeTimedFile(t, filepath.Join(p.root, servicePath(integrationName(tid))), []byte(`{corrupt`), old)

		prev := serverGCRosterStepFunc
		serverGCRosterStepFunc = func(s servergcroster.State, e servergcroster.Event, pr servergcroster.Params) (servergcroster.State, bool) {
			if ev, ok := e.(servergcroster.Evaluate); ok && ev.Damaged {
				ev.Damaged = false
				ev.AgeDue = true
				return prev(s, ev, pr)
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCRosterStepFunc = prev }()

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Projects[0].Rosters.Kept) != 0 {
			t.Fatalf("negative control failed: mutating Evaluate.Damaged still kept roster: %+v", rep.Projects[0].Rosters)
		}
		if _, err := os.Stat(intAbs); !os.IsNotExist(err) {
			t.Fatal("negative control failed: mutating Evaluate.Damaged did not delete damaged roster")
		}
	})
}

// PMQA-009: A publication leaf populated through successful HTTP uploads with
// differing per-page Count values must still be reclaimed once expired so
// shared project directory and byte quotas are released.
func TestServerGCRostersReclaimsMixedCountPublicationUploadAndFreesQuota(t *testing.T) {
	f := newGCFixture(t)
	a := f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	grant := claimQuotaTask(t, a, "mixed-count-pub", "")

	prevDirs := maxRosterProjectDirs
	maxRosterProjectDirs = 1
	t.Cleanup(func() { maxRosterProjectDirs = prevDirs })

	digest := rosterDigestHex('c')
	member := []api.PublicationMember{{TaskID: grant.Task.TaskID, Revision: grant.Task.Revision, Generation: grant.Claim.Generation}}
	// Both pages are valid per-page HTTP uploads under the same (pub, client, digest) leaf:
	// index 0 claims Count=1 (last page) and index 1 claims Count=2 (last page).
	page0 := api.PublicationRosterPart{
		PublicationRosterBinding: api.PublicationRosterBinding{Digest: digest, Count: 1},
		Index:                    0,
		Members:                  member,
	}
	page1 := api.PublicationRosterPart{
		PublicationRosterBinding: api.PublicationRosterBinding{Digest: digest, Count: 2},
		Index:                    1,
		Members:                  member,
	}
	if status, apiErr := postPublicationRosterHTTP(t, f.s, a.ID(), "pub-mixed-count", "gc-host", page0); status != http.StatusOK {
		t.Fatalf("upload page0: HTTP %d %+v", status, apiErr)
	}
	if status, apiErr := postPublicationRosterHTTP(t, f.s, a.ID(), "pub-mixed-count", "gc-host", page1); status != http.StatusOK {
		t.Fatalf("upload page1: HTTP %d %+v", status, apiErr)
	}

	// Project dir quota (1) is now full; a second distinct publication must receive HTTP 413.
	other := page0
	other.Digest = rosterDigestHex('d')
	if status, apiErr := postPublicationRosterHTTP(t, f.s, a.ID(), "pub-after-mixed", "gc-host", other); status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("expected 413 quota_exceeded while mixed-count leaf occupies quota: HTTP %d %+v", status, apiErr)
	}

	// Age both staged part files past --older-than and run GC.
	dir, err := publicationRosterDir("pub-mixed-count", "gc-host", page0.PublicationRosterBinding)
	if err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(p.root, servicePath(dir))
	old := f.clock.now().UTC().Add(-48 * time.Hour)
	for _, name := range []string{"0.json", "1.json"} {
		if err := os.Chtimes(filepath.Join(abs, "parts", name), old, old); err != nil {
			t.Fatal(err)
		}
	}

	rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	gp := rep.Projects[0]
	if rep.Incomplete() || gp.Rosters.Rosters != 1 || gp.Rosters.Files != 2 || len(gp.Rosters.Kept) != 0 {
		t.Fatalf("expired mixed-count publication leaf must be reclaimed, not Kept: %+v", gp)
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Fatalf("mixed-count leaf %s should have been removed: %v", abs, err)
	}

	// Directory quota is freed: uploading a new publication roster now succeeds with HTTP 200.
	if status, apiErr := postPublicationRosterHTTP(t, f.s, a.ID(), "pub-after-mixed", "gc-host", other); status != http.StatusOK {
		t.Fatalf("upload after GC reclaimed mixed-count leaf: HTTP %d %+v", status, apiErr)
	}
}

// PMQA-004 residual: When integration head.json declares Next=2 but a committed
// part in [0, Next) is missing on disk, GC must classify the leaf as damaged
// (Rosters.Kept, Incomplete=true) instead of deleting it as healthy.
func TestServerGCRostersMissingCommittedIntegrationPartKept(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	old := f.clock.now().UTC().Add(-48 * time.Hour)
	const group = "20261214-gc-missingpart-group"
	tid := api.IntegrationID("refs/heads/v2-missingpart")

	rel, abs, _ := seedIntegrationRoster(t, p.root, tid, rosterDigestHex('e'), group, "host-a", 1, &old, []time.Time{old, old})
	// Simulate disk corruption: head.json still declares Next=2, but parts/0.json vanished.
	if err := os.Remove(filepath.Join(abs, "parts", "0.json")); err != nil {
		t.Fatal(err)
	}

	rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	gp := rep.Projects[0]
	if !rep.Incomplete() || gp.Rosters.Rosters != 0 || gp.Rosters.Files != 0 || len(gp.Rosters.Kept) != 1 || gp.Rosters.Kept[0].ID != rel {
		t.Fatalf("expected missing committed part under head.json to enter Kept with zero deletions: %+v", gp)
	}
	if !fileExists(filepath.Join(abs, "head.json")) || !fileExists(filepath.Join(abs, "parts", "1.json")) {
		t.Fatal("damaged integration roster with missing committed part must stay intact on disk")
	}
}
