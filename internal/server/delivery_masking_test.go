package server_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

const testServiceGroup = "00000000-service-group"

func serviceGroupDir(t *testing.T, f *fixture, projectID string) string {
	t.Helper()
	boardRoot, err := f.srv.BoardRoot(projectID)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(boardRoot, ".kander", "groups", testServiceGroup)
}

func publishEvidence(t *testing.T, p *client.Project, grant api.ClaimGrant, commit, purpose, key string) api.DeliveryEvidence {
	t.Helper()
	card, err := p.Show(t.Context(), grant.Task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	value := api.DeliveryEvidence{
		Purpose:      purpose,
		TaskID:       card.TaskID,
		ExecutionID:  grant.Claim.ExecutionID,
		Generation:   grant.Claim.Generation,
		CardRevision: card.Revision,
		Commit:       commit,
		Ref:          api.DeliveryRef(p.ID(), card.TaskID, grant.Claim.Generation, commit),
		Remote:       "git@example.invalid:demo.git",
		ObservedAt:   time.Now().UTC(),
	}
	out, err := p.PublishDelivery(t.Context(), key, value, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func closeNoDeliveryPlan(t *testing.T, p *client.Project, grant api.ClaimGrant, sameSHABase string) {
	t.Helper()
	ctx := t.Context()
	own := &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	cwd := t.TempDir()
	base, target := "N/A", "N/A"
	if sameSHABase != "" {
		base, target = sameSHABase, sameSHABase
	}
	plan := map[string]any{
		"schema": 1, "sealed": true, "plan_id": "plan-" + grant.Task.TaskID,
		"author": "claude", "basis": "no-delivery test", "cwd": cwd, "report_language": "en",
		"task_ids": []string{grant.Task.TaskID},
		"batches": []map[string]any{{
			"batch_id": "batch-" + grant.Task.TaskID, "task_ids": []string{grant.Task.TaskID},
			"base": base, "target_commit": target,
			"requirements": map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"},
		}},
	}
	if _, err := p.ReviewPlan(ctx, "", plan, own); err != nil {
		t.Fatal(err)
	}
	raw, err := p.ReviewAggregate(ctx, "", "batch-"+grant.Task.TaskID, own)
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	request := board.ReviewCloseRequest{
		BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "claude",
		Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{},
		Opinions: []board.ReviewOpinion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, request)
	if err != nil {
		t.Fatal(err)
	}
	evidence := board.ReviewGitEvidence{
		CWD: cwd, Head: target, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
	}
	if sameSHABase != "" {
		evidence.NoDelivery = true
		evidence.ObservedHead = strings.Repeat("f", 40)
	} else {
		evidence.NotApplicable = "test"
	}
	if _, err := p.ReviewClose(ctx, "", map[string]any{"request": request, "evidence": evidence}, own); err != nil {
		t.Fatal(err)
	}
}

func prepareCompletableCard(t *testing.T, p *client.Project, grant api.ClaimGrant) {
	t.Helper()
	ctx := t.Context()
	own := &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	card, err := p.Show(ctx, grant.Task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(card.Text, "- [ ]", "- [x]")
	if _, err := p.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, own); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RecordResiduals(ctx, "", card.TaskID, api.ResidualRecord{None: true}, own); err != nil {
		t.Fatal(err)
	}
}

func takeoverTask(t *testing.T, f *fixture, p *client.Project, taskID string, expectedGen uint64, execID string) api.ClaimGrant {
	t.Helper()
	f.clock.advance(91 * time.Second)
	grant, err := p.Takeover(t.Context(), "", taskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-b", ExecutionID: execID,
		Owner: "codex", Decision: "explicit takeover", ExpectedGeneration: expectedGen,
	})
	if err != nil {
		t.Fatal(err)
	}
	return grant
}

func TestPublishDeliveryMaintainsMonotonicDeliveredIndex(t *testing.T) {
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	card := todoTask(t, a, "monotonic-index")
	g1, err := claim(t, a, card.TaskID, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	commitA := strings.Repeat("a", 40)
	commitB := strings.Repeat("b", 40)
	deliveredFile := filepath.Join(serviceGroupDir(t, f, a.ID()), "delivered", card.TaskID+".json")

	// Publishing a baseline must not create delivered/<task>.json while still updating latest.json.
	publishEvidence(t, a, g1, commitA, "baseline", "g1-base")
	if _, err := os.Stat(deliveredFile); !os.IsNotExist(err) {
		t.Fatalf("baseline publish created delivered index: %v", err)
	}
	shown, err := a.Show(t.Context(), card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if shown.Delivery == nil || shown.Delivery.Purpose != "baseline" || shown.Delivery.Commit != commitA {
		t.Fatalf("task delivery after baseline: %+v", shown.Delivery)
	}

	// Publishing a real delivery creates delivered/<task>.json.
	publishEvidence(t, a, g1, commitA, "delivery", "g1-deliv")
	deliveredBytes, err := os.ReadFile(deliveredFile)
	if err != nil {
		t.Fatalf("real delivery did not write delivered index: %v", err)
	}

	// Later baselines on different and same SHAs update latest.json without touching delivered/<task>.json.
	g2 := takeoverTask(t, f, b, card.TaskID, g1.Claim.Generation, "exec-g2")
	publishEvidence(t, b, g2, commitB, "baseline", "g2-base-diff")
	publishEvidence(t, b, g2, commitA, "baseline", "g2-base-same")

	afterBytes, err := os.ReadFile(deliveredFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterBytes, deliveredBytes) {
		t.Fatalf("baseline publish modified delivered index:\nbefore:\n%s\nafter:\n%s", deliveredBytes, afterBytes)
	}
	shown, err = b.Show(t.Context(), card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if shown.Delivery == nil || shown.Delivery.Purpose != "baseline" || shown.Delivery.Commit != commitA || shown.Delivery.Generation != g2.Claim.Generation {
		t.Fatalf("latest delivery should still point at gen 2 baseline: %+v", shown.Delivery)
	}
}

func TestBaselineAfterPriorDeliveryBlocksNoDeliveryCompletion(t *testing.T) {
	commitA := strings.Repeat("a", 40)
	commitB := strings.Repeat("b", 40)

	cases := []struct {
		name         string
		firstPurpose string
		secondCommit string
		sameSHABase  string
	}{
		{name: "diff_sha_baseline_na_plan", firstPurpose: "delivery", secondCommit: commitB},
		{name: "diff_sha_baseline_same_sha_plan", firstPurpose: "delivery", secondCommit: commitB, sameSHABase: commitB},
		{name: "same_sha_baseline_na_plan", firstPurpose: "delivery", secondCommit: commitA},
		{name: "same_sha_baseline_same_sha_plan", firstPurpose: "delivery", secondCommit: commitA, sameSHABase: commitA},
		{name: "legacy_empty_purpose_same_sha_baseline", firstPurpose: "", secondCommit: commitA, sameSHABase: commitA},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			a, b := f.project("host-a"), f.project("host-b")
			card := todoTask(t, a, strings.ReplaceAll(tc.name, "_", "-"))
			g1, err := claim(t, a, card.TaskID, "host-a")
			if err != nil {
				t.Fatal(err)
			}
			publishEvidence(t, a, g1, commitA, tc.firstPurpose, "g1-delivery")

			g2 := takeoverTask(t, f, b, card.TaskID, g1.Claim.Generation, "exec-g2")
			publishEvidence(t, b, g2, tc.secondCommit, "baseline", "g2-baseline")
			if tc.secondCommit == commitA {
				count, err := f.srv.DeliveryHistory(a.ID(), card.TaskID)
				if err != nil || count != 1 {
					t.Fatalf("same-SHA baseline should archive prior delivery in history: count=%d err=%v", count, err)
				}
			}
			prepareCompletableCard(t, b, g2)
			closeNoDeliveryPlan(t, b, g2, tc.sameSHABase)

			ctx := t.Context()
			if view, err := b.TaskIntegration(ctx, card.TaskID); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("taskIntegration should refuse not-applicable: view=%+v err=%v", view, err)
			}
			p2 := &client.Claim{Token: g2.Token, Generation: g2.Claim.Generation}
			if _, err := b.Move(ctx, "done-without-receipt", card.TaskID, api.Move{State: "done", Result: "completed"}, p2); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("move done without receipt should be refused with not_found, got %v", err)
			}
			shown, err := b.Show(ctx, card.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if shown.State != "working" {
				t.Fatalf("card should stay working, got %q", shown.State)
			}
			if shown.Delivery == nil || shown.Delivery.Purpose != "baseline" || shown.Delivery.Commit != tc.secondCommit {
				t.Fatalf("latest delivery should remain gen 2 baseline: %+v", shown.Delivery)
			}
		})
	}
}

func TestLegacyDiskWithoutDeliveredIndexBlocksNoDeliveryCompletion(t *testing.T) {
	commitA := strings.Repeat("a", 40)
	commitB := strings.Repeat("b", 40)

	cases := []struct {
		name               string
		firstPurpose       string
		secondCommit       string
		sameSHABase        string
		isolateLatestOnly  bool
		explicitEmptyField bool
	}{
		{name: "prior_delivery_in_deliveries_dir", firstPurpose: "delivery", secondCommit: commitB, sameSHABase: commitB},
		{name: "prior_delivery_in_history_dir", firstPurpose: "delivery", secondCommit: commitA},
		{name: "prior_empty_purpose_in_latest_only", firstPurpose: "", isolateLatestOnly: true},
		{name: "prior_explicit_empty_string_in_latest_only", firstPurpose: "", isolateLatestOnly: true, explicitEmptyField: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			a, b := f.project("host-a"), f.project("host-b")
			card := todoTask(t, a, strings.ReplaceAll(tc.name, "_", "-"))
			g1, err := claim(t, a, card.TaskID, "host-a")
			if err != nil {
				t.Fatal(err)
			}
			publishEvidence(t, a, g1, commitA, tc.firstPurpose, "g1-delivery")

			activeProject, activeGrant := a, g1
			if tc.secondCommit != "" {
				g2 := takeoverTask(t, f, b, card.TaskID, g1.Claim.Generation, "exec-g2")
				publishEvidence(t, b, g2, tc.secondCommit, "baseline", "g2-baseline")
				activeProject, activeGrant = b, g2
			}
			prepareCompletableCard(t, activeProject, activeGrant)
			closeNoDeliveryPlan(t, activeProject, activeGrant, tc.sameSHABase)

			groupDir := serviceGroupDir(t, f, a.ID())
			// Simulate a pre-upgrade server disk by removing delivered/<task>.json.
			deliveredFile := filepath.Join(groupDir, "delivered", card.TaskID+".json")
			if err := os.Remove(deliveredFile); err != nil {
				t.Fatal(err)
			}
			if tc.isolateLatestOnly {
				// Remove the per-commit copy so latest.json is the sole real-delivery source on disk.
				if err := os.Remove(filepath.Join(groupDir, "deliveries", card.TaskID, commitA+".json")); err != nil {
					t.Fatal(err)
				}
				if tc.explicitEmptyField {
					latestPath := filepath.Join(groupDir, "deliveries", card.TaskID, "latest.json")
					raw, err := os.ReadFile(latestPath)
					if err != nil {
						t.Fatal(err)
					}
					var obj map[string]any
					if err := json.Unmarshal(raw, &obj); err != nil {
						t.Fatal(err)
					}
					obj["purpose"] = ""
					updated, err := json.MarshalIndent(obj, "", "  ")
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(latestPath, append(updated, '\n'), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				entries, err := os.ReadDir(filepath.Join(groupDir, "deliveries", card.TaskID))
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 1 || entries[0].Name() != "latest.json" {
					t.Fatalf("expected latest.json as sole file in deliveries/%s, got %d entries", card.TaskID, len(entries))
				}
				if _, err := os.Stat(filepath.Join(groupDir, "delivery-history", card.TaskID)); !os.IsNotExist(err) {
					t.Fatalf("expected no delivery-history for latest-only isolation, got %v", err)
				}
			}

			ctx := t.Context()
			if view, err := activeProject.TaskIntegration(ctx, card.TaskID); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("legacy disk taskIntegration: view=%+v err=%v", view, err)
			}
			proof := &client.Claim{Token: activeGrant.Token, Generation: activeGrant.Claim.Generation}
			if _, err := activeProject.Move(ctx, "legacy-done", card.TaskID, api.Move{State: "done", Result: "completed"}, proof); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("legacy disk move done should require receipt, got %v", err)
			}
		})
	}
}

func TestHasPublishedDeliveryFailsClosedOnInvalidOrDamagedRecords(t *testing.T) {
	commitA := strings.Repeat("a", 40)
	commitB := strings.Repeat("b", 40)

	validBaseline := func(projectID, taskID, commit string, gen uint64) api.DeliveryEvidence {
		return api.DeliveryEvidence{
			Purpose:      "baseline",
			TaskID:       taskID,
			ExecutionID:  "exec-host-a",
			Generation:   gen,
			CardRevision: 1,
			Commit:       commit,
			Ref:          api.DeliveryRef(projectID, taskID, gen, commit),
			Remote:       "git@example.invalid:demo.git",
			ObservedAt:   time.Now().UTC(),
		}
	}
	writeRaw := func(t *testing.T, path string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	marshalJSON := func(t *testing.T, v api.DeliveryEvidence) []byte {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	marshalNullPurpose := func(t *testing.T, v api.DeliveryEvidence) []byte {
		t.Helper()
		raw := marshalJSON(t, v)
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			t.Fatal(err)
		}
		obj["purpose"] = nil
		out, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// injectRawFields inserts raw JSON key/value fragments at the start of the
	// serialized object (used to construct duplicate-key JSON payloads).
	injectRawFields := func(t *testing.T, v api.DeliveryEvidence, prefix string) []byte {
		t.Helper()
		v.Purpose = ""
		raw := marshalJSON(t, v)
		if len(raw) < 2 || raw[0] != '{' {
			t.Fatalf("unexpected JSON object: %s", raw)
		}
		return append([]byte("{"+prefix+","), raw[1:]...)
	}

	cases := []struct {
		name     string
		wantCode string
		corrupt  func(t *testing.T, groupDir, projectID, taskID string)
	}{
		{
			name: "delivered_corrupt_json",
			corrupt: func(t *testing.T, groupDir, _, taskID string) {
				writeRaw(t, filepath.Join(groupDir, "delivered", taskID+".json"), []byte("{broken"))
			},
		},
		{
			name:     "delivered_baseline_purpose",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				writeRaw(t, filepath.Join(groupDir, "delivered", taskID+".json"), marshalJSON(t, validBaseline(projectID, taskID, commitA, 1)))
			},
		},
		{
			name:     "delivered_unknown_purpose",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				v.Purpose = "unexpected"
				writeRaw(t, filepath.Join(groupDir, "delivered", taskID+".json"), marshalJSON(t, v))
			},
		},
		{
			name:     "delivered_null_purpose",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				writeRaw(t, filepath.Join(groupDir, "delivered", taskID+".json"), marshalNullPurpose(t, v))
			},
		},
		{
			name:     "delivered_zero_generation",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 0)
				v.Purpose = "delivery"
				writeRaw(t, filepath.Join(groupDir, "delivered", taskID+".json"), marshalJSON(t, v))
			},
		},
		{
			name:     "delivered_wrong_remote",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				v.Purpose = "delivery"
				v.Remote = "git@example.invalid:other.git"
				writeRaw(t, filepath.Join(groupDir, "delivered", taskID+".json"), marshalJSON(t, v))
			},
		},
		{
			name:     "delivered_wrong_ref",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				v.Purpose = "delivery"
				v.Ref = api.DeliveryRef(projectID, taskID, 1, commitB)
				writeRaw(t, filepath.Join(groupDir, "delivered", taskID+".json"), marshalJSON(t, v))
			},
		},
		{
			name:     "delivered_wrong_task",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				v.Purpose = "delivery"
				v.TaskID = "20261206-other-task"
				writeRaw(t, filepath.Join(groupDir, "delivered", taskID+".json"), marshalJSON(t, v))
			},
		},
		{
			name:     "delivered_invalid_sha",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, "not-a-sha", 1)
				v.Purpose = "delivery"
				writeRaw(t, filepath.Join(groupDir, "delivered", taskID+".json"), marshalJSON(t, v))
			},
		},
		{
			name:     "latest_unknown_purpose",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				v.Purpose = "mystery"
				writeRaw(t, filepath.Join(groupDir, "deliveries", taskID, "latest.json"), marshalJSON(t, v))
			},
		},
		{
			name:     "latest_null_purpose",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				writeRaw(t, filepath.Join(groupDir, "deliveries", taskID, "latest.json"), marshalNullPurpose(t, v))
			},
		},
		{
			name:     "latest_duplicate_null_then_baseline",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				raw := injectRawFields(t, v, `"purpose":null,"purpose":"baseline"`)
				writeRaw(t, filepath.Join(groupDir, "deliveries", taskID, "latest.json"), raw)
			},
		},
		{
			name:     "latest_duplicate_baseline_then_null",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				raw := injectRawFields(t, v, `"purpose":"baseline","purpose":null`)
				writeRaw(t, filepath.Join(groupDir, "deliveries", taskID, "latest.json"), raw)
			},
		},
		{
			name:     "latest_duplicate_delivery_then_baseline",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				raw := injectRawFields(t, v, `"purpose":"delivery","purpose":"baseline"`)
				writeRaw(t, filepath.Join(groupDir, "deliveries", taskID, "latest.json"), raw)
			},
		},
		{
			name:     "latest_dup_case_null_baseline",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitA, 1)
				raw := injectRawFields(t, v, `"Purpose":null,"purpose":"baseline"`)
				writeRaw(t, filepath.Join(groupDir, "deliveries", taskID, "latest.json"), raw)
			},
		},
		{
			name: "deliveries_corrupt_json",
			corrupt: func(t *testing.T, groupDir, _, taskID string) {
				writeRaw(t, filepath.Join(groupDir, "deliveries", taskID, commitB+".json"), []byte("{corrupt"))
			},
		},
		{
			name:     "deliveries_unknown_purpose",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitB, 1)
				v.Purpose = "mystery"
				writeRaw(t, filepath.Join(groupDir, "deliveries", taskID, commitB+".json"), marshalJSON(t, v))
			},
		},
		{
			name:     "deliveries_null_purpose",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitB, 1)
				writeRaw(t, filepath.Join(groupDir, "deliveries", taskID, commitB+".json"), marshalNullPurpose(t, v))
			},
		},
		{
			name:     "deliveries_non_regular_json_dir",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, _, taskID string) {
				if err := os.MkdirAll(filepath.Join(groupDir, "deliveries", taskID, "dir-entry.json"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "history_corrupt_json",
			corrupt: func(t *testing.T, groupDir, _, taskID string) {
				writeRaw(t, filepath.Join(groupDir, "delivery-history", taskID, "bad.json"), []byte("not-json"))
			},
		},
		{
			name:     "history_unknown_purpose",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitB, 1)
				v.Purpose = "mystery"
				writeRaw(t, filepath.Join(groupDir, "delivery-history", taskID, "unknown.json"), marshalJSON(t, v))
			},
		},
		{
			name:     "history_null_purpose",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				v := validBaseline(projectID, taskID, commitB, 1)
				writeRaw(t, filepath.Join(groupDir, "delivery-history", taskID, "null-purpose.json"), marshalNullPurpose(t, v))
			},
		},
		{
			name:     "history_non_regular_json_dir",
			wantCode: api.CodeEvidenceIncomplete,
			corrupt: func(t *testing.T, groupDir, _, taskID string) {
				if err := os.MkdirAll(filepath.Join(groupDir, "delivery-history", taskID, "nested.json"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "deliveries_symlink_json",
			corrupt: func(t *testing.T, groupDir, _, taskID string) {
				target := filepath.Join(t.TempDir(), "outside.json")
				writeRaw(t, target, []byte("{}"))
				link := filepath.Join(groupDir, "deliveries", taskID, "link.json")
				if err := os.Symlink(target, link); err != nil {
					t.Skipf("symlinks unavailable on this host: %v", err)
				}
			},
		},
		{
			name: "delivered_unreadable_file",
			corrupt: func(t *testing.T, groupDir, projectID, taskID string) {
				if runtime.GOOS == "windows" || os.Geteuid() == 0 {
					t.Skip("chmod 000 readability check requires non-root POSIX")
				}
				v := validBaseline(projectID, taskID, commitA, 1)
				v.Purpose = "delivery"
				path := filepath.Join(groupDir, "delivered", taskID+".json")
				writeRaw(t, path, marshalJSON(t, v))
				if err := os.Chmod(path, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			a := f.project("host-a")
			card := todoTask(t, a, strings.ReplaceAll(tc.name, "_", "-"))
			g1, err := claim(t, a, card.TaskID, "host-a")
			if err != nil {
				t.Fatal(err)
			}
			// Seed a legitimate baseline so fallback scans execute when delivered/<task>.json is absent.
			publishEvidence(t, a, g1, commitA, "baseline", "g1-base")
			prepareCompletableCard(t, a, g1)
			closeNoDeliveryPlan(t, a, g1, commitA)

			groupDir := serviceGroupDir(t, f, a.ID())
			tc.corrupt(t, groupDir, a.ID(), card.TaskID)

			ctx := t.Context()
			if view, err := a.TaskIntegration(ctx, card.TaskID); err == nil || view.Phase == "not-applicable" {
				t.Fatalf("taskIntegration must not return not-applicable on damaged evidence: view=%+v err=%v", view, err)
			}
			if _, err := f.srv.CompletionEvidence(a.ID(), card.TaskID, g1.Claim.Generation); err == nil {
				t.Fatal("completionIntegration must fail closed on damaged evidence")
			} else if tc.wantCode != "" && !api.IsCode(err, tc.wantCode) {
				t.Fatalf("completionIntegration error = %v, want code %s", err, tc.wantCode)
			}
			proof := &client.Claim{Token: g1.Token, Generation: g1.Claim.Generation}
			if _, err := a.Move(ctx, "damaged-done", card.TaskID, api.Move{State: "done", Result: "completed"}, proof); err == nil {
				t.Fatal("move done must refuse damaged delivery evidence")
			} else if tc.wantCode != "" && !api.IsCode(err, tc.wantCode) {
				t.Fatalf("move done error = %v, want code %s", err, tc.wantCode)
			}
		})
	}
}

func TestNoDeliveryAndBaselineOnlyStillCompleteWithoutReceipt(t *testing.T) {
	commitA := strings.Repeat("a", 40)
	commitB := strings.Repeat("b", 40)

	cases := []struct {
		name        string
		baselines   []string
		sameSHABase string
	}{
		{name: "no_delivery_na_plan"},
		{name: "no_delivery_same_sha_plan", sameSHABase: commitA},
		{name: "single_baseline_na_plan", baselines: []string{commitA}},
		{name: "single_baseline_same_sha_plan", baselines: []string{commitA}, sameSHABase: commitA},
		{name: "multiple_baselines_na_plan", baselines: []string{commitA, commitB, commitA}},
		{name: "multiple_baselines_same_sha_plan", baselines: []string{commitA, commitB, commitA}, sameSHABase: commitA},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			a, b := f.project("host-a"), f.project("host-b")
			card := todoTask(t, a, strings.ReplaceAll(tc.name, "_", "-"))
			activeProject := a
			activeGrant, err := claim(t, a, card.TaskID, "host-a")
			if err != nil {
				t.Fatal(err)
			}
			for i, sha := range tc.baselines {
				if i == 1 {
					activeGrant = takeoverTask(t, f, b, card.TaskID, activeGrant.Claim.Generation, "exec-g2")
					activeProject = b
				}
				publishEvidence(t, activeProject, activeGrant, sha, "baseline", "base-"+strings.Repeat("x", i+1))
			}

			ctx := t.Context()
			if len(tc.baselines) > 0 {
				wantCommit := tc.baselines[len(tc.baselines)-1]
				shown, err := activeProject.Show(ctx, card.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				if shown.Delivery == nil || shown.Delivery.Purpose != "baseline" || shown.Delivery.Commit != wantCommit {
					t.Fatalf("task.Delivery should point at latest baseline %s, got %+v", wantCommit, shown.Delivery)
				}
			}

			prepareCompletableCard(t, activeProject, activeGrant)
			closeNoDeliveryPlan(t, activeProject, activeGrant, tc.sameSHABase)

			view, err := activeProject.TaskIntegration(ctx, card.TaskID)
			if err != nil || view.Phase != "not-applicable" {
				t.Fatalf("taskIntegration should return not-applicable: view=%+v err=%v", view, err)
			}
			proof := &client.Claim{Token: activeGrant.Token, Generation: activeGrant.Claim.Generation}
			done, err := activeProject.Move(ctx, "complete-no-delivery", card.TaskID, api.Move{State: "done", Result: "completed"}, proof)
			if err != nil || done.State != "done" {
				t.Fatalf("move done should succeed without receipt: done=%+v err=%v", done, err)
			}
		})
	}
}
