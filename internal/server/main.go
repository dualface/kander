package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/version"
)

const DefaultListen = api.DefaultListen

func RunForeground(ctx context.Context, options Options, listen string) error {
	s, err := Open(options)
	if err != nil {
		return err
	}
	defer s.Close()
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	s.listen = listener.Addr().String()
	msixOwner := ""
	if process.Managed() {
		msixOwner = process.MSIXOwner()
	}
	if err := writeJSON(s.data, servicectl.ListenRecordName, servicectl.ListenRecord{Listen: s.listen, PID: os.Getpid(), Managed: process.Managed(), MSIXOwner: msixOwner}); err != nil {
		s.log.Warn("record listen address", "error", err)
	}
	defer func() {
		_, _ = fs.RemoveRegularFileIfExists(filepath.Dir(s.data), filepath.Join(s.data, servicectl.ListenRecordName))
	}()
	httpServer := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(servicectl.Stderr, "", log.LstdFlags)}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		select {
		case <-ctx.Done():
		case <-s.shutdown.Done():
		}
		s.shutdownCancel()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdown); err != nil {
			s.log.Error("shutdown failed", "error", err)
			_ = httpServer.Close()
		}
	}()
	s.log.Info("listening", "address", s.listen, "version", options.Version)
	if options.Ready != nil {
		options.Ready(s.listen)
	}
	s.activateServing()
	capped := make(chan struct{})
	go func() {
		defer close(capped)
		servicectl.LogCapper{DataDir: s.data, Log: servicectl.Stderr, Logger: s.log}.Run(s.shutdown)
	}()
	err = httpServer.Serve(listener)
	stop()
	<-finished
	<-capped
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func dataDir(value string) (string, error) { return servicectl.DataDir(value) }

type ImportOptions struct {
	Target        string
	DataDir       string
	Project       string
	Remote        string
	From          string
	SkipConflicts bool
	Stderr        io.Writer
	TTY           bool
}

type ImportOutcome struct {
	Result     api.ImportResult
	Online     bool
	Uploaded   bool
	Cancelled  bool
	LateCancel bool
}

func RunImport(ctx context.Context, opts ImportOptions) (ImportOutcome, error) {
	target := opts.Target
	if target == "" {
		var err error
		target, err = importTarget()
		if err != nil {
			return ImportOutcome{}, err
		}
	}
	opts.Target = target
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)
	return runImportWithSignals(ctx, opts, signals)
}
func NewImportCommand() *cobra.Command {
	var o importOptions
	c := &cobra.Command{
		Use:  "import",
		Args: command.Args(0, 0),
		RunE: func(c *cobra.Command, _ []string) error {
			target, err := importTarget()
			if err != nil {
				return err
			}
			if !servicectl.Local(target) && c.Flags().Changed("data") {
				return command.Usage("server.import_upload_data")
			}
			signals := make(chan os.Signal, 1)
			signal.Notify(signals, os.Interrupt)
			defer signal.Stop(signals)
			return command.Exit(importCommand(o, target, os.Stdout, os.Stderr, term.IsTerminal(int(os.Stderr.Fd())), signals))
		},
	}
	c.PreRunE = func(*cobra.Command, []string) error { return command.Required(c, "project") }
	c.Flags().StringVar(&o.data, "data", "", "")
	c.Flags().StringVar(&o.name, "project", "", "")
	c.Flags().StringVar(&o.remote, "git-remote", "", "")
	c.Flags().StringVar(&o.from, "from", "", "")
	c.Flags().BoolVar(&o.skipConflicts, "skip-conflicts", false, "")
	return c
}

type importOptions struct {
	data, name, remote, from string
	skipConflicts            bool
}

func ImportUnfinishedGroupIDs(groups []api.ImportUnfinishedTaskGroup) []string {
	ids := make([]string, 0, len(groups))
	for _, g := range groups {
		if g.GroupID != "" {
			ids = append(ids, g.GroupID)
		} else if len(g.UnfinishedMembers) > 0 {
			ids = append(ids, g.UnfinishedMembers[0])
		}
	}
	return ids
}

func runImportWithSignals(parent context.Context, opts ImportOptions, signals chan os.Signal) (ImportOutcome, error) {
	if parent == nil {
		parent = context.Background()
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = io.Discard
	}
	report := newImportReporter(stderr, opts.TTY)
	logger := slog.New(slog.NewJSONHandler(report, nil))
	upload := !servicectl.Local(opts.Target)
	outcome := ImportOutcome{Uploaded: upload}
	var dir string
	if !upload {
		var err error
		dir, err = dataDir(opts.DataDir)
		if err != nil {
			logger.Error("data directory", "error", err)
			return outcome, err
		}
	}
	source, err := importSource(opts.From)
	if err != nil {
		logger.Error("source board", "error", err)
		return outcome, err
	}
	interrupt := watchImportInterrupt(parent, report, signals)
	defer interrupt.stop()
	request := api.ImportRequest{Project: opts.Project, Remote: opts.Remote, From: source, SkipConflicts: opts.SkipConflicts}
	run := importRun{logger: logger, report: report.Report, offline: &interrupt.offline, uploadSent: &interrupt.uploadSent}
	var result api.ImportResult
	var online bool
	if upload {
		result, err = uploadImport(interrupt.ctx, opts.Target, request, run)
	} else {
		result, online, err = importBoard(interrupt.ctx, opts.Target, dir, request, run)
	}
	outcome.Online = online
	report.Finish()
	if err != nil {
		if interrupt.cancelled() {
			outcome.Cancelled = true
			outcome.LateCancel = (upload && interrupt.uploadSent.Load()) || (online && (report.PastCopy() || !report.Seen()))
			key := "server.import_cancelled"
			if outcome.LateCancel {
				key = "server.import_cancelled_late"
			}
			report.Notice(config.Text(key))
			return outcome, command.Coded("cancelled", errors.New(config.Text(key)))
		}
		err = localizeImportError(err)
		if upload && client.IsUnreachable(err) {
			code, message := command.Describe(err)
			err = &command.Failure{Code: code, Message: config.WithServerURLSources(message, opts.Target, ""), Err: err}
		}
		logger.Error("import failed", "error", err)
		return outcome, err
	}
	outcome.Result = result
	return outcome, nil
}

