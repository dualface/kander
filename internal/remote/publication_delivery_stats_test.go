package remote

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
)

// P1: verificationIdentity and replayIdentity ignore delivery_stats on
// review-plan and review-extend-plan, still distinguish other fields, and
// produce identical bytes to the pre-change implementation when absent.
func TestMaterialIdentityExcludesDeliveryStats(t *testing.T) {
	base := strings.Repeat("a", 40)
	target := strings.Repeat("b", 40)

	// Exact bytes produced by pre-change materialIdentity (sorted JSON keys, no delivery_stats).
	const wantPlanNoStats = `{"batches":[{"base":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","batch_id":"b1","target_commit":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}],"plan_id":"p1"}`
	const wantExtendNoStats = `{"batch":{"base":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","batch_id":"b2","target_commit":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},"expected_revision":1,"plan_id":"p1"}`

	planNoStats := json.RawMessage(wantPlanNoStats)
	planStats1 := json.RawMessage(`{"plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":5,"markdown_files":1,"generated_files":0,"counted_files":4,"added_lines":10,"deleted_lines":2}}]}`)
	planStats2 := json.RawMessage(`{"plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":99,"markdown_files":0,"generated_files":0,"counted_files":99,"added_lines":500,"deleted_lines":100}}]}`)
	planOther := json.RawMessage(`{"plan_id":"p2","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `"}]}`)

	for _, fn := range []struct {
		name string
		call func(string, json.RawMessage) (json.RawMessage, error)
	}{
		{"verificationIdentity", verificationIdentity},
		{"replayIdentity", replayIdentity},
	} {
		gotNo, err := fn.call("review-plan", planNoStats)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotNo) != wantPlanNoStats {
			t.Fatalf("%s(review-plan without stats) = %s, want %s", fn.name, gotNo, wantPlanNoStats)
		}
		got1, err := fn.call("review-plan", planStats1)
		if err != nil {
			t.Fatal(err)
		}
		got2, err := fn.call("review-plan", planStats2)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got1, gotNo) || !bytes.Equal(got2, gotNo) {
			t.Fatalf("%s(review-plan) differed on delivery_stats:\nno=%s\n1=%s\n2=%s", fn.name, gotNo, got1, got2)
		}
		gotOther, err := fn.call("review-plan", planOther)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(gotOther, gotNo) {
			t.Fatalf("%s(review-plan) failed to distinguish plan_id", fn.name)
		}
	}

	extNoStats := json.RawMessage(wantExtendNoStats)
	extStats1 := json.RawMessage(`{"plan_id":"p1","expected_revision":1,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":3,"markdown_files":0,"generated_files":0,"counted_files":3,"added_lines":20,"deleted_lines":5}}}`)
	extStats2 := json.RawMessage(`{"plan_id":"p1","expected_revision":1,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":7,"markdown_files":2,"generated_files":1,"counted_files":4,"added_lines":40,"deleted_lines":15}}}`)
	extOther := json.RawMessage(`{"plan_id":"p1","expected_revision":2,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `"}}`)

	for _, fn := range []struct {
		name string
		call func(string, json.RawMessage) (json.RawMessage, error)
	}{
		{"verificationIdentity", verificationIdentity},
		{"replayIdentity", replayIdentity},
	} {
		gotNo, err := fn.call("review-extend-plan", extNoStats)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotNo) != wantExtendNoStats {
			t.Fatalf("%s(review-extend-plan without stats) = %s, want %s", fn.name, gotNo, wantExtendNoStats)
		}
		got1, err := fn.call("review-extend-plan", extStats1)
		if err != nil {
			t.Fatal(err)
		}
		got2, err := fn.call("review-extend-plan", extStats2)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got1, gotNo) || !bytes.Equal(got2, gotNo) {
			t.Fatalf("%s(review-extend-plan) differed on delivery_stats:\nno=%s\n1=%s\n2=%s", fn.name, gotNo, got1, got2)
		}
		gotOther, err := fn.call("review-extend-plan", extOther)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(gotOther, gotNo) {
			t.Fatalf("%s(review-extend-plan) failed to distinguish expected_revision", fn.name)
		}
	}
}

