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

// P2: After a joint publication is published, rerunning with different or
// missing delivery_stats finds the completed publication via
// completedReviewPublication without creating a new publication.
func TestCompletedReviewPublicationFindsPublishedAcrossDeliveryStatsChanges(t *testing.T) {
	base := strings.Repeat("a", 40)
	target := strings.Repeat("b", 40)
	firstRaw := json.RawMessage(`{"plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":5,"markdown_files":1,"generated_files":0,"counted_files":4,"added_lines":10,"deleted_lines":2}}]}`)
	secondRaw := json.RawMessage(`{"plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":9,"markdown_files":0,"generated_files":0,"counted_files":9,"added_lines":99,"deleted_lines":11}}]}`)
	missingRaw := json.RawMessage(`{"plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `"}]}`)

	const pubID = "pub-dstats-1"
	postCount := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		if r.Method == http.MethodPost {
			postCount++
			http.Error(w, "unexpected POST", http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
		case "/api/v1/projects/proj/publications/" + pubID:
			_ = json.NewEncoder(w).Encode(api.Publication{
				PublicationPrepare: api.PublicationPrepare{
					ID:        pubID,
					Operation: "review-plan",
					Payload:   firstRaw,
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

	replayKey := "20261208-task-a"
	if _, err := s.publicationHistory("review-plan", replayKey, firstRaw, pubID); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		raw  json.RawMessage
	}{
		{"different delivery_stats", secondRaw},
		{"missing delivery_stats", missingRaw},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proof, pub, err := s.completedReviewPublication(t.Context(), "review-plan", replayKey, tc.raw, "")
			if err != nil {
				t.Fatal(err)
			}
			if proof == nil || proof.PublicationID != pubID {
				t.Fatalf("proof = %+v, want publication %s", proof, pubID)
			}
			if pub.ID != pubID || !bytes.Equal(pub.Payload, firstRaw) {
				t.Fatalf("pub = %+v, want original payload", pub)
			}
		})
	}
	if postCount != 0 {
		t.Fatalf("expected no new publication POSTs, got %d", postCount)
	}
}
