package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func benchOpenServer(b *testing.B, dir string, now func() time.Time) (*Server, *httptest.Server, *client.Project, *project) {
	b.Helper()
	srv, err := Open(Options{DataDir: dir, Now: now, Version: "bench", Logger: quietIndexLogger()})
	if err != nil {
		b.Fatal(err)
	}
	httpSrv := httptest.NewServer(srv.Handler())
	c, err := client.New(httpSrv.URL, "bench-host")
	if err != nil {
		httpSrv.Close()
		_ = srv.Close()
		b.Fatal(err)
	}
	c.Backoff = time.Millisecond
	info, err := c.Register(b.Context(), "benchmark", "")
	if err != nil {
		httpSrv.Close()
		_ = srv.Close()
		b.Fatal(err)
	}
	proj, err := srv.project(info.ID)
	if err != nil {
		httpSrv.Close()
		_ = srv.Close()
		b.Fatal(err)
	}
	return srv, httpSrv, c.Project(info.ID), proj
}

func benchTodoSpec(title, group string) string {
	groupLine := "- TASK_GROUP:\n"
	cardReview := ""
	if group != "" {
		groupLine = "- TASK_GROUP: " + group + "\n"
		cardReview = "CARD_REVIEW: PASS\n"
	}
	return "# " + title + "\n\n" +
		"- TYPE: Feature\n" +
		"- SIZE: small\n" +
		"- DIFFICULTY: standard\n" +
		"- RISK: low\n" +
		"- SCALE: S\n" +
		groupLine +
		"- LANGUAGE: en\n" +
		"- CREATED_AT: 2026-12-17 00:00\n" +
		"- OWNER:\n" +
		"- SESSION:\n" +
		"- WINDOW:\n" +
		"- STARTED_AT:\n" +
		"- FINISHED_AT:\n" +
		"- RESULT:\n\n" +
		"## GOAL\n\nBenchmark goal.\n\n" +
		"## EXPECTED_OUTCOME\n\nBenchmark expected outcome.\n\n" +
		"## ACCEPTANCE_CRITERIA\n\n- [ ] Benchmark acceptance criterion.\n\n" +
		"## OUT_OF_SCOPE\n\nNone.\n\n" +
		"## DISCUSSION\n\nSELF_REVIEW: PASS\n" + cardReview
}

