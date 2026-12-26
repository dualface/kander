package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	maxImportUploads = 2
	uploadPrefix     = "upload."
	uploadBoardDir   = "board"
)

func (s *Server) importUploadRoute(r *http.Request) outcome {
	name := r.PathValue("name")
	if !api.ValidProjectName(name) {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid project name: "+api.ProjectNameRule)}
	}
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != api.ImportUploadType {
		return outcome{err: apiError(api.CodeInvalidRequest, "unsupported board upload format")}
	}
	return outcome{stream: func(w http.ResponseWriter) int {
		return s.handleImportUpload(w, r, name, s.upload)
	}}
}

func (s *Server) handleImportUpload(w http.ResponseWriter, r *http.Request, name string, limits uploadLimits) int {
	received := false
	reject := func(err error) int {
		if !received && r.ProtoMajor == 1 {
			w.Header().Set("Connection", "close")
		}
		var refused *uploadReceiveError
		if errors.As(err, &refused) {
			s.log.Warn("board upload refused", "project_name", name, "stage", refused.stage, "error", refused.cause)
		}
		e := s.failure(r, err)
		writeJSONResponse(w, e.Status, e)
		return e.Status
	}
	if r.ContentLength > limits.wireBytes() {
		return reject(uploadTooLarge("request bytes", r.ContentLength, limits.wireBytes()))
	}
	s.mu.Lock()
	if s.closing.Load() {
		s.mu.Unlock()
		return reject(closingError())
	}
	select {
	case s.uploadSlots <- struct{}{}:
		s.uploadWorkers.Add(1)
		s.mu.Unlock()
	default:
		s.mu.Unlock()
		return reject(apiError(api.CodeNotReady, "board upload capacity reached; retry later"))
	}
	defer func() {
		<-s.uploadSlots
		s.uploadWorkers.Done()
	}()

	started := time.Now()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	rc := http.NewResponseController(w)
	receive, err := newUploadReceive(rc, cancel, started.Add(limits.timeout))
	if err != nil {
		return reject(errors.New("cannot enforce board upload request deadline"))
	}
	defer receive.finish()
	shutdownApplied := make(chan struct{})
	stopShutdown := context.AfterFunc(s.shutdown, func() {
		defer close(shutdownApplied)
		receive.stop()
	})
	defer func() {
		if !stopShutdown() {
			<-shutdownApplied
		}
	}()

	m, err := readUploadManifest(r.Body, limits)
	if err != nil {
		return reject(err)
	}
	receive.extend(started.Add(limits.deadline(declaredUploadBytes(m))))
	if m.Project != name {
		return reject(invalidUpload())
	}
	for _, state := range v1RequiredStateDirectories {
		if _, ok := slices.BinarySearch(m.Directories, state); !ok {
			return reject(importRejected("source board is missing the directory " + state))
		}
	}
	projectRel := s.uploadStageParent(name)
	if err := ensureDir(s.data, projectRel); err != nil {
		s.log.Error("create board upload parent", "error", err)
		return reject(errors.New("cannot create board upload staging"))
	}
	stage, err := fs.CreatePrivateTempDir(filepath.Join(s.data, projectRel), uploadPrefix)
	if err != nil {
		s.log.Error("create board upload staging", "error", err)
		return reject(errors.New("cannot create board upload staging"))
	}
	cleanStage := sync.OnceFunc(func() {
		if err := s.removeUploadStage(stage); err != nil {
			s.log.Error("remove board upload staging", "project_name", name, "error", err)
		}
	})
	defer cleanStage()
	tree := filepath.Join(stage.Path, uploadBoardDir)
	if err := fs.CreatePrivateDirectory(stage.Path, tree); err != nil {
		s.log.Error("create board upload staging", "error", err)
		return reject(errors.New("cannot create board upload staging"))
	}
	if err := receiveUpload(ctx, r.Body, tree, m, receive, limits.idle); err != nil {
		return reject(err)
	}
	received = true
	receive.finish()
	if err := checkImportRecordLayout(uploadPaths(m)); err != nil {
		return reject(err)
	}
	if err := board.CheckRecoveredImportJournal(tree); err != nil {
		return reject(importRejected("uploaded board has invalid or unrecovered transaction history"))
	}
	src, err := manifestTreeScan(m)
	if err != nil {
		return reject(err)
	}
	importCtx, finish := context.WithCancel(r.Context())
	stopImportShutdown := context.AfterFunc(s.shutdown, finish)
	defer func() {
		stopImportShutdown()
		finish()
	}()
	run := func(report func(api.ImportProgress)) (api.ImportResult, error) {
		progress := newImportEmitter(report)
		defer progress.stop()
		if err := s.importCheckpoint("received"); err != nil {
			cleanStage()
			return api.ImportResult{}, s.classifyImportCancel(err, importCtx, nil)
		}
		if err := importCtx.Err(); err != nil {
			cleanStage()
			err = s.classifyImportCancel(err, importCtx, nil)
			s.logImportFailure(name, err)
			return api.ImportResult{}, err
		}
		progress.phase(api.ImportPhaseLock)
		value, err := s.importPreparedSource(importCtx, m.ImportRequest, tree, m.From, &src, progress)
		if err != nil {
			s.logImportFailure(name, err)
		}
		cleanStage()
		value.Project.BoardPath = ""
		if err != nil {
			err = safeUploadImportError(err, s.data, tree, m.From)
		}
		return value, err
	}
	if strings.Contains(r.Header.Get("Accept"), api.ImportStreamType) {
		return s.streamImport(w, r, run)
	}
	value, err := run(nil)
	if err != nil {
		return reject(err)
	}
	writeJSONResponse(w, http.StatusOK, value)
	return http.StatusOK
}

