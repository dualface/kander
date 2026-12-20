package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

const overBudgetFiles = 5000

func boardWithAttachments(t *testing.T, n int) string {
	t.Helper()
	return boardWithAttachmentsIn(t, FastTempDir(t), n)
}

func boardWithAttachmentsIn(t *testing.T, base string, n int) string {
	t.Helper()
	source := v1BoardIn(t, base, "")
	dir := filepath.Join(source, filepath.FromSlash(idleCardDir(t, source)), "attachments")
	testassert.NoErr(t, os.MkdirAll(dir, 0o700))

	if n <= 256 {
		for i := range n {
			testassert.NoErr(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("a%06d.txt", i)), []byte(fmt.Sprint(i)), 0o600))
		}
		return source
	}
	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			start := w * n / workers
			end := (w + 1) * n / workers
			for i := start; i < end; i++ {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("a%06d.txt", i)), []byte(fmt.Sprint(i)), 0o600); err != nil {
					errs[w] = err
					return
				}
			}
		})
	}
	wg.Wait()
	testassert.NoErr(t, errors.Join(errs...))
	return source
}

func uploadArchiveBytes(t *testing.T, source string) []byte {
	t.Helper()
	var archive bytes.Buffer
	testassert.NoErr(t, writeBoardUpload(t.Context(), &archive, api.ImportRequest{Project: "demo", From: source}, nil, nil))

	return archive.Bytes()
}

func limitedUploads(t *testing.T, s *Server, limits uploadLimits) (url string, handled <-chan int) {
	t.Helper()
	done := make(chan int, 4)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		done <- s.handleImportUpload(w, r, "demo", limits)
	}))
	t.Cleanup(h.Close)
	return h.URL, done
}

func TestLargeUploadStagingIsRemovedAtEveryEnd(t *testing.T) {
	t.Parallel()
	source := boardWithAttachments(t, overBudgetFiles)
	t.Run("success", func(t *testing.T) {
		s, url, _, _ := openLogged(t, FastTempDir(t))
		if result, err := uploadTestBoard(t, url, api.ImportRequest{Project: "demo", From: source}); err != nil || result.Tasks != 2 {
			t.Fatalf("upload: %+v %v", result, err)
		}
		assertUploadClean(t, s.data, "demo")
	})
	t.Run("merge conflict", func(t *testing.T) {
		s, url, _, _ := openLogged(t, FastTempDir(t))
		changed := boardWithAttachments(t, overBudgetFiles)
		testassert.NoErr(t, testassert.ErrOf(s.Import("demo", "", changed)))

		writeImportFixture(t, changed, idleCardDir(t, changed)+"/attachments/a000000.txt", "changed")
		_, err := uploadTestBoard(t, url, api.ImportRequest{Project: "demo", From: changed})
		expectCode(t, err, api.CodeBoardRejected)

		assertUploadClean(t, s.data, "demo")
	})
	t.Run("import canceled", func(t *testing.T) {
		data := FastTempDir(t)
		s, url, logs, _ := openLogged(t, data)

		shutDownAt(s, "received")
		_, err := uploadTestBoard(t, url, api.ImportRequest{Project: "demo", From: source})
		wantImportCanceled(t, err, importCancelShutdown)
		assertUploadClean(t, data, "demo")
		assertNoStaging(t, data, "demo")
		logs.waitContains(t, `"msg":"board import canceled","project_name":"demo","reason":"`+importCancelShutdown+`"`)
	})
	archive := uploadArchiveBytes(t, source)

	partial := archive[:len(archive)-len(api.ImportUploadComplete)-1]
	t.Run("receive idle", func(t *testing.T) {
		s, _, logs, _ := openLogged(t, FastTempDir(t))
		limits := defaultUploadLimits()
		limits.idle = 200 * time.Millisecond
		url, handled := limitedUploads(t, s, limits)
		reader, writer := io.Pipe()
		defer writer.Close()
		go func() { _, _ = writer.Write(partial) }()
		go func() {

			if resp, err := http.DefaultClient.Do(uploadRequest(t, url, reader)); err == nil {
				resp.Body.Close()
			}
		}()
		if status := waitFor(t, handled, "the idle abort"); status != http.StatusUnprocessableEntity {
			t.Fatalf("idle upload: handler status %d", status)
		}
		logs.waitContains(t, `"msg":"board upload refused","project_name":"demo","stage":"file body `)
		logs.waitContains(t, "i/o timeout")
		assertUploadClean(t, s.data, "demo")
		assertNothingPublished(t, s, "demo")
	})
	t.Run("client disconnect", func(t *testing.T) {
		s, _, logs, _ := openLogged(t, FastTempDir(t))
		url, handled := limitedUploads(t, s, defaultUploadLimits())
		reader, writer := io.Pipe()
		ctx, cancel := context.WithCancel(t.Context())
		canceled := make(chan struct{})
		go func() {
			_, _ = writer.Write(partial)
			cancel()

			_ = writer.CloseWithError(context.Canceled)
			close(canceled)
		}()
		req := uploadRequest(t, url, reader).WithContext(ctx)
		answered := make(chan error, 1)
		go func() {
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				resp.Body.Close()
			}
			answered <- err
		}()

		<-canceled
		testassert.Err(t, waitFor(t, answered, "the canceled upload to return"), "a canceled upload answered")

		waitFor(t, handled, "the handler after the disconnect")
		logs.waitContains(t, `"msg":"board upload refused","project_name":"demo","stage":"file body `)
		assertUploadClean(t, s.data, "demo")
		assertNothingPublished(t, s, "demo")
	})
}