func importCommand(o importOptions, target string, stdout, stderr io.Writer, tty bool, signals chan os.Signal) int {
	if command.JSON() {
		stderr = io.Discard
	}
	outcome, err := runImportWithSignals(context.Background(), ImportOptions{
		Target:        target,
		DataDir:       o.data,
		Project:       o.name,
		Remote:        o.remote,
		From:          o.from,
		SkipConflicts: o.skipConflicts,
		Stderr:        stderr,
		TTY:           tty,
	}, signals)
	if err != nil {
		if outcome.Cancelled {
			if command.JSON() {
				return command.FailStatus(130, err)
			}
			return 130
		}
		if command.JSON() {
			return command.Fail(err)
		}
		return 1
	}
	if len(outcome.Result.UnfinishedTaskGroups) > 0 {
		notice := config.LegacyGroupImportNotice("", outcome.Result.Project.Name, ImportUnfinishedGroupIDs(outcome.Result.UnfinishedTaskGroups))
		if command.JSON() {
			command.Notify("legacy_task_groups", notice)
		} else {
			fmt.Fprintln(stderr, notice)
		}
	}
	if command.JSON() {
		return command.Result(outcome.Result)
	}
	out, _ := json.MarshalIndent(outcome.Result, "", "  ")
	fmt.Fprintln(stdout, string(out))
	return 0
}

func localizeImportError(err error) error {
	var canceled *api.Error
	if !errors.As(err, &canceled) || canceled.Code != api.CodeImportCanceled {
		return err
	}
	local := *canceled
	local.Message = config.Text("server.import_canceled", canceled.Message)
	return &local
}

type importInterrupt struct {
	ctx        context.Context
	signals    chan os.Signal
	cancel     context.CancelFunc
	offline    atomic.Bool
	uploadSent atomic.Bool
	hit        atomic.Bool
}

func watchImportInterrupt(parent context.Context, report *importReporter, signals chan os.Signal) *importInterrupt {
	ctx, cancel := context.WithCancel(parent)
	w := &importInterrupt{ctx: ctx, cancel: cancel, signals: signals}
	go func() {
		select {
		case <-signals:
		case <-ctx.Done():
			return
		}
		signal.Stop(signals)
		switch {
		case w.offline.Load() && report.PastCopy():
			report.Notice(config.Text("server.import_interrupt_finishing"))
		case w.offline.Load():
			report.Notice(config.Text("server.import_interrupt_cancelling"))
			w.hit.Store(true)
			cancel()
		default:
			w.hit.Store(true)
			cancel()
		}
	}()
	return w
}

func (w *importInterrupt) cancelled() bool { return w.hit.Load() }

func (w *importInterrupt) stop() { w.cancel() }

func importSource(from string) (string, error) {
	var path string
	var err error
	if from != "" {
		path, err = filepath.Abs(from)
	} else {
		path, err = board.BoardRoot()
	}
	if err != nil {
		return "", errors.New(config.Text("server.import_source_missing", err.Error()))
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return "", errors.New(config.Text("server.import_source_missing", path))
	}
	return path, nil
}

var importTarget = func() (string, error) {
	cfg, err := config.Load(true)
	if err != nil {
		return "", err
	}
	return config.ServerURL(cfg), nil
}

type importRun struct {
	logger     *slog.Logger
	report     func(api.ImportProgress)
	offline    *atomic.Bool
	uploadSent *atomic.Bool
}

var importOpen = Open

func importBoard(ctx context.Context, target, dir string, request api.ImportRequest, run importRun) (result api.ImportResult, online bool, err error) {
	s, err := importOpen(Options{DataDir: dir, Logger: run.logger, Version: version.String(), offlineImportProject: request.Project})
	if err == nil {
		defer s.Close()
		if run.offline != nil {
			run.offline.Store(true)
		}
		result, err = s.importV1Board(ctx, request, run.report)
		return result, false, err
	}
	if !errors.Is(err, ErrDataDirInUse) {
		return api.ImportResult{}, false, err
	}
	result, err = servicectl.Import(ctx, target, dir, request, run.report)
	return result, true, err
}
