package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

const (
	deliveryStatsProtocol   = 9
	deliveryStatsNoticeCode = "review_delivery_stats"
	deliveryStatsWaitDelay  = 2 * time.Second
)

var (
	deliveryStatsStdoutLimit    int64 = 16 << 20
	deliveryStatsStderrLimit    int64 = 64 << 10
	deliveryStatsBudget               = 30 * time.Second
	errDeliveryStatsOutputLimit       = errors.New("git output limit exceeded")
	errDeliveryStatsTimeout           = errors.New("git command deadline exceeded")
)

type deliveryStatsGitExec func(ctx context.Context, cwd string, env []string, stdin []byte, args ...string) (stdout, stderr []byte, code int, err error)

var runDeliveryStatsGit deliveryStatsGitExec = defaultDeliveryStatsGitExec

func defaultDeliveryStatsGitExec(ctx context.Context, cwd string, env []string, stdin []byte, args ...string) ([]byte, []byte, int, error) {
	path, err := exec.LookPath("git")
	if err != nil {
		return nil, nil, 0, err
	}
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, path, args...)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.WaitDelay = deliveryStatsWaitDelay
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	stdout := &deliveryStatsLimitedBuffer{limit: deliveryStatsStdoutLimit, cancel: cancel}
	stderr := &deliveryStatsLimitedBuffer{limit: deliveryStatsStderrLimit, cancel: cancel}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	runErr := cmd.Run()
	if stdout.overflowed || stderr.overflowed {
		return stdout.Bytes(), stderr.Bytes(), 0, errDeliveryStatsOutputLimit
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return stdout.Bytes(), stderr.Bytes(), 0, errDeliveryStatsTimeout
	}
	if runErr == nil {
		return stdout.Bytes(), stderr.Bytes(), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return stdout.Bytes(), stderr.Bytes(), exitErr.ExitCode(), nil
	}
	return stdout.Bytes(), stderr.Bytes(), 0, runErr
}

type deliveryStatsLimitedBuffer struct {
	limit      int64
	buffer     bytes.Buffer
	overflowed bool
	cancel     context.CancelFunc
}

func (b *deliveryStatsLimitedBuffer) Write(data []byte) (int, error) {
	remaining := b.limit - int64(b.buffer.Len())
	if remaining <= 0 {
		b.overflowed = true
		b.cancel()
		return 0, errDeliveryStatsOutputLimit
	}
	if int64(len(data)) > remaining {
		written, err := b.buffer.Write(data[:remaining])
		if err != nil {
			return written, err
		}
		b.overflowed = true
		b.cancel()
		return written, errDeliveryStatsOutputLimit
	}
	return b.buffer.Write(data)
}

func (b *deliveryStatsLimitedBuffer) Bytes() []byte { return b.buffer.Bytes() }