func TestServerStartRemovesALargeLeftoverUploadStaging(t *testing.T) {
	t.Parallel()
	data := FastTempDir(t)
	testassert.NoErr(t, writeRegistryState(data, registry{}, true))
	left := filepath.Join(projectRoot(data, "demo"), uploadPrefix+"leftover", "backlog")
	testassert.NoErr(t, os.MkdirAll(left, 0o700))

	for i := range overBudgetFiles {
		testassert.NoErr(t, os.WriteFile(filepath.Join(left, fmt.Sprintf("f%05d", i)), nil, 0o600))
	}
	s, h := openTest(t, data, nil)
	defer h.Close()
	defer s.Close()
	testassert.True(t, s.ready.Load(), "server is not ready")

	assertUploadClean(t, data, "demo")
}

func TestUploadStagingRemovalFailureKeepsTheImportOutcome(t *testing.T) {
	t.Parallel()
	const removal = "injected removal failure 41aa"
	failRemoval := func(s *Server) {
		s.removeUploadStage = func(stage *fs.TempDir) error {
			return errors.Join(removeUploadStaging(stage), errors.New(removal))
		}
	}
	t.Run("success", func(t *testing.T) {
		s, url, logs, _ := openLogged(t, FastTempDir(t))
		failRemoval(s)
		if result, err := uploadTestBoard(t, url, api.ImportRequest{Project: "demo", From: v1Board(t)}); err != nil || result.Tasks != 2 {
			t.Fatalf("upload: %+v %v", result, err)
		}
		logs.waitContains(t, `"msg":"board imported"`)
		logs.waitContains(t, `"msg":"remove board upload staging","project_name":"demo","error":"`+removal)
	})
	t.Run("failure", func(t *testing.T) {
		s, url, logs, _ := openLogged(t, FastTempDir(t))
		failRemoval(s)
		s.importFault = func(step string) error {
			if step == "copied" {
				return errors.New("injected import failure 9b2e")
			}
			return nil
		}
		_, err := uploadTestBoard(t, url, api.ImportRequest{Project: "demo", From: v1Board(t)})
		var e *api.Error
		testassert.False(t, !errors.As(err, &e) || e.Code != api.CodeInternal || e.Status != http.StatusInternalServerError, "upload: %#v", err)

		logs.waitContains(t, `"error":"injected import failure 9b2e"`)
		logs.waitContains(t, removal)
	})
}

func TestUploadIdleLimitEndsWithTheLastFileBody(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	limits := defaultUploadLimits()
	limits.idle = 100 * time.Millisecond
	url, _ := limitedUploads(t, s, limits)
	archive := uploadArchiveBytes(t, v1Board(t))
	reader, writer := io.Pipe()
	go func() {
		_, _ = writer.Write(archive[:len(archive)-len(api.ImportUploadComplete)])

		time.Sleep(4 * limits.idle)
		_, _ = writer.Write([]byte(api.ImportUploadComplete))
		writer.Close()
	}()
	peer, _ := client.New(url, "uploader")
	if result, err := peer.UploadImport(t.Context(), "demo", reader, nil, nil); err != nil || result.Tasks != 2 {
		t.Fatalf("upload: %+v %v", result, err)
	}
	assertUploadClean(t, s.data, "demo")
}