func benchSeedTasks(b *testing.B, p *project, count int, state string) []string {
	b.Helper()
	ids := make([]string, count)
	err := p.writeTx(b.Context(), func(tx *board.Tx) error {
		for i := range count {
			id := fmt.Sprintf("20261217-bench-%05d-task", i)
			ids[i] = id
			title := fmt.Sprintf("Benchmark task %05d", i)
			if i%50 == 0 {
				title = fmt.Sprintf("Benchmark trigramneedle xy alpha %05d", i)
			}
			spec := benchTodoSpec(title, "")
			if err := tx.PutTaskRaw(id, state, 1, fmt.Sprintf("seed-%05d", i), state != "backlog", spec, "null"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
	return ids
}

func benchWriteV1Board(b *testing.B, dir, prefix string, count int) {
	b.Helper()
	for _, state := range board.States {
		if err := os.MkdirAll(filepath.Join(dir, state), 0o755); err != nil {
			b.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, ".kander", "versions"), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".kander", "locks"), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".kander", "locks", "board.lock"), nil, 0o600); err != nil {
		b.Fatal(err)
	}
	for i := range count {
		id := fmt.Sprintf("20261217-%s-%04d-task", prefix, i)
		cardDir := filepath.Join(dir, "backlog", id)
		if err := os.MkdirAll(cardDir, 0o755); err != nil {
			b.Fatal(err)
		}
		spec := benchTodoSpec(fmt.Sprintf("Imported %s task %04d", prefix, i), "")
		if err := os.WriteFile(filepath.Join(cardDir, "spec.md"), []byte(spec), 0o600); err != nil {
			b.Fatal(err)
		}
		ver := map[string]any{"schema": 1, "task_id": id, "revision": 1, "operation_id": fmt.Sprintf("imp-%s-%04d", prefix, i), "contract_frozen": false}
		raw, err := json.Marshal(ver)
		if err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".kander", "versions", id+".json"), append(raw, '\n'), 0o600); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSQLiteCardCreate(b *testing.B) {
	srv, httpSrv, cp, _ := benchOpenServer(b, b.TempDir(), nil)
	b.Cleanup(func() { httpSrv.Close(); _ = srv.Close() })
	ctx := b.Context()
	var seq int
	for b.Loop() {
		seq++
		task, err := cp.NewTask(ctx, "", api.NewTask{
			Type:     "feature",
			Slug:     fmt.Sprintf("create-%d", seq),
			Title:    fmt.Sprintf("Benchmark create %d", seq),
			Language: "en",
		})
		if err != nil || task.TaskID == "" {
			b.Fatalf("new task %d failed: %v", seq, err)
		}
	}
}

func BenchmarkSQLiteCardMove(b *testing.B) {
	srv, httpSrv, cp, _ := benchOpenServer(b, b.TempDir(), nil)
	b.Cleanup(func() { httpSrv.Close(); _ = srv.Close() })
	ctx := b.Context()
	created, err := cp.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "move-target", Title: "Benchmark move target", Language: "en"})
	if err != nil {
		b.Fatal(err)
	}
	spec := strings.ReplaceAll(created.Text, "<FILL_IN>", "filled")
	spec = strings.Replace(spec, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	spec = strings.Replace(spec, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	updated, err := cp.PutDocument(ctx, "", created.TaskID, api.Document{Path: "spec.md", Text: spec, ExpectedRevision: created.Revision}, nil)
	if err != nil {
		b.Fatal(err)
	}
	taskID := updated.TaskID
	states := []string{"todo", "backlog"}
	var seq int
	for b.Loop() {
		target := states[seq%2]
		seq++
		moved, err := cp.Move(ctx, "", taskID, api.Move{State: target}, nil)
		if err != nil || moved.State != target {
			b.Fatalf("move %d to %s failed: %+v %v", seq, target, moved, err)
		}
	}
}

func BenchmarkSQLiteTaskList2000(b *testing.B) {
	srv, err := Open(Options{DataDir: b.TempDir(), Logger: quietIndexLogger()})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = srv.Close() })
	info, _, err := srv.register(api.RegisterProject{Name: "benchmark"})
	if err != nil {
		b.Fatal(err)
	}
	p, err := srv.project(info.ID)
	if err != nil {
		b.Fatal(err)
	}
	benchSeedTasks(b, p, 2000, "backlog")
	for b.Loop() {
		out, err := p.list(b.Context(), api.TaskListOptions{})
		if err != nil || len(out.Tasks) != 2000 {
			b.Fatalf("list returned %d tasks: %v", len(out.Tasks), err)
		}
	}
}

func BenchmarkSQLiteSearch(b *testing.B) {
	srv, err := Open(Options{DataDir: b.TempDir(), Logger: quietIndexLogger()})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = srv.Close() })
	info, _, err := srv.register(api.RegisterProject{Name: "benchmark"})
	if err != nil {
		b.Fatal(err)
	}
	p, err := srv.project(info.ID)
	if err != nil {
		b.Fatal(err)
	}
	benchSeedTasks(b, p, 2000, "backlog")
	b.Run("FTS5Trigram", func(b *testing.B) {
		for b.Loop() {
			out, err := p.list(b.Context(), api.TaskListOptions{Search: "trigramneedle"})
			if err != nil || len(out.Tasks) != 40 {
				b.Fatalf("trigram search returned %d tasks: %v", len(out.Tasks), err)
			}
		}
	})
	b.Run("ShortLike", func(b *testing.B) {
		for b.Loop() {
			out, err := p.list(b.Context(), api.TaskListOptions{Search: "xy"})
			if err != nil || len(out.Tasks) != 40 {
				b.Fatalf("short like search returned %d tasks: %v", len(out.Tasks), err)
			}
		}
	})
}

