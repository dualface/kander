package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/servergcroster"
)

type rosterGCStepRecord struct {
	before servergcroster.State
	event  servergcroster.Event
	after  servergcroster.State
	ok     bool
}

func recordServerGCRosterSteps(t *testing.T) *[]rosterGCStepRecord {
	t.Helper()
	var log []rosterGCStepRecord
	prev := serverGCRosterStepFunc
	serverGCRosterStepFunc = func(s servergcroster.State, e servergcroster.Event, p servergcroster.Params) (servergcroster.State, bool) {
		next, ok := prev(s, e, p)
		log = append(log, rosterGCStepRecord{before: s, event: e, after: next, ok: ok})
		return next, ok
	}
	t.Cleanup(func() { serverGCRosterStepFunc = prev })
	return &log
}

func writeTimedFile(t *testing.T, path string, data []byte, mod time.Time) int64 {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
	return int64(len(data))
}

func seedPublicationRoster(t *testing.T, root, pubID, clientID, digest string, partTimes []time.Time) (rel string, abs string, bytes int64) {
	t.Helper()
	count := uint64(len(partTimes))
	dir, err := publicationRosterDir(pubID, clientID, api.PublicationRosterBinding{Digest: digest, Count: count})
	if err != nil {
		t.Fatal(err)
	}
	rel = filepath.ToSlash(dir)
	abs = filepath.Join(root, servicePath(dir))
	for i, mod := range partTimes {
		part := api.PublicationRosterPart{
			PublicationRosterBinding: api.PublicationRosterBinding{Digest: digest, Count: count},
			Index:                    uint64(i),
			Members:                  []api.PublicationMember{{TaskID: "20261214-seed-task", Revision: 1, Generation: 1}},
		}
		raw, err := json.MarshalIndent(part, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		bytes += writeTimedFile(t, filepath.Join(root, servicePath(rosterPartName(dir, uint64(i)))), append(raw, '\n'), mod)
	}
	return rel, abs, bytes
}

func seedIntegrationRoster(t *testing.T, root, targetID, digest, group, clientID string, gen uint64, headMod *time.Time, partTimes []time.Time) (rel string, abs string, bytes int64) {
	t.Helper()
	dir, err := rosterDirectory(targetID, digest, group, holder{clientID: clientID, generation: gen})
	if err != nil {
		t.Fatal(err)
	}
	rel = filepath.ToSlash(dir)
	abs = filepath.Join(root, servicePath(dir))
	count := max(uint64(len(partTimes)), 1)
	if headMod != nil {
		head := integrationRosterHead{
			Group:      group,
			Client:     clientID,
			Actor:      "coord-" + group,
			Execution:  "int-exec-" + group,
			Generation: gen,
			Count:      count,
			Next:       uint64(len(partTimes)),
		}
		raw, err := json.MarshalIndent(head, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		bytes += writeTimedFile(t, filepath.Join(abs, "head.json"), append(raw, '\n'), *headMod)
	}
	for i, mod := range partTimes {
		part := api.IntegrationRosterPart{
			GroupID:          group,
			ActorExecutionID: "coord-" + group,
			ExecutionID:      "int-exec-" + group,
			Count:            count,
			Index:            uint64(i),
			Members:          []api.IntegrationMember{{TaskID: "20261214-seed-task", DeliveryCommit: rosterCommitHex('a'), Revision: 1, Generation: 1}},
		}
		raw, err := json.MarshalIndent(part, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		bytes += writeTimedFile(t, filepath.Join(root, servicePath(rosterPartName(dir, uint64(i)))), append(raw, '\n'), mod)
	}
	return rel, abs, bytes
}

func seedPublicationRecord(t *testing.T, root, pubID, status string) {
	t.Helper()
	raw, err := json.MarshalIndent(api.Publication{
		PublicationPrepare: api.PublicationPrepare{ID: pubID, Operation: "review-plan"},
		Status:             status,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, servicePath("publications", pubID+".json"))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func seedIntegrationRecord(t *testing.T, root, targetID, phase string) {
	t.Helper()
	rec := integrationRecord{Value: api.Integration{ID: targetID, Phase: phase, Generation: 1, Revision: 1}}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, servicePath(integrationName(targetID)))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func seedBoundIntegrationRecord(t *testing.T, root, targetRef, group, clientID string, authGen uint64, phase string) (targetID, digest string) {
	t.Helper()
	targetID = api.IntegrationID(targetRef)
	req := api.IntegrationRequest{
		Purpose:          "deliver",
		TargetRef:        targetRef,
		GroupID:          group,
		ActorExecutionID: "coord-" + group,
		ExecutionID:      "int-exec-" + group,
		Commit:           rosterCommitHex('c'),
		Members:          []api.IntegrationMember{{TaskID: "20261214-seed-task", DeliveryCommit: rosterCommitHex('a'), Revision: 1, Generation: 1}},
	}
	var err error
	digest, err = api.IntegrationRosterDigest(req)
	if err != nil {
		t.Fatal(err)
	}
	rec := integrationRecord{
		Value: api.Integration{
			ID:                  targetID,
			Phase:               phase,
			ClientID:            clientID,
			AuthorityGeneration: authGen,
			Generation:          1,
			Revision:            1,
			Request:             req,
		},
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, servicePath(integrationName(targetID)))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return targetID, digest
}

func TestServerGCReclaimsExpiredRostersOnlineAndOffline(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	old := f.clock.now().UTC().Add(-48 * time.Hour)

	const group = "20261214-gc-reclaim-group"
	var wantBytes int64

	// 1. Orphaned publication roster (no publications/*.json).
	_, pubOrphanAbs, b := seedPublicationRoster(t, p.root, "pub-orphan", "host-a", rosterDigestHex('1'), []time.Time{old})
	wantBytes += b
	// 2. Published publication roster (terminal).
	seedPublicationRecord(t, p.root, "pub-done", "published")
	_, pubDoneAbs, b := seedPublicationRoster(t, p.root, "pub-done", "host-a", rosterDigestHex('2'), []time.Time{old, old.Add(time.Minute)})
	wantBytes += b
	// 3. Orphaned integration roster (no integrations/<target>/current.json).
	tOrphan := api.IntegrationID("refs/heads/v2-orphan")
	_, intOrphanAbs, b := seedIntegrationRoster(t, p.root, tOrphan, rosterDigestHex('3'), group, "host-a", 1, &old, []time.Time{old, old})
	wantBytes += b
	// 4. Terminal integration rosters: integrated, released, uncertain.
	terminalAbs := []string{pubOrphanAbs, pubDoneAbs, intOrphanAbs}
	for idx, phase := range []string{"integrated", "released", "uncertain"} {
		tid := api.IntegrationID("refs/heads/v2-" + phase)
		seedIntegrationRecord(t, p.root, tid, phase)
		_, abs, nb := seedIntegrationRoster(t, p.root, tid, rosterDigestHex(byte('4'+idx)), group, "host-a", 1, &old, []time.Time{old})
		wantBytes += nb
		terminalAbs = append(terminalAbs, abs)
	}
	// Total: 6 rosters, files = 1 + 2 + 3 + 2 + 2 + 2 = 12.
	const wantRosters = 6
	const wantFiles = 12

	// Online dry-run must count accurately without mutating disk.
	plan, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: true, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	gp := plan.Projects[0]
	if !gp.HasWork() || plan.Incomplete() || gp.Rosters.Rosters != wantRosters || gp.Rosters.Files != wantFiles || gp.Rosters.Bytes != wantBytes || len(gp.Rosters.Kept) != 0 {
		t.Fatalf("dry-run report mismatch: %+v", gp)
	}
	for _, dir := range terminalAbs {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("dry-run must preserve %s: %v", dir, err)
		}
	}

	// Online real run removes all 6 rosters and prunes empty parents while preserving staging roots.
	rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	gp = rep.Projects[0]
	if rep.Incomplete() || gp.Rosters.Rosters != wantRosters || gp.Rosters.Files != wantFiles || gp.Rosters.Bytes != wantBytes || len(gp.Rosters.Kept) != 0 {
		t.Fatalf("run report mismatch: %+v", gp)
	}
	for _, dir := range terminalAbs {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("run must remove %s, stat err=%v", dir, err)
		}
	}
	for _, rootName := range []string{publicationRostersRoot, integrationRostersRoot} {
		rootDir := filepath.Join(p.root, servicePath(rootName))
		entries, err := os.ReadDir(rootDir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("staging root %s must remain empty after parent pruning: entries=%v err=%v", rootName, entries, err)
		}
	}

	// OfflineGC parity: seed fresh expired rosters, close server, run OpenOfflineGC.
	oldOffline := time.Now().UTC().Add(-48 * time.Hour)
	_, offPubAbs, offPubBytes := seedPublicationRoster(t, p.root, "pub-offline", "host-b", rosterDigestHex('a'), []time.Time{oldOffline})
	tOff := api.IntegrationID("refs/heads/v2-offline")
	_, offIntAbs, offIntBytes := seedIntegrationRoster(t, p.root, tOff, rosterDigestHex('b'), group, "host-b", 1, &oldOffline, []time.Time{oldOffline})
	dataDir := f.s.data
	f.http.Close()
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}

	off, err := OpenOfflineGC(dataDir, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer off.Close()
	offPlan, err := off.Run(t.Context(), api.ServerGCRequest{Project: "demo", DryRun: true, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if offPlan.Incomplete() || offPlan.Projects[0].Rosters.Rosters != 2 || offPlan.Projects[0].Rosters.Files != 3 || offPlan.Projects[0].Rosters.Bytes != offPubBytes+offIntBytes {
		t.Fatalf("offline dry-run mismatch: %+v", offPlan.Projects[0])
	}
	offRep, err := off.Run(t.Context(), api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if offRep.Incomplete() || offRep.Projects[0].Rosters.Rosters != 2 || offRep.Projects[0].Rosters.Files != 3 || offRep.Projects[0].Rosters.Bytes != offPubBytes+offIntBytes {
		t.Fatalf("offline run mismatch: %+v", offRep.Projects[0])
	}
	for _, dir := range []string{offPubAbs, offIntAbs} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("offline gc must remove %s: err=%v", dir, err)
		}
	}
}

func TestServerGCProtectsActiveAndYoungRostersWithoutKept(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	stubCompaction(t, noCompaction)
	p := gcProject(t, f, "demo")
	now := f.clock.now().UTC()
	old := now.Add(-48 * time.Hour)
	young := now.Add(-10 * time.Minute)
	const group = "20261214-gc-protect-group"

	// 1. Active prepared publication (expired timestamp).
	seedPublicationRecord(t, p.root, "pub-prepared", "prepared")
	_, pubPreparedAbs, _ := seedPublicationRoster(t, p.root, "pub-prepared", "host-a", rosterDigestHex('1'), []time.Time{old})
	// 2. Young publication (part 0 old, part 1 young => latest ModTime is young).
	_, pubYoungAbs, _ := seedPublicationRoster(t, p.root, "pub-young", "host-a", rosterDigestHex('2'), []time.Time{old, young})
	// 3. Active reserved integration bound to this exact roster (expired timestamp).
	tRes, dRes := seedBoundIntegrationRecord(t, p.root, "refs/heads/v2-reserved", group, "host-a", 1, "reserved")
	_, intResAbs, _ := seedIntegrationRoster(t, p.root, tRes, dRes, group, "host-a", 1, &old, []time.Time{old})
	// 4. Active pushing integration bound to this exact roster (expired timestamp).
	tPush, dPush := seedBoundIntegrationRecord(t, p.root, "refs/heads/v2-pushing", group, "host-a", 1, "pushing")
	_, intPushAbs, _ := seedIntegrationRoster(t, p.root, tPush, dPush, group, "host-a", 1, &old, []time.Time{old})
	// 5. Young integration (head old, part 0 young => latest ModTime is young).
	tYoung := api.IntegrationID("refs/heads/v2-young")
	_, intYoungAbs, _ := seedIntegrationRoster(t, p.root, tYoung, rosterDigestHex('5'), group, "host-a", 1, &old, []time.Time{young})

	protected := []string{pubPreparedAbs, pubYoungAbs, intResAbs, intPushAbs, intYoungAbs}

	for _, dry := range []bool{true, false} {
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: dry, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if rep.Incomplete() || gp.HasWork() || gp.Rosters.Rosters != 0 || gp.Rosters.Files != 0 || len(gp.Rosters.Kept) != 0 || len(gp.Errors) != 0 {
			t.Fatalf("dry=%v: protected/young rosters must skip cleanly without Kept or Errors: %+v", dry, gp)
		}
		for _, dir := range protected {
			if _, err := os.Stat(dir); err != nil {
				t.Fatalf("dry=%v: protected roster %s was removed: %v", dry, dir, err)
			}
		}
	}
}

func TestServerGCRostersDamagedAndFailClosed(t *testing.T) {
	t.Run("damaged entries become Kept while healthy siblings are reclaimed", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		const group = "20261214-gc-damaged-group"

		// Healthy expired sibling.
		_, healthyAbs, _ := seedPublicationRoster(t, p.root, "pub-healthy", "host-a", rosterDigestHex('1'), []time.Time{old})
		// 1. Unexpected file inside publication leaf.
		extraRel, extraAbs, _ := seedPublicationRoster(t, p.root, "pub-extra", "host-a", rosterDigestHex('2'), []time.Time{old})
		writeTimedFile(t, filepath.Join(extraAbs, "unexpected.txt"), []byte("x"), old)
		// 2. Truncated JSON inside a validly named publication part file.
		truncRel, truncAbs, _ := seedPublicationRoster(t, p.root, "pub-trunc", "host-a", rosterDigestHex('3'), []time.Time{old})
		writeTimedFile(t, filepath.Join(truncAbs, "parts", "0.json"), []byte(`{"digest":"truncated`), old)
		// 3. Invalid segment name at leaf depth.
		badSegRel := publicationRostersRoot + "/not-a-hash/bad/seg"
		writeTimedFile(t, filepath.Join(p.root, servicePath(badSegRel), "parts", "0.json"), []byte("{}\n"), old)
		// 4. Corrupt integrations/<target>/current.json.
		tCorrupt := api.IntegrationID("refs/heads/v2-corrupt")
		corruptRel, corruptAbs, _ := seedIntegrationRoster(t, p.root, tCorrupt, rosterDigestHex('6'), group, "host-a", 1, &old, []time.Time{old})
		writeTimedFile(t, filepath.Join(p.root, servicePath(integrationName(tCorrupt))), []byte("{corrupt"), old)
		// 5. Unknown integration phase.
		tUnknown := api.IntegrationID("refs/heads/v2-unknown")
		seedIntegrationRecord(t, p.root, tUnknown, "mystery-phase")
		unknownRel, unknownAbs, _ := seedIntegrationRoster(t, p.root, tUnknown, rosterDigestHex('7'), group, "host-a", 1, &old, []time.Time{old})

		wantKept := []string{extraRel, truncRel, badSegRel, corruptRel, unknownRel}
		if runtime.GOOS != "windows" {
			// 6. Symlink inside publication-rosters tree.
			linkRel := publicationRostersRoot + "/escape-link"
			if err := os.Symlink(t.TempDir(), filepath.Join(p.root, servicePath(linkRel))); err != nil {
				t.Fatal(err)
			}
			wantKept = append(wantKept, linkRel)
			// 7. Unreadable regular file inside publication leaf (non-root Unix).
			if os.Geteuid() != 0 {
				unreadableRel, unreadableAbs, _ := seedPublicationRoster(t, p.root, "pub-unreadable", "host-a", rosterDigestHex('8'), []time.Time{old})
				partFile := filepath.Join(unreadableAbs, "parts", "0.json")
				if err := os.Chmod(partFile, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(partFile, 0o600) })
				wantKept = append(wantKept, unreadableRel)
			}
		}

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if !rep.Incomplete() || gp.Rosters.Rosters != 1 {
			t.Fatalf("expected 1 healthy removal and Incomplete=true: %+v", gp)
		}
		if _, err := os.Stat(healthyAbs); !os.IsNotExist(err) {
			t.Fatalf("healthy sibling should have been removed: %v", err)
		}
		for _, dir := range []string{extraAbs, corruptAbs, unknownAbs} {
			if _, err := os.Stat(dir); err != nil {
				t.Fatalf("damaged candidate %s must stay intact: %v", dir, err)
			}
		}
		keptIDs := make([]string, 0, len(gp.Rosters.Kept))
		for _, k := range gp.Rosters.Kept {
			keptIDs = append(keptIDs, k.ID)
		}
		for _, id := range wantKept {
			if !slices.Contains(keptIDs, id) {
				t.Fatalf("expected %q in Rosters.Kept, got %v", id, keptIDs)
			}
		}
	})

	t.Run("corrupt publication record fails closed for all publication-rosters while reclaiming integration-rosters", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		const group = "20261214-gc-puberr-group"

		// Corrupt publications/bad.json.
		writeTimedFile(t, filepath.Join(p.root, servicePath("publications", "bad.json")), []byte("{not-json"), old)
		_, pubAbs, _ := seedPublicationRoster(t, p.root, "unrelated-pub", "host-a", rosterDigestHex('1'), []time.Time{old})
		tInt := api.IntegrationID("refs/heads/v2-ok-int")
		_, intAbs, _ := seedIntegrationRoster(t, p.root, tInt, rosterDigestHex('2'), group, "host-a", 1, &old, []time.Time{old})

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if !rep.Incomplete() || len(gp.Errors) == 0 || gp.Rosters.Rosters != 1 {
			t.Fatalf("expected publication fail-closed error + 1 integration removal: %+v", gp)
		}
		if _, err := os.Stat(pubAbs); err != nil {
			t.Fatalf("publication roster must be preserved when publications/ is corrupt: %v", err)
		}
		if _, err := os.Stat(intAbs); !os.IsNotExist(err) {
			t.Fatalf("integration roster should still be reclaimed: %v", err)
		}
	})
}

func TestServerGCRostersDeletionOrderAndCrashRecovery(t *testing.T) {
	t.Run("integration removes head.json strictly before parts/*.json", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		const group = "20261214-gc-order-group"
		tid := api.IntegrationID("refs/heads/v2-order")
		rel, _, _ := seedIntegrationRoster(t, p.root, tid, rosterDigestHex('a'), group, "host-a", 1, &old, []time.Time{old, old})

		var order []string
		prevRemove := rosterRemoveStep
		rosterRemoveStep = func(name string) error {
			order = append(order, name)
			return nil
		}
		t.Cleanup(func() { rosterRemoveStep = prevRemove })

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Incomplete() || rep.Projects[0].Rosters.Rosters != 1 || rep.Projects[0].Rosters.Files != 3 {
			t.Fatalf("unexpected report: %+v", rep.Projects[0])
		}
		want := []string{rel + "/head.json", rel + "/parts/0.json", rel + "/parts/1.json", rel + "/parts", rel}
		if !slices.Equal(order, want) {
			t.Fatalf("deletion order = %v, want %v", order, want)
		}
	})

	t.Run("head.json removal failure stops before deleting any part file", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		const group = "20261214-gc-headfail-group"
		tid := api.IntegrationID("refs/heads/v2-headfail")
		rel, abs, _ := seedIntegrationRoster(t, p.root, tid, rosterDigestHex('b'), group, "host-a", 1, &old, []time.Time{old, old})

		prevRemove := rosterRemoveStep
		rosterRemoveStep = func(name string) error {
			if strings.HasSuffix(name, "/head.json") {
				return errors.New("injected head unlink failure")
			}
			t.Errorf("must not remove %s after head.json failed", name)
			return nil
		}
		t.Cleanup(func() { rosterRemoveStep = prevRemove })

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if !rep.Incomplete() || gp.Rosters.Rosters != 0 || gp.Rosters.Files != 0 || len(gp.Rosters.Kept) != 1 || gp.Rosters.Kept[0].ID != rel {
			t.Fatalf("expected kept roster on head failure: %+v", gp)
		}
		if !fileExists(filepath.Join(abs, "head.json")) || !fileExists(filepath.Join(abs, "parts", "0.json")) {
			t.Fatal("head.json and parts must remain untouched after head failure")
		}
	})

	t.Run("crash after head.json removal converges cleanly on next gc", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		const group = "20261214-gc-crash-group"
		tid := api.IntegrationID("refs/heads/v2-crash")
		// Seed without head.json (simulating crash immediately after head.json unlink).
		_, abs, wantBytes := seedIntegrationRoster(t, p.root, tid, rosterDigestHex('c'), group, "host-a", 1, nil, []time.Time{old, old})

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if rep.Incomplete() || gp.Rosters.Rosters != 1 || gp.Rosters.Files != 2 || gp.Rosters.Bytes != wantBytes {
			t.Fatalf("crash-after-head convergence failed: %+v", gp)
		}
		if _, err := os.Stat(abs); !os.IsNotExist(err) {
			t.Fatalf("leaf dir %s should be removed after recovery", abs)
		}
	})
}

