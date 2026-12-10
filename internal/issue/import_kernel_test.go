package issue

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/issueimport"
)

func TestIssueImportRefinesKernelEndToEnd(t *testing.T) {
	t.Run("create_reuse_and_future_schema_version", func(t *testing.T) {
		root := importTestBoard(t)
		repo := importTestRepository()
		snap, err := BuildImportSnapshot(importTestSnapshot(repo, 42))
		if err != nil {
			t.Fatal(err)
		}
		opts := ImportOptions{Language: "en"}

		// 1. Clean board scans to Searching; Decide selects CreateCanonical.
		view, err := board.Scan(root)
		if err != nil {
			t.Fatal(err)
		}
		_, st, err := scanImportedCard(view, snap.SourceKey)
		if err != nil || st.ScanState != issueimport.ScanStateSearching {
			t.Fatalf("clean scan = (%+v, %v)", st, err)
		}
		decided, ok := issueimport.Step(st, issueimport.Decide{
			IdentityValid:   true,
			CanonicalFree:   true,
			AlternativeFree: true,
		}, issueImportParams)
		if !ok || decided.Decision != issueimport.DecisionCreateCanonical || !issueimport.ShouldCreate(decided, issueImportParams) {
			t.Fatalf("kernel clean decide = (%+v, %v)", decided, ok)
		}

		first, err := PublishImport(root, snap, opts)
		if err != nil {
			t.Fatal(err)
		}
		if first.Existing {
			t.Fatalf("first import reported existing: %+v", first)
		}

		// 2. Existing schema_version=1 card is reused by both fast-path Import and PublishImport.
		index, err := LoadIndex(root)
		if err != nil {
			t.Fatal(err)
		}
		_, inIndex := index[snap.SourceKey]
		if _, reuse := issueimport.Step(issueimport.Initial(issueImportParams), issueimport.FastPathReuse{InKnownSchemaIndex: inIndex}, issueImportParams); !reuse {
			t.Fatal("known schema v1 card did not qualify for fast-path reuse")
		}
		stub := &stubResolver{repository: repo, snapshot: importTestSnapshot(repo, 42)}
		fastRes, err := Import(t.Context(), stub, root, repo, 42, opts)
		if err != nil || !fastRes.Existing || fastRes.TaskID != first.TaskID || stub.issueCalls != 0 {
			t.Fatalf("fast-path import = %+v, calls=%d, err=%v", fastRes, stub.issueCalls, err)
		}

		// 3. Upgrade the attachment to future schema_version=2: LoadIndex skips it,
		//    yet scanImportedCard, Import, and PublishImport still reuse the card with zero new cards.
		sourcePath := filepath.Join(root, "backlog", first.TaskID, "source", "github-issue.json")
		v2 := snap
		v2.SchemaVersion = ImportSchema + 1
		rawV2, err := json.Marshal(v2)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sourcePath, rawV2, 0o600); err != nil {
			t.Fatal(err)
		}

		indexV2, err := LoadIndex(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, exists := indexV2[snap.SourceKey]; exists {
			t.Fatalf("LoadIndex should skip unknown schema version 2: %+v", indexV2)
		}

		viewV2, err := board.Scan(root)
		if err != nil {
			t.Fatal(err)
		}
		matched, stV2, err := scanImportedCard(viewV2, snap.SourceKey)
		if err != nil || matched.TaskID != first.TaskID || stV2.ScanState != issueimport.ScanStateMatchedExisting {
			t.Fatalf("v2 scan = (%+v, %+v, %v)", matched, stV2, err)
		}
		decidedV2, ok := issueimport.Step(stV2, issueimport.Decide{
			IdentityValid:   true,
			CanonicalFree:   true,
			AlternativeFree: true,
		}, issueImportParams)
		if !ok || !issueimport.ShouldReuse(decidedV2, issueImportParams) || issueimport.ShouldCreate(decidedV2, issueImportParams) {
			t.Fatalf("kernel v2 decide = (%+v, %v)", decidedV2, ok)
		}

		reusedPublish, err := PublishImport(root, snap, opts)
		if err != nil || !reusedPublish.Existing || reusedPublish.TaskID != first.TaskID {
			t.Fatalf("PublishImport on v2 card = (%+v, %v)", reusedPublish, err)
		}
		reusedImport, err := Import(t.Context(), stub, root, repo, 42, opts)
		if err != nil || !reusedImport.Existing || reusedImport.TaskID != first.TaskID {
			t.Fatalf("Import on v2 card = (%+v, %v)", reusedImport, err)
		}
		entries, err := os.ReadDir(filepath.Join(root, "backlog"))
		if err != nil || len(entries) != 1 {
			t.Fatalf("expected 1 card after v2 reuse, got %d (%v)", len(entries), err)
		}
	})

	t.Run("corrupt_attachment_refuses_fail_closed", func(t *testing.T) {
		root := importTestBoard(t)
		repo := importTestRepository()
		snap42, err := BuildImportSnapshot(importTestSnapshot(repo, 42))
		if err != nil {
			t.Fatal(err)
		}
		snap43, err := BuildImportSnapshot(importTestSnapshot(repo, 43))
		if err != nil {
			t.Fatal(err)
		}
		first, err := PublishImport(root, snap42, ImportOptions{Language: "en"})
		if err != nil {
			t.Fatal(err)
		}

		sourcePath := filepath.Join(root, "backlog", first.TaskID, "source", "github-issue.json")
		if err := os.WriteFile(sourcePath, []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}

		view, err := board.Scan(root)
		if err != nil {
			t.Fatal(err)
		}
		_, st, err := scanImportedCard(view, snap43.SourceKey)
		if err == nil || st.ScanState != issueimport.ScanStateScanError {
			t.Fatalf("corrupt scan = (%+v, %v), want ScanStateScanError and error", st, err)
		}
		if _, err := PublishImport(root, snap43, ImportOptions{Language: "en"}); err == nil {
			t.Fatal("PublishImport accepted import with corrupt attachment on board")
		}
		entries, err := os.ReadDir(filepath.Join(root, "backlog"))
		if err != nil || len(entries) != 1 {
			t.Fatalf("corrupt refusal created extra cards: %d (%v)", len(entries), err)
		}
	})

	t.Run("missing_source_key_attachment_refuses_fail_closed", func(t *testing.T) {
		root := importTestBoard(t)
		repo := importTestRepository()
		snap42, err := BuildImportSnapshot(importTestSnapshot(repo, 42))
		if err != nil {
			t.Fatal(err)
		}
		first, err := PublishImport(root, snap42, ImportOptions{Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		// Valid JSON lacking source_key must fail closed instead of being skipped as ValidOtherKey.
		sourcePath := filepath.Join(root, "backlog", first.TaskID, "source", "github-issue.json")
		if err := os.WriteFile(sourcePath, []byte(`{"schema_version":2}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		view, err := board.Scan(root)
		if err != nil {
			t.Fatal(err)
		}
		_, st, err := scanImportedCard(view, snap42.SourceKey)
		var issueErr *Error
		if !errors.As(err, &issueErr) || issueErr.Kind != ErrorImportConflict || st.ScanState != issueimport.ScanStateScanError {
			t.Fatalf("missing source_key scan = (%+v, %v), want ErrorImportConflict + ScanStateScanError", st, err)
		}
		if _, err := PublishImport(root, snap42, ImportOptions{Language: "en"}); err == nil {
			t.Fatal("PublishImport created a duplicate despite missing source_key attachment")
		}
		entries, err := os.ReadDir(filepath.Join(root, "backlog"))
		if err != nil || len(entries) != 1 {
			t.Fatalf("missing source_key refusal created extra cards: %d (%v)", len(entries), err)
		}
	})

	t.Run("mixed_corrupt_and_anchor_both_orders", func(t *testing.T) {
		repo := importTestRepository()
		snap42, err := BuildImportSnapshot(importTestSnapshot(repo, 42))
		if err != nil {
			t.Fatal(err)
		}
		v2 := snap42
		v2.SchemaVersion = ImportSchema + 1
		rawV2, err := json.Marshal(v2)
		if err != nil {
			t.Fatal(err)
		}

		// Create the exact same two cards (one valid schema-2 anchor for issue #42,
		// one unrelated card with a corrupt attachment) in both lexicographical orders.
		seedTwoCards := func(t *testing.T, root, anchorID, corruptID string) {
			t.Helper()
			for _, card := range []struct {
				id   string
				data []byte
			}{
				{anchorID, rawV2},
				{corruptID, []byte("{corrupt")},
			} {
				dir := filepath.Join(root, "backlog", card.id)
				if err := os.MkdirAll(filepath.Join(dir, "source"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "spec.md"), []byte("# Seed "+card.id+"\n\n- TYPE: Feature\n- SIZE: small\n- LANGUAGE: en\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "source", "github-issue.json"), card.data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}

		t.Run("corrupt_before_anchor_refuses", func(t *testing.T) {
			root := importTestBoard(t)
			seedTwoCards(t, root, "20260101-zzz-anchor-task", "20260101-aaa-corrupt-task")
			view, err := board.Scan(root)
			if err != nil {
				t.Fatal(err)
			}
			_, st, err := scanImportedCard(view, snap42.SourceKey)
			if err == nil || st.ScanState != issueimport.ScanStateScanError {
				t.Fatalf("corrupt-first scan = (%+v, %v), want ScanStateScanError", st, err)
			}
			if _, err := PublishImport(root, snap42, ImportOptions{Language: "en"}); err == nil {
				t.Fatal("PublishImport did not refuse when corrupt card preceded anchor")
			}
			entries, err := os.ReadDir(filepath.Join(root, "backlog"))
			if err != nil || len(entries) != 2 {
				t.Fatalf("expected 2 cards after refusal, got %d (%v)", len(entries), err)
			}
		})

		t.Run("anchor_before_corrupt_reuses", func(t *testing.T) {
			root := importTestBoard(t)
			const anchorID = "20260101-aaa-anchor-task"
			seedTwoCards(t, root, anchorID, "20260101-zzz-corrupt-task")
			view, err := board.Scan(root)
			if err != nil {
				t.Fatal(err)
			}
			matched, st, err := scanImportedCard(view, snap42.SourceKey)
			if err != nil || matched.TaskID != anchorID || st.ScanState != issueimport.ScanStateMatchedExisting {
				t.Fatalf("anchor-first scan = (%+v, %+v, %v), want %s", matched, st, err, anchorID)
			}
			res, err := PublishImport(root, snap42, ImportOptions{Language: "en"})
			if err != nil || !res.Existing || res.TaskID != anchorID {
				t.Fatalf("PublishImport anchor-first = (%+v, %v), want existing %s", res, err, anchorID)
			}
			entries, err := os.ReadDir(filepath.Join(root, "backlog"))
			if err != nil || len(entries) != 2 {
				t.Fatalf("expected 2 cards after reuse, got %d (%v)", len(entries), err)
			}
		})
	})

	t.Run("canonical_alternative_fallback_and_both_occupied_refusal", func(t *testing.T) {
		root := importTestBoard(t)
		repoA := importTestRepository()
		repoB := Repository{Host: "ghe.example.com", Owner: "dualface", Name: "kander", URL: "https://ghe.example.com/dualface/kander"}
		// Same owner/name/number yields the same canonical slug, distinct source keys.
		snapA, err := BuildImportSnapshot(importTestSnapshot(repoA, 77))
		if err != nil {
			t.Fatal(err)
		}
		snapB, err := BuildImportSnapshot(importTestSnapshot(repoB, 77))
		if err != nil {
			t.Fatal(err)
		}

		resA, err := PublishImport(root, snapA, ImportOptions{Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		// Canonical ID is occupied by repoA; repoB deterministically falls back to alternative ID.
		resB, err := PublishImport(root, snapB, ImportOptions{Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if resB.Existing || resB.TaskID == resA.TaskID {
			t.Fatalf("expected distinct fallback task ID: A=%+v B=%+v", resA, resB)
		}

		// Now remove repoB's source attachment and create a third repo whose canonical
		// and alternative IDs are both occupied by manually placing directories.
		repoC := Repository{Host: "git.internal.example", Owner: "dualface", Name: "kander", URL: "https://git.internal.example/dualface/kander"}
		snapC, err := BuildImportSnapshot(importTestSnapshot(repoC, 77))
		if err != nil {
			t.Fatal(err)
		}
		// Import once to learn repoC's deterministic alternative ID, then turn it into an unrelated card.
		resC, err := PublishImport(root, snapC, ImportOptions{Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, "backlog", resC.TaskID, "source", "github-issue.json")); err != nil {
			t.Fatal(err)
		}

		// Both canonical (taken by resA) and alternative (taken by resC) are occupied:
		// kernel refuses with DecisionRefuse and board returns board.task_already_exists.
		_, err = PublishImport(root, snapC, ImportOptions{Language: "en"})
		var boardErr *board.Error
		if !errors.As(err, &boardErr) || boardErr.Code != "board.task_already_exists" {
			t.Fatalf("both-occupied err = %v, want board.task_already_exists", err)
		}
		entries, err := os.ReadDir(filepath.Join(root, "backlog"))
		if err != nil || len(entries) != 3 {
			t.Fatalf("refused import changed card count: %d (%v)", len(entries), err)
		}
	})

	t.Run("identity_mismatch_refused_with_zero_writes", func(t *testing.T) {
		root := importTestBoard(t)
		repo := importTestRepository()
		base, err := BuildImportSnapshot(importTestSnapshot(repo, 99))
		if err != nil {
			t.Fatal(err)
		}

		for _, tc := range []struct {
			name   string
			mutate func(*ImportSnapshot)
		}{
			{"tampered_source_key", func(s *ImportSnapshot) { s.SourceKey = "github://github.com/dualface/kander/issues/100" }},
			{"tampered_source_url", func(s *ImportSnapshot) { s.SourceURL = "https://evil.example.com/dualface/kander/issues/99" }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				bad := base
				tc.mutate(&bad)
				_, err := PublishImport(root, bad, ImportOptions{Language: "en"})
				var issueErr *Error
				if !errors.As(err, &issueErr) || issueErr.Kind != ErrorImportConflict {
					t.Fatalf("expected ErrorImportConflict, got %v", err)
				}
				entries, readErr := os.ReadDir(filepath.Join(root, "backlog"))
				if readErr != nil || len(entries) != 0 {
					t.Fatalf("mismatched import published cards: %d (%v)", len(entries), readErr)
				}
			})
		}

		// Provider reply mismatch check via validateImportIdentity.
		otherRepo := base
		otherRepo.Repository.Owner = "attacker"
		if err := validateImportIdentity(otherRepo, repo, 99); err == nil {
			t.Fatal("validateImportIdentity accepted wrong repository")
		}
		if err := validateImportIdentity(base, repo, 100); err == nil {
			t.Fatal("validateImportIdentity accepted wrong issue number")
		}
	})
}

func TestIssueImportKernelNegativeControls(t *testing.T) {
	initSt := issueimport.Initial(issueImportParams)

	// Every flag of ValidateIdentity is required.
	for _, ev := range []issueimport.ValidateIdentity{
		{RepoValid: false, NumberPositive: true, KeyMatches: true, UrlMatches: true, ReplyMatches: true},
		{RepoValid: true, NumberPositive: false, KeyMatches: true, UrlMatches: true, ReplyMatches: true},
		{RepoValid: true, NumberPositive: true, KeyMatches: false, UrlMatches: true, ReplyMatches: true},
		{RepoValid: true, NumberPositive: true, KeyMatches: true, UrlMatches: false, ReplyMatches: true},
		{RepoValid: true, NumberPositive: true, KeyMatches: true, UrlMatches: true, ReplyMatches: false},
	} {
		if _, ok := issueimport.Step(initSt, ev, issueImportParams); ok {
			t.Fatalf("invalid identity %+v was accepted", ev)
		}
	}

	// FastPathReuse refuses when absent from the known-schema index.
	if _, ok := issueimport.Step(initSt, issueimport.FastPathReuse{InKnownSchemaIndex: false}, issueImportParams); ok {
		t.Fatal("fastPathReuse accepted missing index entry")
	}

	// Corrupt attachment latches ScanError even if a matching card appears later, and Decide refuses.
	stErr, ok := issueimport.Step(initSt, issueimport.InspectCard{Kind: issueimport.CardKindCorruptOrReadError}, issueImportParams)
	if !ok || stErr.ScanState != issueimport.ScanStateScanError {
		t.Fatalf("corrupt inspect = (%+v, %v)", stErr, ok)
	}
	stErr2, ok := issueimport.Step(stErr, issueimport.InspectCard{Kind: issueimport.CardKindValidSameKeyKnownSchema}, issueImportParams)
	if !ok || stErr2.ScanState != issueimport.ScanStateScanError {
		t.Fatalf("scanError did not latch: %+v %v", stErr2, ok)
	}
	decErr, ok := issueimport.Step(stErr2, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
	if !ok || !issueimport.ShouldRefuse(decErr, issueImportParams) || decErr.AnchorCount != 0 {
		t.Fatalf("corrupt decide = (%+v, %v)", decErr, ok)
	}

	// Unknown-schema match latches MatchedExisting and always reuses without creating.
	stUnk, ok := issueimport.Step(initSt, issueimport.InspectCard{Kind: issueimport.CardKindValidSameKeyUnknownSchema}, issueImportParams)
	if !ok || stUnk.ScanState != issueimport.ScanStateMatchedExisting || stUnk.AnchorCount != 1 {
		t.Fatalf("unknown schema inspect = (%+v, %v)", stUnk, ok)
	}
	decUnk, ok := issueimport.Step(stUnk, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
	if !ok || !issueimport.ShouldReuse(decUnk, issueImportParams) || issueimport.ShouldCreate(decUnk, issueImportParams) || decUnk.AnchorCount != 1 {
		t.Fatalf("unknown schema decide = (%+v, %v)", decUnk, ok)
	}

	// After one anchor is created, a second attempt never creates a second anchor.
	created, ok := issueimport.Step(initSt, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
	if !ok || created.AnchorCount != 1 || !issueimport.ShouldCreate(created, issueImportParams) {
		t.Fatalf("first create = (%+v, %v)", created, ok)
	}
	nextAttempt, ok := issueimport.Step(created, issueimport.BeginAttempt{}, issueImportParams)
	if !ok || nextAttempt.AnchorCount != 1 || nextAttempt.ScanState != issueimport.ScanStateSearching {
		t.Fatalf("second beginAttempt = (%+v, %v)", nextAttempt, ok)
	}
	secondDec, ok := issueimport.Step(nextAttempt, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
	if !ok || !issueimport.ShouldRefuse(secondDec, issueImportParams) || secondDec.AnchorCount != 1 {
		t.Fatalf("second create not blocked: (%+v, %v)", secondDec, ok)
	}

	// Invalid identity always refuses regardless of scan state.
	for _, base := range []issueimport.State{initSt, stUnk, stErr} {
		dec, ok := issueimport.Step(base, issueimport.Decide{IdentityValid: false, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
		if !ok || !issueimport.ShouldRefuse(dec, issueImportParams) || dec.AnchorCount != base.AnchorCount {
			t.Fatalf("invalid identity decide on %+v = (%+v, %v)", base, dec, ok)
		}
	}
}