func BenchmarkSQLiteConcurrentClaim(b *testing.B) {
	const contenders = 4
	cardsNeeded := (b.N + contenders - 1) / contenders
	if cardsNeeded < 1 {
		cardsNeeded = 1
	}
	srv, httpSrv, _, p := benchOpenServer(b, b.TempDir(), nil)
	b.Cleanup(func() { httpSrv.Close(); _ = srv.Close() })
	ids := benchSeedTasks(b, p, cardsNeeded, "todo")
	wins := make([]atomic.Int64, cardsNeeded)
	var counter atomic.Int64
	var workerSeq atomic.Int64
	var totalWins atomic.Int64
	var totalConflicts atomic.Int64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		wid := workerSeq.Add(1)
		clientID := fmt.Sprintf("bench-claim-%d", wid)
		c, err := client.New(httpSrv.URL, clientID)
		if err != nil {
			b.Error(err)
			return
		}
		c.Backoff = time.Millisecond
		cp := c.Project(p.info.ID)
		ctx := b.Context()
		for pb.Next() {
			n := counter.Add(1) - 1
			cardIdx := int(n / contenders)
			taskID := ids[cardIdx]
			_, err := cp.Claim(ctx, "", taskID, api.ClaimRequest{
				BranchMode:  "main-only",
				ClientID:    clientID,
				ExecutionID: fmt.Sprintf("exec-%d-%d", wid, n),
				Owner:       "codex",
			})
			if err == nil {
				wins[cardIdx].Add(1)
				totalWins.Add(1)
				continue
			}
			if api.IsCode(err, api.CodeHeldByOther) || api.IsCode(err, api.CodeBoardRejected) || api.IsCode(err, api.CodeLeaseActive) {
				totalConflicts.Add(1)
				continue
			}
			b.Errorf("unexpected claim error for %s: %v", taskID, err)
			return
		}
	})
	b.StopTimer()
	totalCalls := counter.Load()
	touched := int((totalCalls + contenders - 1) / contenders)
	gotWins := totalWins.Load()
	gotConflicts := totalConflicts.Load()
	if gotWins != int64(touched) || gotConflicts != totalCalls-int64(touched) {
		b.Fatalf("claim counts mismatch: calls=%d touched=%d wins=%d conflicts=%d", totalCalls, touched, gotWins, gotConflicts)
	}
	for i := range touched {
		if w := wins[i].Load(); w != 1 {
			b.Fatalf("card %s had %d claim winners, want 1", ids[i], w)
		}
	}
}