func TestUploadImportOutlastsTheReceiveDeadline(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	limits := defaultUploadLimits()
	limits.deadline = func(int64) time.Duration { return 300 * time.Millisecond }
	url, _ := limitedUploads(t, s, limits)
	var fired atomic.Bool
	s.importFault = func(step string) error {

		if step == "received" && !fired.Swap(true) {
			time.Sleep(time.Second)
		}
		return nil
	}
	peer, _ := client.New(url, "uploader")
	archive := io.NopCloser(bytes.NewReader(uploadArchiveBytes(t, v1Board(t))))
	if result, err := peer.UploadImport(t.Context(), "demo", archive, nil, func(api.ImportProgress) {}); err != nil || result.Tasks != 2 || !fired.Load() {
		t.Fatalf("upload: %+v %v (fired %v)", result, err, fired.Load())
	}
}

func TestUploadClientLeavesTheLimitsToTheServer(t *testing.T) {
	t.Parallel()
	s, url, _, _ := openLogged(t, FastTempDir(t))
	s.upload.files = 3
	_, err := uploadTestBoard(t, url, api.ImportRequest{Project: "demo", From: v1Board(t)})
	var e *api.Error
	testassert.False(t, !errors.As(err, &e) || e.Status != http.StatusRequestEntityTooLarge || !strings.Contains(e.Message, "board upload exceeds the files limit: declared ") || !strings.HasSuffix(e.Message, "; "+config.Text("server.import_upload_limit_hint")), "refusal: %#v", err)

	assertNothingPublished(t, s, "demo")
	assertUploadClean(t, s.data, "demo")
}

func TestUploadOfMoreFilesThanTheOldDefaultLimit(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("creates more than 100,000 files")
	}
	const oldLimit = 100_000
	source := boardWithAttachmentsIn(t, t.TempDir(), oldLimit+1)
	local, h := openTest(t, t.TempDir(), nil)
	defer h.Close()
	defer local.Close()
	s, url, _, _ := openLogged(t, t.TempDir())

	var (
		expected, uploaded api.ImportResult
		localErr, upErr    error
		wg                 sync.WaitGroup
	)
	wg.Go(func() { expected, localErr = local.Import("demo", "", source) })
	wg.Go(func() { uploaded, upErr = uploadTestBoard(t, url, api.ImportRequest{Project: "demo", From: source}) })
	wg.Wait()
	testassert.NoErr(t, localErr)
	testassert.False(t, upErr != nil || uploaded.Files <= oldLimit, "upload: %d files, %v", uploaded.Files, upErr)

	sameImportOutcome(t, expected, uploaded)
	assertUploadClean(t, s.data, "demo")
}

type stallAfter struct {
	data []byte
	err  error
}

func (r *stallAfter) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestUploadManifestReadFailuresKeepTheirCause(t *testing.T) {
	t.Parallel()
	m := uploadFixtureManifest("backlog/fixture.md", "abc")
	whole := packUpload(t, m, "")
	stalled := errors.New("read deadline 5d1c")

	padded := append([]byte(nil), whole...)
	padded[3]++
	for name, tc := range map[string]struct {
		body []byte
		err  error
		want error
	}{
		"stall inside the JSON":     {whole[:len(whole)/2], stalled, stalled},
		"truncated inside the JSON": {whole[:len(whole)/2], io.EOF, io.ErrUnexpectedEOF},
		"stall after the JSON":      {padded, stalled, stalled},
		"truncated after the JSON":  {padded, io.EOF, io.ErrUnexpectedEOF},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readUploadManifest(&stallAfter{data: tc.body, err: tc.err}, defaultUploadLimits())
			var refused *uploadReceiveError
			testassert.False(t, !errors.As(err, &refused) || refused.stage != "manifest" || !errors.Is(err, tc.want) || !api.IsCode(err, api.CodeBoardRejected), "manifest failure: %#v", err)
		})
	}
}
