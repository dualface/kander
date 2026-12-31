package worker

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/rulesource"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type stubGitHubTransport struct {
	base http.RoundTripper
}

func (s stubGitHubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.EqualFold(req.URL.Hostname(), "api.github.com") {
		return &http.Response{
			StatusCode: http.StatusNotModified,
			Header:     http.Header{"ETag": {`"e2e-etag"`}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	}
	return s.base.RoundTrip(req)
}

func TestRulesUpdateEndToEnd(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))

	prevTransport := http.DefaultTransport
	http.DefaultTransport = stubGitHubTransport{base: prevTransport}
	t.Cleanup(func() { http.DefaultTransport = prevTransport })

	const secretChangelog = "E2E_CHANGELOG_MUST_NOT_BE_SENT_TO_AGENT"
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", secretChangelog, map[string]string{
		"KANDER-CODE-RULES.md": "# E2E updated code rules\n",
	})

	dataDir := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	initSrv, err := server.Open(server.Options{
		DataDir: dataDir,
		Version: "2.0.8",
		Logger:  logger,
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, initSrv.Close())

	testassert.NoErr(t, os.MkdirAll(filepath.Join(dataDir, "rules-packages"), 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dataDir, "rules-packages", pkgName), archive, 0o600))
	testkit.WriteJSON(t, filepath.Join(dataDir, "rules-updates.json"), struct {
		Schema int                `json:"schema"`
		ETag   string             `json:"etag"`
		Assets []rulesource.Asset `json:"assets"`
	}{
		Schema: 1,
		ETag:   `"e2e-etag"`,
		Assets: []rulesource.Asset{{
			Name:         pkgName,
			RulesVersion: "2.0.8",
			Revision:     1,
			DownloadURL:  "https://github.com/dualface/kander/releases/download/v2.0.8/" + pkgName,
			Size:         int64(len(archive)),
			SHA256:       sum,
		}},
	})

	srv, err := server.Open(server.Options{
		DataDir:         dataDir,
		Version:         "2.0.8",
		Logger:          logger,
		RenewInterval:   100 * time.Millisecond,
		TTL:             time.Minute,
		RulesAutoUpdate: true,
	})
	testassert.NoErr(t, err)
	defer srv.Close()

	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()

	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	clientID, err := remote.ClientID(home)
	testassert.NoErr(t, err)

	c, err := client.New(hs.URL, clientID)
	testassert.NoErr(t, err)
	proj, err := c.Register(t.Context(), "demo", "https://example.invalid/demo.git")
	testassert.NoErr(t, err)

	testkit.WriteJSON(t, filepath.Join(home, remote.HostRecordName), remote.HostRecord{
		Schema: 1,
		Projects: []remote.ProjectRegistration{{
			ServerURL:    hs.URL,
			ProjectID:    proj.ID,
			Project:      proj.Name,
			Root:         t.TempDir(),
			RegisteredAt: time.Now().UTC(),
		}},
	})

	p := c.Project(proj.ID)
	created, err := p.NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type:     "feature",
		Slug:     "e2e-rules",
		Title:    "E2E rules task",
		Language: "zh-CN",
	})
	testassert.NoErr(t, err)
	taskID := created.TaskID
	specText := strings.ReplaceAll(created.Text, "<FILL_IN>", "filled")
	specText = strings.Replace(specText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	specText = strings.Replace(specText, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	created, err = p.PutDocument(t.Context(), client.NewKey(), taskID, api.Document{Path: "spec.md", Text: specText, ExpectedRevision: created.Revision}, nil)
	testassert.NoErr(t, err)
	_, err = p.Move(t.Context(), client.NewKey(), taskID, api.Move{State: "todo", ExpectedRevision: &created.Revision}, nil)
	testassert.NoErr(t, err)
	grant, err := p.Claim(t.Context(), client.NewKey(), taskID, api.ClaimRequest{
		Owner:       "agyc",
		ClientID:    clientID,
		ExecutionID: "ex-e2e-1",
		BranchMode:  "main-only",
		Start: &api.StartInput{
			Window:  "herdr-core:t9p9",
			Session: "agyc e2e-session",
		},
	})
	testassert.NoErr(t, err)

	testassert.NoErr(t, remote.WriteCredential(home, remote.Credential{
		ServerURL:     hs.URL,
		ClientID:      clientID,
		ProjectID:     proj.ID,
		TaskID:        taskID,
		ExecutionID:   grant.Claim.ExecutionID,
		Generation:    grant.Claim.Generation,
		Token:         grant.Token,
		RenewInterval: grant.RenewInterval,
		TTL:           grant.TTL,
		RenewedAt:     time.Now().UTC().Add(-time.Minute),
		Window:        "herdr-core:t9p9",
		Session:       "agyc e2e-session",
	}))

	var (
		mu              sync.Mutex
		deliveredPrompt string
		deliveredBody   string
	)
	deliveredCh := make(chan struct{}, 1)

	workerCtx, cancelWorker := context.WithCancel(t.Context())
	workerDone := make(chan error, 1)
	go func() {
		workerDone <- Serve(workerCtx, Options{
			Home:                home,
			RulesDir:            rulesDir,
			Logger:              logger,
			Managed:             true,
			AcceptOrders:        true,
			HostRescan:          50 * time.Millisecond,
			HeartbeatWait:       100 * time.Millisecond,
			Tick:                50 * time.Millisecond,
			rulesSupportsUpdate: func() (bool, string) { return true, "" },
			Observe: func(context.Context, remote.Credential) api.AgentObservation {
				return api.AgentObservation{Status: "alive"}
			},
			Resolve: func(addr AgentAddress) (*Target, error) {
				return &Target{
					Window: addr.Window,
					Prompt: func(text string) error {
						mu.Lock()
						deliveredPrompt = text
						mu.Unlock()
						select {
						case deliveredCh <- struct{}{}:
						default:
						}
						return nil
					},
					Seen: func(context.Context, string) (bool, error) { return true, nil },
				}, nil
			},
			CreateRequestFile: func(body string) (*fs.TempDir, string, error) {
				dir, err := fs.CreatePrivateTempDir(t.TempDir(), "req-")
				if err != nil {
					return nil, "", err
				}
				path := filepath.Join(dir.Path, "request.md")
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					_ = dir.Close()
					return nil, "", err
				}
				mu.Lock()
				deliveredBody = body
				mu.Unlock()
				return dir, path, nil
			},
		})
	}()

	defer func() {
		cancelWorker()
		select {
		case err := <-workerDone:
			testassert.NoErr(t, err)
		case <-time.After(10 * time.Second):
			t.Fatal("worker did not exit")
		}
	}()

	select {
	case <-deliveredCh:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for agent to receive rules update notification")
	}

	active, err := install.ActiveRulesSource(config.InstallPaths{RulesDir: rulesDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, active.Kind, install.RulesSourcePackage)
	testassert.Eq(t, active.Version.RulesVersion, "2.0.8")
	testassert.Eq(t, active.Version.Revision, 1)
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(rulesDir, "KANDER-CODE-RULES.md")), "# E2E updated code rules\n")

	status, err := c.RulesStatus(t.Context())
	testassert.NoErr(t, err)
	var hostReport *api.HostRulesRecord
	for _, h := range status.Hosts {
		if h.ClientID == clientID && h.Report != nil {
			hostReport = h.Report
			break
		}
	}
	testassert.NotNil(t, hostReport, "server missing host rules report: %+v", status.Hosts)
	testassert.Eq(t, hostReport.Result, api.RulesResultInstalled)
	testassert.Eq(t, hostReport.Package, pkgName)
	testassert.DeepEq(t, hostReport.ChangedFiles, []string{"KANDER-CODE-RULES.md"})

	deadline := time.Now().Add(5 * time.Second)
	var foundEvent bool
	for time.Now().Before(deadline) {
		hist, err := p.EventsHistory(t.Context(), api.EventHistoryOptions{Types: []string{api.EventTypeRulesUpdated}})
		testassert.NoErr(t, err)
		if len(hist.Events) > 0 {
			var evData api.RulesUpdatedEventData
			testassert.NoErr(t, json.Unmarshal(hist.Events[0].Data, &evData))
			testassert.Eq(t, evData.Package, pkgName)
			testassert.DeepEq(t, evData.ChangedFiles, []string{"KANDER-CODE-RULES.md"})
			foundEvent = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	testassert.True(t, foundEvent, "expected rules.updated event on server")

	mu.Lock()
	prompt := deliveredPrompt
	body := deliveredBody
	mu.Unlock()
	testassert.True(t, strings.Contains(prompt, "kander-request"), "unexpected prompt: %s", prompt)
	testassert.True(t, strings.Contains(body, "2.0.8-r1"), "missing rules version in delivered body: %s", body)
	testassert.True(t, strings.Contains(body, "KANDER-CODE-RULES.md"), "missing changed file in delivered body: %s", body)
	testassert.False(t, strings.Contains(body, secretChangelog), "changelog leaked into agent body: %s", body)
}