func BenchmarkSQLiteReviewPublish(b *testing.B) {
	srv, httpSrv, _, p := benchOpenServer(b, b.TempDir(), nil)
	b.Cleanup(func() { httpSrv.Close(); _ = srv.Close() })
	cA, err := client.New(httpSrv.URL, "host-a")
	if err != nil {
		b.Fatal(err)
	}
	cB, err := client.New(httpSrv.URL, "host-b")
	if err != nil {
		b.Fatal(err)
	}
	cA.Backoff, cB.Backoff = time.Millisecond, time.Millisecond
	pA, pB := cA.Project(p.info.ID), cB.Project(p.info.ID)
	ctx := b.Context()
	secret := strings.Repeat("a", 64)
	writerHash := board.ReviewDigest([]byte(secret))
	baseSHA := strings.Repeat("a", 40)
	commitSHA := strings.Repeat("b", 40)
	rawFiles := []api.ReviewArtifact{
		{Name: "output.raw", Data: []byte("output.raw: collected output\n"), Digest: board.ReviewDigest([]byte("output.raw: collected output\n"))},
		{Name: "stdout.log", Data: []byte("stdout.log: collected output\n"), Digest: board.ReviewDigest([]byte("stdout.log: collected output\n"))},
		{Name: "error.log", Data: []byte("error.log: collected output\n"), Digest: board.ReviewDigest([]byte("error.log: collected output\n"))},
	}
	b.ResetTimer()
	for i := range b.N {
		b.StopTimer()
		group := fmt.Sprintf("20261217-rev-%05d-group", i)
		idA := fmt.Sprintf("20261217-rev-%05d-a-task", i)
		idB := fmt.Sprintf("20261217-rev-%05d-b-task", i)
		err := p.writeTx(ctx, func(tx *board.Tx) error {
			if err := tx.PutTaskRaw(idA, "todo", 1, fmt.Sprintf("op-a-%d", i), true, benchTodoSpec("Review A", group), "null"); err != nil {
				return err
			}
			return tx.PutTaskRaw(idB, "todo", 1, fmt.Sprintf("op-b-%d", i), true, benchTodoSpec("Review B", group), "null")
		})
		if err != nil {
			b.Fatal(err)
		}
		gA, err := pA.Claim(ctx, "", idA, api.ClaimRequest{BranchMode: "main-only", ClientID: "host-a", ExecutionID: fmt.Sprintf("exec-a-%d", i), Owner: "codex"})
		if err != nil {
			b.Fatal(err)
		}
		gB, err := pB.Claim(ctx, "", idB, api.ClaimRequest{BranchMode: "main-only", ClientID: "host-b", ExecutionID: fmt.Sprintf("exec-b-%d", i), Owner: "codex"})
		if err != nil {
			b.Fatal(err)
		}
		runID := fmt.Sprintf("rev-run-%05d", i)
		batchID := fmt.Sprintf("rev-batch-%05d", i)
		prepReq := api.ReviewPrepare{
			Input: board.ReviewInput{
				RunID:          runID,
				BatchID:        batchID,
				TaskIDs:        []string{idA, idB},
				Role:           "PMQA",
				Reviewer:       "codex",
				Model:          "test",
				Effort:         "high",
				CWD:            "project:" + p.info.ID,
				Base:           baseSHA,
				Commit:         commitSHA,
				ReportLanguage: "en",
			},
			Requirements: map[string]string{"PMQA": "required", "Security": "N/A: benchmark"},
			Originals:    map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")},
			Version:      "test",
			WriterHash:   writerHash,
		}
		prepMaterial, err := json.Marshal(prepReq)
		if err != nil {
			b.Fatal(err)
		}
		prepPub, err := pA.PreparePublication(ctx, api.PublicationPrepare{
			ID:        fmt.Sprintf("prep-pub-%d", i),
			Operation: "review-prepare",
			Payload:   prepMaterial,
			Members: []api.PublicationMember{
				{TaskID: idA, Revision: gA.Task.Revision, Generation: gA.Claim.Generation},
				{TaskID: idB, Revision: gB.Task.Revision, Generation: gB.Claim.Generation},
			},
		})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := pA.ConfirmPublication(ctx, prepPub.ID, api.PublicationApproval{TaskID: idA, Revision: gA.Task.Revision, Generation: gA.Claim.Generation, Digest: prepPub.Digest}, client.Claim{Token: gA.Token, Generation: gA.Claim.Generation}); err != nil {
			b.Fatal(err)
		}
		if _, err := pB.ConfirmPublication(ctx, prepPub.ID, api.PublicationApproval{TaskID: idB, Revision: gB.Task.Revision, Generation: gB.Claim.Generation, Digest: prepPub.Digest}, client.Claim{Token: gB.Token, Generation: gB.Claim.Generation}); err != nil {
			b.Fatal(err)
		}
		prepRaw, err := pA.ReviewRuntime(ctx, fmt.Sprintf("prep-%d", i), runID, "prepare", prepReq, &client.Claim{PublicationID: prepPub.ID, ReviewWriter: secret})
		if err != nil {
			b.Fatal(err)
		}
		var prepared board.ReviewPreparation
		if err := json.Unmarshal(prepRaw, &prepared); err != nil {
			b.Fatal(err)
		}
		finalRun := prepared.Run
		finalRun.LaunchStatus = "started"
		finalRun.ExecutionStatus = "ok"
		finalRun.ExitCode = 0
		if _, err := pA.ReviewRuntime(ctx, fmt.Sprintf("fin-%d", i), runID, "finalize", api.ReviewFinalize{Run: finalRun, Report: []byte("PASS\n"), Files: rawFiles}, &client.Claim{ReviewWriter: secret}); err != nil {
			b.Fatal(err)
		}
		beforeA, err := pA.Show(ctx, idA)
		if err != nil {
			b.Fatal(err)
		}
		beforeB, err := pB.Show(ctx, idB)
		if err != nil {
			b.Fatal(err)
		}
		pubPayload, err := json.Marshal(runID)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		pub, err := pA.PreparePublication(ctx, api.PublicationPrepare{
			ID:        fmt.Sprintf("run-pub-%d", i),
			Operation: "review-publish:" + runID,
			Payload:   pubPayload,
			Members: []api.PublicationMember{
				{TaskID: idA, Revision: beforeA.Revision, Generation: gA.Claim.Generation},
				{TaskID: idB, Revision: beforeB.Revision, Generation: gB.Claim.Generation},
			},
		})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := pA.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: idA, Revision: beforeA.Revision, Generation: gA.Claim.Generation, Digest: pub.Digest}, client.Claim{Token: gA.Token, Generation: gA.Claim.Generation}); err != nil {
			b.Fatal(err)
		}
		if _, err := pB.ConfirmPublication(ctx, pub.ID, api.PublicationApproval{TaskID: idB, Revision: beforeB.Revision, Generation: gB.Claim.Generation, Digest: pub.Digest}, client.Claim{Token: gB.Token, Generation: gB.Claim.Generation}); err != nil {
			b.Fatal(err)
		}
		if _, err := pA.ReviewRuntime(ctx, fmt.Sprintf("pub-%d", i), runID, "publish", map[string]string{}, &client.Claim{PublicationID: pub.ID, ReviewWriter: secret}); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		afterA, err := pA.Show(ctx, idA)
		if err != nil {
			b.Fatal(err)
		}
		afterB, err := pB.Show(ctx, idB)
		if err != nil {
			b.Fatal(err)
		}
		idxA, err := board.ParseReviewIndexes(afterA.Text)
		if err != nil || len(idxA) != 1 || idxA[0].RunID != runID || afterA.Revision != beforeA.Revision+1 {
			b.Fatalf("card A review publish mismatch: rev=%d->%d indexes=%+v err=%v", beforeA.Revision, afterA.Revision, idxA, err)
		}
		idxB, err := board.ParseReviewIndexes(afterB.Text)
		if err != nil || len(idxB) != 1 || idxB[0].RunID != runID || afterB.Revision != beforeB.Revision+1 {
			b.Fatalf("card B review publish mismatch: rev=%d->%d indexes=%+v err=%v", beforeB.Revision, afterB.Revision, idxB, err)
		}
	}
}