func TestServerGCRostersBarriersAndBatchCancellation(t *testing.T) {
	t.Run("import-pending.json skips project and stops direct roster pass with zero mutations", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		_, pubAbs, _ := seedPublicationRoster(t, p.root, "pub-import-pending", "host-a", rosterDigestHex('9'), []time.Time{old})
		if err := os.WriteFile(filepath.Join(p.root, "control", "import-pending.json"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Incomplete() || len(rep.Projects[0].Errors) == 0 || !fileExists(filepath.Join(pubAbs, "parts", "0.json")) {
			t.Fatalf("import-pending must preserve staged roster: %+v", rep.Projects[0])
		}
		// Direct admitRosterPass check verifies the kernel stops on ImportPend=true too.
		steps := recordServerGCRosterSteps(t)
		if err := admitRosterPass(importPending(p.root), nil); err == nil {
			t.Fatal("admitRosterPass must refuse when import-pending.json exists")
		}
		if len(*steps) == 0 || !servergcroster.IsStopped((*steps)[0].after, serverGCRosterParams) {
			t.Fatalf("expected Stopped verdict on ImportPend=true, got %+v", *steps)
		}
	})

	t.Run("prepared board transaction stops roster stage with zero mutations", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		_, pubAbs, _ := seedPublicationRoster(t, p.root, "pub-tx", "host-a", rosterDigestHex('1'), []time.Time{old})

		opsDir := filepath.Join(p.board, ".kander", "operations")
		if err := os.MkdirAll(opsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(board.OperationRecord{Schema: 1, ID: "op-prepared-roster", Phase: "prepared"})
		if err := os.WriteFile(filepath.Join(opsDir, "op-prepared-roster.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}

		steps := recordServerGCRosterSteps(t)
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if !rep.Incomplete() || gp.Rosters.Rosters != 0 || !fileExists(filepath.Join(pubAbs, "parts", "0.json")) {
			t.Fatalf("prepared tx must keep staged roster intact: %+v", gp)
		}
		var sawStopped bool
		for _, rec := range *steps {
			if ev, ok := rec.event.(servergcroster.Evaluate); ok && ev.TxPending && servergcroster.IsStopped(rec.after, serverGCRosterParams) {
				sawStopped = true
			}
		}
		if !sawStopped {
			t.Fatalf("expected Evaluate{TxPending:true} -> Stopped, steps=%+v", *steps)
		}
	})

	t.Run("held journal.lock triggers board.lock_busy and stops roster stage with zero mutations", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		_, pubAbs, _ := seedPublicationRoster(t, p.root, "pub-jlock", "host-a", rosterDigestHex('a'), []time.Time{old})

		lockPath := filepath.Join(p.board, ".kander", "locks", "journal.lock")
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
			t.Fatalf("acquire journal.lock: held=%v err=%v", held, err)
		}
		defer lock.Unlock()

		steps := recordServerGCRosterSteps(t)
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if !rep.Incomplete() || gp.Rosters.Rosters != 0 || !fileExists(filepath.Join(pubAbs, "parts", "0.json")) {
			t.Fatalf("held journal.lock must stop roster stage with zero deletions: %+v", gp)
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
	})

	t.Run("held project lock stops roster stage with NoWait and zero mutations", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		_, pubAbs, _ := seedPublicationRoster(t, p.root, "pub-busy", "host-a", rosterDigestHex('2'), []time.Time{old})

		p.mu.Lock()
		defer p.mu.Unlock()
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if !rep.Incomplete() || len(gp.Errors) == 0 || gp.Rosters.Rosters != 0 || !fileExists(filepath.Join(pubAbs, "parts", "0.json")) {
			t.Fatalf("held project lock must skip roster stage without waiting or deleting: %+v", gp)
		}
	})

	t.Run("canceled context stops between roster batches", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		_, abs1, _ := seedPublicationRoster(t, p.root, "pub-batch-1", "host-a", rosterDigestHex('1'), []time.Time{old})
		_, abs2, _ := seedPublicationRoster(t, p.root, "pub-batch-2", "host-a", rosterDigestHex('2'), []time.Time{old})

		prevBatch := gcRosterBatch
		gcRosterBatch = 1
		t.Cleanup(func() { gcRosterBatch = prevBatch })

		ctx, cancel := context.WithCancel(t.Context())
		prevRemove := rosterRemoveStep
		rosterRemoveStep = func(name string) error {
			cancel()
			return nil
		}
		t.Cleanup(func() { rosterRemoveStep = prevRemove })

		run := gcRun{data: f.s.data, version: "test", now: f.clock.now, targets: f.s.gcTargets("demo")}
		rep := run.run(ctx, gcOptions{project: "demo", olderThan: time.Hour, logKeep: 1 << 20})
		gp := rep.Projects[0]
		if !rep.Incomplete() || gp.Rosters.Rosters != 1 || len(gp.Errors) == 0 {
			t.Fatalf("expected 1 completed batch then cancellation error: %+v", gp)
		}
		if _, err1 := os.Stat(abs1); err1 == nil {
			if _, err2 := os.Stat(abs2); err2 == nil {
				t.Fatal("expected first batch roster to be removed before cancellation")
			}
		}
	})
}