// P2: Through ReviewAuthority (the actual decision entry point), rerunning
// review-plan or review-extend-plan with different or missing delivery_stats
// finds an already-published joint publication without issuing any POST or
// requiring re-confirmation, and freezePublicationMaterial keeps the first
// frozen payload (including when the first measurement failed and omitted
// delivery_stats).
func TestReviewAuthorityReusesPublishedAndFrozenMaterialAcrossDeliveryStats(t *testing.T) {
	base := strings.Repeat("a", 40)
	target := strings.Repeat("b", 40)
	tasks := []string{"20261208-task-a", "20261208-task-b"}

	planFirst := json.RawMessage(`{"cwd":"project:proj","plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":5,"markdown_files":1,"generated_files":0,"counted_files":4,"added_lines":10,"deleted_lines":2}}]}`)
	planSecond := json.RawMessage(`{"cwd":"project:proj","plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":9,"markdown_files":0,"generated_files":0,"counted_files":9,"added_lines":99,"deleted_lines":11}}]}`)
	planMissing := json.RawMessage(`{"cwd":"project:proj","plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `"}]}`)

	extFirst := json.RawMessage(`{"plan_id":"p1","expected_revision":1,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":3,"markdown_files":0,"generated_files":0,"counted_files":3,"added_lines":20,"deleted_lines":5}}}`)
	extSecond := json.RawMessage(`{"plan_id":"p1","expected_revision":1,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":8,"markdown_files":1,"generated_files":0,"counted_files":7,"added_lines":70,"deleted_lines":15}}}`)

	const planPubID = "pub-dstats-plan"
	const extPubID = "pub-dstats-ext"
	postCount := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		if r.Method == http.MethodPost {
			postCount++
			http.Error(w, "unexpected POST "+r.URL.Path, http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
		case "/api/v1/projects/proj/publications/" + planPubID:
			_ = json.NewEncoder(w).Encode(api.Publication{
				PublicationPrepare: api.PublicationPrepare{
					ID:        planPubID,
					Operation: "review-plan",
					Payload:   planFirst,
				},
				Status: "published",
			})
		case "/api/v1/projects/proj/publications/" + extPubID:
			_ = json.NewEncoder(w).Encode(api.Publication{
				PublicationPrepare: api.PublicationPrepare{
					ID:        extPubID,
					Operation: "review-extend-plan",
					Payload:   extFirst,
				},
				Status: "published",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	c, err := client.New(ts.URL, "c-test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Version(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := &Session{
		Home:      t.TempDir(),
		ServerURL: ts.URL,
		Info:      api.Project{ID: "proj"},
		Client:    c,
		Project:   c.Project("proj"),
	}

	// Record published joint publications for both operations (keyed by operation,
	// matching ReviewAuthority's replay key).
	if _, err := s.publicationHistory("review-plan", "review-plan", planFirst, planPubID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.publicationHistory("review-extend-plan", "review-extend-plan", extFirst, extPubID); err != nil {
		t.Fatal(err)
	}

	// Call ReviewAuthority (not the read-only helper) with different/missing stats.
	for _, tc := range []struct {
		name    string
		op      string
		payload json.RawMessage
		wantID  string
		wantRaw json.RawMessage
	}{
		{"review-plan different stats", "review-plan", planSecond, planPubID, planFirst},
		{"review-plan missing stats", "review-plan", planMissing, planPubID, planFirst},
		{"review-extend-plan different stats", "review-extend-plan", extSecond, extPubID, extFirst},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proof, err := s.ReviewAuthority(t.Context(), tc.op, tc.payload, tasks)
			if err != nil {
				t.Fatalf("ReviewAuthority(%s): %v", tc.name, err)
			}
			if proof == nil || proof.PublicationID != tc.wantID {
				t.Fatalf("proof = %+v, want publication %s", proof, tc.wantID)
			}
			if !bytes.Equal(proof.PublicationPayload, tc.wantRaw) {
				t.Fatalf("payload = %s, want original %s", proof.PublicationPayload, tc.wantRaw)
			}
		})
	}
	if postCount != 0 {
		t.Fatalf("ReviewAuthority issued %d POSTs when published publication existed", postCount)
	}

	// Pending publication material freeze: first frozen payload wins, both when
	// first run had delivery_stats and when first run failed measurement (no stats).
	members := []api.PublicationMember{
		{TaskID: tasks[0], Revision: 1, Generation: 1},
		{TaskID: tasks[1], Revision: 1, Generation: 1},
	}
	t.Run("freeze keeps first measured payload", func(t *testing.T) {
		fs := &Session{Home: t.TempDir(), ServerURL: ts.URL, Info: api.Project{ID: "proj"}}
		frozen1, err := fs.freezePublicationMaterial("review-plan", planFirst, members)
		if err != nil {
			t.Fatal(err)
		}
		frozen2, err := fs.freezePublicationMaterial("review-plan", planSecond, members)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(frozen1, planFirst) || !bytes.Equal(frozen2, planFirst) {
			t.Fatalf("frozen payloads = %s / %s, want %s", frozen1, frozen2, planFirst)
		}
	})
	t.Run("freeze keeps first unmeasured payload when measurement failed", func(t *testing.T) {
		fs := &Session{Home: t.TempDir(), ServerURL: ts.URL, Info: api.Project{ID: "proj"}}
		frozen1, err := fs.freezePublicationMaterial("review-plan", planMissing, members)
		if err != nil {
			t.Fatal(err)
		}
		frozen2, err := fs.freezePublicationMaterial("review-plan", planSecond, members)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(frozen1, planMissing) || !bytes.Equal(frozen2, planMissing) {
			t.Fatalf("frozen payloads = %s / %s, want %s", frozen1, frozen2, planMissing)
		}
	})
}