func BenchmarkSQLiteLargeBoardImport(b *testing.B) {
	b.Run("Empty", func(b *testing.B) {
		source := filepath.Join(b.TempDir(), "v1-empty")
		benchWriteV1Board(b, source, "empty", 200)
		b.ResetTimer()
		for range b.N {
			b.StopTimer()
			srv, err := Open(Options{DataDir: b.TempDir(), Logger: quietIndexLogger()})
			if err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			res, err := srv.ImportContext(b.Context(), "bench-import", "", source)
			b.StopTimer()
			_ = srv.Close()
			if err != nil || res.Tasks != 200 {
				b.Fatalf("empty import returned %+v: %v", res, err)
			}
		}
	})
	b.Run("Merge", func(b *testing.B) {
		baseSource := filepath.Join(b.TempDir(), "v1-base")
		mergeSource := filepath.Join(b.TempDir(), "v1-merge")
		benchWriteV1Board(b, baseSource, "base", 100)
		benchWriteV1Board(b, mergeSource, "merge", 100)
		b.ResetTimer()
		for range b.N {
			b.StopTimer()
			srv, err := Open(Options{DataDir: b.TempDir(), Logger: quietIndexLogger()})
			if err != nil {
				b.Fatal(err)
			}
			if _, err := srv.ImportContext(b.Context(), "bench-merge", "", baseSource); err != nil {
				_ = srv.Close()
				b.Fatal(err)
			}
			b.StartTimer()
			res, err := srv.ImportContext(b.Context(), "bench-merge", "", mergeSource)
			b.StopTimer()
			_ = srv.Close()
			if err != nil || res.AddedTasks != 100 {
				b.Fatalf("merge import returned %+v: %v", res, err)
			}
		}
	})
}