func deliveryStatsGitEnv(extra ...string) []string {
	override := make(map[string]bool, len(extra)+8)
	for _, key := range []string{
		"GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT", "GIT_NO_LAZY_FETCH", "GIT_ATTR_NOSYSTEM",
		"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE",
	} {
		override[key] = true
	}
	for _, kv := range extra {
		key, _, _ := strings.Cut(kv, "=")
		override[strings.ToUpper(key)] = true
	}
	base := os.Environ()
	env := make([]string, 0, len(base)+8+len(extra))
	for _, kv := range base {
		key, _, _ := strings.Cut(kv, "=")
		if override[strings.ToUpper(key)] {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_ATTR_NOSYSTEM=1",
		"LC_ALL=C",
		"LANG=C",
	)
	return append(env, extra...)
}

func isFullCommitSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func firstNonEmptyLine(data []byte) string {
	for line := range strings.SplitSeq(string(data), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func gitFailureReason(cmd string, stderr []byte, code int, err error) error {
	if err != nil {
		return err
	}
	if line := firstNonEmptyLine(stderr); line != "" {
		return fmt.Errorf("%s: %s", cmd, line)
	}
	return fmt.Errorf("%s exited with code %d", cmd, code)
}

type numstatEntry struct {
	path    string
	added   uint64
	deleted uint64
}

func parseNumstatZ(data []byte) ([]numstatEntry, error) {
	if len(data) == 0 {
		return nil, nil
	}
	if data[len(data)-1] != 0 {
		return nil, errors.New("unterminated git diff --numstat -z output")
	}
	tokens := bytes.Split(data[:len(data)-1], []byte{0})
	entries := make([]numstatEntry, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		line := string(tokens[i])
		addedStr, rest, ok := strings.Cut(line, "\t")
		if !ok {
			return nil, fmt.Errorf("malformed numstat record %q", line)
		}
		deletedStr, pathPart, ok := strings.Cut(rest, "\t")
		if !ok {
			return nil, fmt.Errorf("malformed numstat record %q", line)
		}
		var added, deleted uint64
		if addedStr == "-" || deletedStr == "-" {
			if addedStr != "-" || deletedStr != "-" {
				return nil, fmt.Errorf("malformed binary numstat counts in %q", line)
			}
		} else {
			var err error
			if added, err = strconv.ParseUint(addedStr, 10, 64); err != nil {
				return nil, fmt.Errorf("invalid added line count %q", addedStr)
			}
			if deleted, err = strconv.ParseUint(deletedStr, 10, 64); err != nil {
				return nil, fmt.Errorf("invalid deleted line count %q", deletedStr)
			}
		}
		path := pathPart
		if path == "" {
			if i+2 >= len(tokens) {
				return nil, errors.New("truncated rename record in git diff --numstat -z output")
			}
			// Rename/copy records carry two NUL-terminated paths: old then new.
			path = string(tokens[i+2])
			i += 2
			if path == "" {
				return nil, errors.New("empty destination path in git diff --numstat -z output")
			}
		}
		entries = append(entries, numstatEntry{path: path, added: added, deleted: deleted})
	}
	return entries, nil
}

func parseCheckAttrZ(data []byte, paths []string) ([]bool, error) {
	if len(data) == 0 || data[len(data)-1] != 0 {
		return nil, errors.New("unterminated git check-attr -z output")
	}
	tokens := bytes.Split(data[:len(data)-1], []byte{0})
	if len(tokens) != len(paths)*3 {
		return nil, fmt.Errorf("git check-attr returned %d fields for %d paths", len(tokens), len(paths))
	}
	generated := make([]bool, len(paths))
	for i, wantPath := range paths {
		gotPath := string(tokens[i*3])
		attr := string(tokens[i*3+1])
		value := string(tokens[i*3+2])
		if gotPath != wantPath || attr != "linguist-generated" {
			return nil, fmt.Errorf("unexpected git check-attr record (%q, %q) for %q", gotPath, attr, wantPath)
		}
		generated[i] = value == "set" || value == "true"
	}
	return generated, nil
}

func checkGeneratedAttributes(ctx context.Context, cwd, target string, paths []string) ([]bool, error) {
	var stdin bytes.Buffer
	for _, p := range paths {
		stdin.WriteString(p)
		stdin.WriteByte(0)
	}
	stdout, stderr, code, err := runDeliveryStatsGit(
		ctx, cwd, deliveryStatsGitEnv(), stdin.Bytes(),
		"-c", "core.attributesFile=",
		"check-attr", "--source="+target+"^{tree}", "--stdin", "-z", "linguist-generated",
	)
	if err == nil && code == 129 {
		return checkGeneratedAttributesFallback(ctx, cwd, target, stdin.Bytes(), paths)
	}
	if err != nil || code != 0 {
		return nil, gitFailureReason("git check-attr", stderr, code, err)
	}
	return parseCheckAttrZ(stdout, paths)
}

func checkGeneratedAttributesFallback(ctx context.Context, cwd, target string, stdin []byte, paths []string) ([]bool, error) {
	tmpDir, err := os.MkdirTemp("", "kander-delivery-stats-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	indexEnv := deliveryStatsGitEnv("GIT_INDEX_FILE=" + filepath.Join(tmpDir, "index"))
	_, stderr, code, err := runDeliveryStatsGit(ctx, cwd, indexEnv, nil, "read-tree", target)
	if err != nil || code != 0 {
		return nil, gitFailureReason("git read-tree", stderr, code, err)
	}
	stdout, stderr, code, err := runDeliveryStatsGit(
		ctx, cwd, indexEnv, stdin,
		"-c", "core.attributesFile=",
		"check-attr", "--cached", "--stdin", "-z", "linguist-generated",
	)
	if err != nil || code != 0 {
		return nil, gitFailureReason("git check-attr --cached", stderr, code, err)
	}
	return parseCheckAttrZ(stdout, paths)
}

func measureDeliveryStats(ctx context.Context, cwd, base, target string) (board.ReviewDeliveryStats, error) {
	if !isFullCommitSHA(base) || !isFullCommitSHA(target) {
		return board.ReviewDeliveryStats{}, errors.New("measurement range requires full commit SHAs")
	}
	stdout, stderr, code, err := runDeliveryStatsGit(
		ctx, cwd, deliveryStatsGitEnv(), nil,
		"diff", "--numstat", "-z", "-M", "--no-color", "--no-ext-diff", "--no-textconv",
		base, target, "--",
	)
	if err != nil || code != 0 {
		return board.ReviewDeliveryStats{}, gitFailureReason("git diff", stderr, code, err)
	}
	entries, err := parseNumstatZ(stdout)
	if err != nil {
		return board.ReviewDeliveryStats{}, err
	}
	stats := board.ReviewDeliveryStats{
		Schema:       1,
		Base:         base,
		Target:       target,
		ChangedFiles: uint64(len(entries)),
	}
	nonMarkdown := make([]numstatEntry, 0, len(entries))
	nonMarkdownPaths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasSuffix(entry.path, ".md") {
			stats.MarkdownFiles++
			continue
		}
		nonMarkdown = append(nonMarkdown, entry)
		nonMarkdownPaths = append(nonMarkdownPaths, entry.path)
	}
	if len(nonMarkdown) == 0 {
		return stats, nil
	}
	generated, err := checkGeneratedAttributes(ctx, cwd, target, nonMarkdownPaths)
	if err != nil {
		return board.ReviewDeliveryStats{}, err
	}
	for i, entry := range nonMarkdown {
		if generated[i] {
			stats.GeneratedFiles++
			continue
		}
		stats.CountedFiles++
		stats.AddedLines += entry.added
		stats.DeletedLines += entry.deleted
	}
	return stats, nil
}

func attachPlanDeliveryStats(ctx context.Context, cwd string, p *board.ReviewPlan, supported bool) {
	hasGit := false
	for i := range p.Batches {
		p.Batches[i].DeliveryStats = nil
		if board.ReviewNeedsGit(p.Batches[i]) {
			hasGit = true
		}
	}
	if !hasGit {
		return
	}
	if !supported {
		command.Notify(deliveryStatsNoticeCode, config.Text("review.delivery_stats_server_old"))
		return
	}
	measureCtx, cancel := context.WithTimeout(ctx, deliveryStatsBudget)
	defer cancel()
	rangeBase := p.Batches[0].Base
	for i := range p.Batches {
		if !board.ReviewNeedsGit(p.Batches[i]) {
			continue
		}
		stats, err := measureDeliveryStats(measureCtx, cwd, rangeBase, p.Batches[i].TargetCommit)
		if err != nil {
			command.Notify(deliveryStatsNoticeCode, config.Text("review.delivery_stats_unmeasured", p.Batches[i].BatchID, err.Error()))
			continue
		}
		p.Batches[i].DeliveryStats = &stats
	}
}

func attachExtensionDeliveryStats(ctx context.Context, cwd string, plan board.ReviewPlan, x *board.ReviewPlanExtension, supported bool) {
	if x.Batch == nil {
		return
	}
	x.Batch.DeliveryStats = nil
	if !board.ReviewNeedsGit(*x.Batch) {
		return
	}
	if !supported {
		command.Notify(deliveryStatsNoticeCode, config.Text("review.delivery_stats_server_old"))
		return
	}
	measureCtx, cancel := context.WithTimeout(ctx, deliveryStatsBudget)
	defer cancel()
	rangeBase := ""
	if len(plan.Batches) > 0 {
		rangeBase = plan.Batches[0].Base
	}
	stats, err := measureDeliveryStats(measureCtx, cwd, rangeBase, x.Batch.TargetCommit)
	if err != nil {
		command.Notify(deliveryStatsNoticeCode, config.Text("review.delivery_stats_unmeasured", x.Batch.BatchID, err.Error()))
		return
	}
	x.Batch.DeliveryStats = &stats
}

func readPlanArchiveJSON(path string, value *board.ReviewPlan) error {
	return readArchiveJSONWithoutDeliveryStats(path, true, value)
}

func readExtensionArchiveJSON(path string, value *board.ReviewPlanExtension) error {
	return readArchiveJSONWithoutDeliveryStats(path, false, value)
}

// readArchiveJSONWithoutDeliveryStats strips any caller-supplied delivery_stats
// before strict decoding so malformed input values are replaced by client
// measurement instead of failing JSON unmarshaling.
func readArchiveJSONWithoutDeliveryStats(path string, isPlan bool, value any) error {
	if !filepath.IsAbs(path) {
		return archiveError("absolute JSON file path required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Preserve duplicate-key rejection on the original file before decoding
	// into map[string]any, which would otherwise fold duplicate keys such as
	// repeated "seal" fields.
	if err := board.ValidateUniqueReviewJSON(data); err != nil {
		return err
	}
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&root); err == nil && root != nil {
		if isPlan {
			if batches, ok := root["batches"].([]any); ok {
				for _, item := range batches {
					if batch, ok := item.(map[string]any); ok {
						delete(batch, "delivery_stats")
					}
				}
			}
		} else if batch, ok := root["batch"].(map[string]any); ok {
			delete(batch, "delivery_stats")
		}
		var trailing any
		if errors.Is(dec.Decode(&trailing), io.EOF) {
			if cleaned, err := json.Marshal(root); err == nil {
				data = cleaned
			}
		}
	}
	return board.DecodeReviewJSON(data, value)
}
