package worker

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
)

// A real handler waits beyond a short injected client deadline for P while
// Q keeps renewing on the same server and fake service clock for ten minutes.
func TestBlockedProjectDoesNotDelayOtherProjectRenewals(t *testing.T) {
	var blocked atomic.Bool
	var projectP atomic.Value
	projectP.Store("")
	h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := isRenewal(r); ok && blocked.Load() && strings.Contains(r.URL.Path, "/projects/"+projectP.Load().(string)+"/") {
				<-r.Context().Done()
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	p, c := h.claimed("blocked-p")
	projectP.Store(p.ID())
	cl, err := client.New(h.http.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	q, err := cl.Register(t.Context(), "other", "")
	if err != nil {
		t.Fatal(err)
	}
	project := cl.Project(q.ID)
	var healthy []remote.Credential
	for i := range 2 {
		task, err := project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: fmt.Sprintf("healthy-%d", i), Title: "Healthy project", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\nSELF_REVIEW: PASS\n", 1)
		task, err = project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
			t.Fatal(err)
		}
		grant, err := project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: fmt.Sprintf("healthy-%d", i), Owner: "codex"})
		if err != nil {
			t.Fatal(err)
		}
		credential := remote.Credential{ServerURL: h.http.URL, ClientID: "host-a", ProjectID: q.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewedAt: grant.Claim.RenewedAt, RenewInterval: grant.RenewInterval, TTL: grant.TTL}
		credential.RenewedAt = credential.RenewedAt.Add(5 * time.Second)
		if err := remote.WriteCredential(h.home, credential); err != nil {
			t.Fatal(err)
		}
		healthy = append(healthy, credential)
	}
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	// Keep the production renewal interval and TTL. Only the HTTP wait is short.
	client.SetDefaultTransport(deadlineTransport{project: p.ID()})
	t.Cleanup(func() { client.SetDefaultTransport(nil) })
	clear(h.loop.clients)
	// Offset P so some rounds contain only its timeouts and enter a short
	// outage; Q's later response must immediately remove that gate.
	blocked.Store(true)
	// Include the instant ten minutes after the first start WARN, when a
	// new start becomes eligible but its paired recovery is outside the window.
	for range 615 {
		h.advance(time.Second)
		h.pass(t.Context())
		for _, got := range mustCredentials(t, h.home) {
			for _, want := range healthy {
				if keyOf(got) == keyOf(want) && h.now().Sub(got.RenewedAt) > 15*time.Second+time.Second {
					t.Fatal("healthy project missed renewal interval")
				}
			}
			if h.now().Sub(got.RenewedAt) > api.DefaultTTL && got.ProjectID == q.ID {
				t.Fatal("healthy lease lapsed")
			}
		}
		assertLeasesKept(t, h)
	}
	if n := len(logs.find(slog.LevelWarn, "renewal server unreachable; renewals back off")) + len(logs.find(slog.LevelWarn, "renewal server still unreachable")) + len(logs.find(slog.LevelInfo, "renewal server answers again")); n > 3 {
		t.Fatalf("flapping project flooded server log: %d", n)
	}
	// The new start at the ten-minute boundary reports muted episodes.
	starts := logs.find(slog.LevelWarn, "renewal server unreachable; renewals back off")
	v, ok := attr(starts[len(starts)-1], "muted_episodes")
	if !ok || v.Int64() == 0 {
		t.Fatalf("muted episodes not reported: starts=%d state=%+v logs=%v", len(starts), h.loop.serverLogs[c.ServerURL], logs.find(slog.LevelInfo, "renewal server answers again"))
	}
	blocked.Store(false)
	h.advance(15 * time.Second)
	h.pass(t.Context())
	assertLeasesKept(t, h)
}

type deadlineTransport struct{ project string }

func (d deadlineTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, ok := isRenewal(r); !ok || !strings.Contains(r.URL.Path, "/projects/"+d.project+"/") {
		return http.DefaultTransport.RoundTrip(r)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Millisecond)
	response, err := http.DefaultTransport.RoundTrip(r.Clone(ctx))
	if err != nil {
		cancel()
		return response, err
	}
	response.Body = &cancelResponseBody{ReadCloser: response.Body, cancel: cancel}
	return response, nil
}

type cancelResponseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelResponseBody) Close() error { defer b.cancel(); return b.ReadCloser.Close() }