func benchSeedGCState(b *testing.B, p *project, oldTime time.Time) {
	b.Helper()
	ctx := b.Context()
	doneID := "20261101-gc-done-task"
	archID := "20261101-gc-arch-task"
	runID := "20261101-gc-run-1"
	batchID := "20261101-gc-batch-1"
	archRunID := "20261101-gc-arch-run-1"
	err := p.writeTx(ctx, func(tx *board.Tx) error {
		if err := tx.PutTaskRaw(doneID, "done", 2, "op-done", true, benchTodoSpec("GC done task", ""), "null"); err != nil {
			return err
		}
		if err := tx.PutTaskRaw(archID, "archived", 3, "op-arch", true, benchTodoSpec("GC archived task", ""), "null"); err != nil {
			return err
		}
		run := board.ReviewRun{
			Schema: 1,
			ReviewInput: board.ReviewInput{
				RunID:    runID,
				BatchID:  batchID,
				Role:     "PMQA",
				Reviewer: "codex",
				TaskIDs:  []string{doneID},
			},
			Phase:      "finalized",
			Published:  map[string]bool{doneID: true},
			FinishedAt: oldTime.Format(time.RFC3339Nano),
		}
		runBytes, err := json.Marshal(run)
		if err != nil {
			return err
		}
		if err := tx.PutGroupDocument(board.ReviewControlGroup, "runs/"+runID+"/run.json", runBytes); err != nil {
			return err
		}
		if err := tx.PutGroupDocument(board.ReviewControlGroup, "closures/"+batchID+".json", []byte(`{"schema":1,"batch_id":"`+batchID+`"}`)); err != nil {
			return err
		}
		blob := []byte(strings.Repeat("x", 4096))
		if err := tx.PutGroupDocument(board.ReviewControlGroup, "runs/"+runID+"/originals/error.log", blob); err != nil {
			return err
		}
		if err := tx.PutGroupDocument(board.ReviewControlGroup, "runs/"+runID+"/inputs/evidence.txt", blob); err != nil {
			return err
		}
		if err := tx.PutDocumentNoBump(doneID, "reviews/"+runID+"/error.log", blob); err != nil {
			return err
		}
		archRun := board.ReviewRun{
			Schema: 1,
			ReviewInput: board.ReviewInput{
				RunID:    archRunID,
				BatchID:  "20261101-gc-arch-batch-1",
				Role:     "PMQA",
				Reviewer: "codex",
				TaskIDs:  []string{archID},
			},
			Phase:     "finalized",
			Published: map[string]bool{archID: true},
		}
		archRunBytes, err := json.Marshal(archRun)
		if err != nil {
			return err
		}
		if err := tx.PutGroupDocument(board.ReviewControlGroup, "runs/"+archRunID+"/run.json", archRunBytes); err != nil {
			return err
		}
		if err := tx.PutDocumentNoBump(archID, "reviews/"+archRunID+"/report.md", blob); err != nil {
			return err
		}
		intentBytes := []byte(`{"schema":1,"task_id":"` + archID + `","at":"2026-11-01 00:00"}`)
		if err := tx.PutGroupDocument(board.PruneControlGroup, "pending/"+archID+".json", intentBytes); err != nil {
			return err
		}
		for i := range 20 {
			rec := receipt{
				Key:       "obs-" + strconv.Itoa(i),
				Operation: "observation:" + archID + ":" + strconv.Itoa(i),
				Digest:    "d",
				Status:    receiptDone,
				HTTP:      http.StatusOK,
				CreatedAt: oldTime,
			}
			if err := p.writeReceiptTx(tx, legacyReceipt(rec.Key), rec); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
}

func BenchmarkSQLiteServerGC(b *testing.B) {
	oldTime := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	nowTime := oldTime.Add(72 * time.Hour)
	nowFn := func() time.Time { return nowTime }
	ctx := b.Context()
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		srv, httpSrv, _, p := benchOpenServer(b, b.TempDir(), nowFn)
		benchSeedGCState(b, p, oldTime)
		c, err := client.New(httpSrv.URL, "gc-bench")
		if err != nil {
			httpSrv.Close()
			_ = srv.Close()
			b.Fatal(err)
		}
		b.StartTimer()
		var pruneRep board.PruneReport
		if err := p.writeTx(ctx, func(tx *board.Tx) error {
			var perr error
			pruneRep, perr = tx.PruneArchived()
			return perr
		}); err != nil {
			b.StopTimer()
			httpSrv.Close()
			_ = srv.Close()
			b.Fatal(err)
		}
		report, err := c.ServerGC(ctx, srv.adminToken, api.ServerGCRequest{
			Project:   "benchmark",
			OlderThan: "24h",
			LogKeep:   1 << 20,
		})
		b.StopTimer()
		httpSrv.Close()
		_ = srv.Close()
		if err != nil || pruneRep.Empty() || len(report.Projects) != 1 || report.Projects[0].Compaction.Runs == 0 || report.Projects[0].Receipts.Files != 20 {
			b.Fatalf("server gc incomplete: err=%v prune=%+v report=%+v", err, pruneRep, report)
		}
	}
}
