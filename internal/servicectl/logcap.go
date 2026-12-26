package servicectl

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// LogCap is the size above which a process trims its own log,
// and the size the trim keeps.
const LogCap = 64 << 20

// LogCapInterval is how often a serving process checks the size of its own
// log.
const LogCapInterval = time.Hour

// LogWriter writes the log lines of a process to its log file one at a time,
// so a trim of that file can hold them back while it moves the kept tail.
type LogWriter struct {
	mu   sync.Mutex
	file *os.File
}

// NewLogWriter writes to file.
func NewLogWriter(file *os.File) *LogWriter { return &LogWriter{file: file} }

// Stderr is the writer of the server's log lines on stderr. A trim of
// <data>/server.log, an online gc or the size cap, holds its lines back while
// stderr is that file.
var Stderr = NewLogWriter(os.Stderr)

func (w *LogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Write(p)
}

// writes reports whether w writes the named log (server.log by default).
func (w *LogWriter) writes(dataDir string, names ...string) (bool, error) {
	if w == nil {
		return false, nil
	}
	return WritesLog(dataDir, w.file, names...)
}

// hold runs step with no line written meanwhile and then moves the write
// offset to the end of the file. A descriptor opened without O_APPEND, as a
// shell's plain 2> redirection, keeps its offset across a truncation through
// another handle; without the move its next line would leave a hole of zero
// bytes and grow the file back.
func (w *LogWriter) hold(step func() error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	err := step()
	if _, seekErr := w.file.Seek(0, io.SeekEnd); err == nil {
		err = seekErr
	}
	return err
}

// LogCapper trims <DataDir>/<Name> to Limit bytes while Log writes to that
// file. Detached and service starts point stderr at it. A process whose log
// goes anywhere else, a terminal or a file the user chose, trims
// nothing, so the decision follows the file the process actually writes to and
// not the arguments it was started with.
type LogCapper struct {
	DataDir string
	// Name and Label default to server.log and server. Name must be a base filename.
	Name  string
	Label string
	// Log writes the process's log lines, normally Stderr.
	Log *LogWriter
	// Limit and Interval default to LogCap and LogCapInterval.
	Limit    int64
	Interval time.Duration
	Logger   *slog.Logger
}

// Run checks at once and then every interval until ctx ends. A trim shares
// TrimLog's process lock with an online gc, so the two never interleave.
func (c LogCapper) Run(ctx context.Context) {
	limit, interval := c.Limit, c.Interval
	if limit <= 0 {
		limit = LogCap
	}
	if interval <= 0 {
		interval = LogCapInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		c.check(limit)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// check trims the log once when it is the process log and above limit.
func (c LogCapper) check(limit int64) {
	own, err := c.Log.writes(c.DataDir, c.Name)
	if err != nil {
		c.Logger.Warn(cmp.Or(c.Label, "server")+" log size check", "error", err)
		return
	}
	if !own {
		return
	}
	trim, err := trimNamedLog(logFile{c.DataDir, cmp.Or(c.Name, LogName)}, limit, false, c.Log)
	if err != nil {
		c.Logger.Error(cmp.Or(c.Label, "server")+" log trim failed", "path", trim.Path, "error", err)
		return
	}
	if trim.Bytes > 0 || trim.Recovered > 0 {
		c.Logger.Info(cmp.Or(c.Label, "server")+" log trimmed", "path", trim.Path, "size", trim.Size, "archived_bytes", trim.Bytes, "recovered_bytes", trim.Recovered, "archive", cmp.Or(c.Name, LogName)+".1.gz")
	}
}

// WritesLog reports whether log is the named file in dataDir (server.log by
// default), comparing device and inode on POSIX, volume and file index on
// Windows. A missing file or a symbolic link is not the log.
func WritesLog(dataDir string, log *os.File, names ...string) (bool, error) {
	name := LogName
	if len(names) > 0 {
		name = cmp.Or(names[0], LogName)
	}
	if filepath.Base(name) != name {
		return false, fmt.Errorf("invalid log filename %q", name)
	}
	if log == nil {
		return false, nil
	}
	written, err := log.Stat()
	if err != nil {
		return false, err
	}
	named, err := os.Lstat(filepath.Join(dataDir, name))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return named.Mode().IsRegular() && os.SameFile(written, named), nil
}