func TestServerGCRosterKernelNegativeControls(t *testing.T) {
	t.Run("mutating Evaluate DryRun flag deletes on disk during DryRun=true", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		_, pubAbs, _ := seedPublicationRoster(t, p.root, "pub-neg-dry", "host-a", rosterDigestHex('1'), []time.Time{old})

		prev := serverGCRosterStepFunc
		serverGCRosterStepFunc = func(s servergcroster.State, e servergcroster.Event, pr servergcroster.Params) (servergcroster.State, bool) {
			if ev, ok := e.(servergcroster.Evaluate); ok {
				ev.DryRun = false
				return prev(s, ev, pr)
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCRosterStepFunc = prev }()

		if _, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: true, OlderThan: "1h", LogKeep: 1 << 20}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(pubAbs); !os.IsNotExist(err) {
			t.Fatal("negative control failed: mutating Evaluate.DryRun did not delete roster on disk")
		}
	})

	t.Run("mutating Evaluate ActiveRef flag deletes prepared publication roster", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		seedPublicationRecord(t, p.root, "pub-neg-active", "prepared")
		_, pubAbs, _ := seedPublicationRoster(t, p.root, "pub-neg-active", "host-a", rosterDigestHex('2'), []time.Time{old})

		prev := serverGCRosterStepFunc
		serverGCRosterStepFunc = func(s servergcroster.State, e servergcroster.Event, pr servergcroster.Params) (servergcroster.State, bool) {
			if ev, ok := e.(servergcroster.Evaluate); ok {
				ev.ActiveRef = false
				return prev(s, ev, pr)
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCRosterStepFunc = prev }()

		if _, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(pubAbs); !os.IsNotExist(err) {
			t.Fatal("negative control failed: mutating Evaluate.ActiveRef did not delete active roster")
		}
	})

	t.Run("refusing RemoveHead leaves head.json and parts intact and records Kept", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		const group = "20261214-gc-neghead-group"
		tid := api.IntegrationID("refs/heads/v2-neghead")
		rel, abs, _ := seedIntegrationRoster(t, p.root, tid, rosterDigestHex('3'), group, "host-a", 1, &old, []time.Time{old})

		prev := serverGCRosterStepFunc
		serverGCRosterStepFunc = func(s servergcroster.State, e servergcroster.Event, pr servergcroster.Params) (servergcroster.State, bool) {
			if _, ok := e.(servergcroster.RemoveHead); ok {
				return s, false
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCRosterStepFunc = prev }()

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if !rep.Incomplete() || gp.Rosters.Files != 0 || len(gp.Rosters.Kept) != 1 || gp.Rosters.Kept[0].ID != rel {
			t.Fatalf("refused RemoveHead must record Kept with zero deletions: %+v", gp)
		}
		if !fileExists(filepath.Join(abs, "head.json")) || !fileExists(filepath.Join(abs, "parts", "0.json")) {
			t.Fatal("refused RemoveHead must leave head.json and parts untouched")
		}
	})

	t.Run("refusing RemoveParts leaves parts intact and records Kept", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		rel, abs, _ := seedPublicationRoster(t, p.root, "pub-neg-parts", "host-a", rosterDigestHex('4'), []time.Time{old})

		prev := serverGCRosterStepFunc
		serverGCRosterStepFunc = func(s servergcroster.State, e servergcroster.Event, pr servergcroster.Params) (servergcroster.State, bool) {
			if _, ok := e.(servergcroster.RemoveParts); ok {
				return s, false
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCRosterStepFunc = prev }()

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if !rep.Incomplete() || gp.Rosters.Files != 0 || len(gp.Rosters.Kept) != 1 || gp.Rosters.Kept[0].ID != rel {
			t.Fatalf("refused RemoveParts must record Kept with zero deletions: %+v", gp)
		}
		if !fileExists(filepath.Join(abs, "parts", "0.json")) {
			t.Fatal("refused RemoveParts must leave parts/0.json untouched")
		}
	})

	t.Run("refusing FinishClean leaves leaf dir and records Kept", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		old := f.clock.now().UTC().Add(-48 * time.Hour)
		rel, abs, _ := seedPublicationRoster(t, p.root, "pub-neg-clean", "host-a", rosterDigestHex('5'), []time.Time{old})

		prev := serverGCRosterStepFunc
		serverGCRosterStepFunc = func(s servergcroster.State, e servergcroster.Event, pr servergcroster.Params) (servergcroster.State, bool) {
			if _, ok := e.(servergcroster.FinishClean); ok {
				return s, false
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCRosterStepFunc = prev }()

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		gp := rep.Projects[0]
		if !rep.Incomplete() || gp.Rosters.Rosters != 0 || len(gp.Rosters.Kept) != 1 || gp.Rosters.Kept[0].ID != rel {
			t.Fatalf("refused FinishClean must keep Rosters=0 and record Kept: %+v", gp)
		}
		if _, err := os.Stat(abs); err != nil {
			t.Fatalf("refused FinishClean must not remove leaf dir %s: %v", abs, err)
		}
	})
}