func removeUploadStaging(stage *fs.TempDir) error {
	entries, err := os.ReadDir(stage.Path)
	for _, entry := range entries {
		err = errors.Join(err, os.RemoveAll(filepath.Join(stage.Path, entry.Name())))
	}
	return errors.Join(err, stage.Close())
}

func uploadPaths(m api.ImportUploadManifest) []string {
	paths := make([]string, len(m.Files))
	for i, file := range m.Files {
		paths[i] = file.Path
	}
	return paths
}

func receiveUpload(ctx context.Context, body io.Reader, staging string, m api.ImportUploadManifest, receive *uploadReceive, idle time.Duration) error {
	for _, rel := range m.Directories {
		if err := ctx.Err(); err != nil {
			return uploadReceiveFailed("directories", err)
		}
		if err := fs.CreatePrivateDirectory(staging, filepath.Join(staging, filepath.FromSlash(rel))); err != nil {
			if errors.Is(err, os.ErrExist) {
				return invalidUpload()
			}
			return err
		}
	}
	buf := make([]byte, 64<<10)
	receive.watchIdle(idle)
	files := uploadBodyReader{r: body, receive: receive}
	for _, file := range m.Files {
		if err := ctx.Err(); err != nil {
			return uploadReceiveFailed("file bodies", err)
		}
		if err := receiveUploadFile(staging, files, file, buf); err != nil {
			return err
		}
	}
	receive.watchIdle(0)
	var marker [len(api.ImportUploadComplete)]byte
	if _, err := io.ReadFull(body, marker[:]); err != nil {
		return uploadReceiveFailed("completion marker", err)
	}
	if string(marker[:]) != api.ImportUploadComplete {
		return uploadReceiveFailed("completion marker", errors.New("wrong completion marker"))
	}
	var extra [1]byte
	switch _, err := io.ReadFull(body, extra[:]); {
	case err == nil:
		return uploadReceiveFailed("end of request", errors.New("bytes follow the completion marker"))
	case err != io.EOF:
		return uploadReceiveFailed("end of request", err)
	case ctx.Err() != nil:
		return uploadReceiveFailed("end of request", ctx.Err())
	}
	return nil
}

func receiveUploadFile(root string, body io.Reader, file api.ImportUploadFile, buf []byte) error {
	f, err := fs.CreateInheritedRegularFile(root, filepath.Join(root, filepath.FromSlash(file.Path)))
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return invalidUpload()
		}
		return err
	}
	hash := sha256.New()
	n, copyErr := io.CopyBuffer(io.MultiWriter(f, hash), io.LimitReader(body, file.Size), buf)
	closeErr := f.Close()
	var diskError *os.PathError
	if errors.As(copyErr, &diskError) || closeErr != nil {
		return errors.Join(copyErr, closeErr)
	}
	switch {
	case copyErr != nil:
		return uploadReceiveFailed("file body "+file.Path, copyErr)
	case n != file.Size:
		return uploadReceiveFailed("file body "+file.Path, io.ErrUnexpectedEOF)
	case hex.EncodeToString(hash.Sum(nil)) != file.SHA256:
		return uploadReceiveFailed("file body "+file.Path, errors.New("digest differs from the manifest"))
	}
	return nil
}

type uploadReceiveError struct {
	stage string
	cause error
}

func uploadReceiveFailed(stage string, cause error) error {
	return &uploadReceiveError{stage: stage, cause: cause}
}

func (e *uploadReceiveError) Error() string {
	return "board upload refused at " + e.stage + ": " + e.cause.Error()
}

func (e *uploadReceiveError) Unwrap() error { return e.cause }

func (e *uploadReceiveError) As(target any) bool {
	if out, ok := target.(**api.Error); ok {
		*out = invalidUpload().(*api.Error)
		return true
	}
	return false
}

func safeUploadImportError(err error, data, received, source string) error {
	e := *asAPIError(err)
	stage := filepath.Dir(received)
	project := filepath.Dir(stage)
	e.Message = strings.NewReplacer(
		quotedPath(received), quotedPath(source), received, source,
		quotedPath(stage), "<destination project>", stage, "<destination project>",
		quotedPath(project), "<destination project>", project, "<destination project>",
		quotedPath(data), "<server data>", data, "<server data>",
	).Replace(e.Message)
	return &e
}

func (s *Server) uploadStageParent(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.byName[name]; ok {
		return filepath.Join("projects", s.projects[id].dir)
	}
	if id, ok := s.unopenedByName[name]; ok {
		if u := s.unopened[id]; u != nil {
			return filepath.Join("projects", u.dir)
		}
	}
	dir := api.ProjectDirName(name)
	if s.projectDirTakenLocked(dir) {
		return "uploads"
	}
	return filepath.Join("projects", dir)
}

func (s *Server) cleanupUploads() error {
	projects := filepath.Join(s.data, "projects")
	if exists, err := fs.DirectoryExists(s.data, projects); err != nil {
		return err
	} else if exists {
		entries, err := fs.ListDirectory(s.data, projects)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Kind != fs.KindDirectory {
				continue
			}
			if err := s.removeUploadEntries(filepath.Join(projects, entry.Name)); err != nil {
				return err
			}
		}
	}
	uploads := filepath.Join(s.data, "uploads")
	if exists, err := fs.DirectoryExists(s.data, uploads); err != nil || !exists {
		return err
	}
	return s.removeUploadEntries(uploads)
}

func (s *Server) removeUploadEntries(parent string) error {
	children, err := fs.ListDirectory(s.data, parent)
	if err != nil {
		return err
	}
	for _, child := range children {
		if strings.HasPrefix(child.Name, uploadPrefix) {
			if err := os.RemoveAll(filepath.Join(parent, child.Name)); err != nil {
				return err
			}
		}
	}
	return nil
}
