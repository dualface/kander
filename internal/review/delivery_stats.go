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
	"github.com/dualface/kander/v2/internal/process"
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
	res, err := process.RunBounded(ctx, process.BoundedCommand{
		Dir:         cwd,
		Name:        path,
		Args:        args,
		Env:         env,
		Stdin:       stdin,
		StdoutLimit: deliveryStatsStdoutLimit,
		StderrLimit: deliveryStatsStderrLimit,
		WaitDelay:   deliveryStatsWaitDelay,
	})
	if errors.Is(err, process.ErrBoundedOutputLimit) {
		return res.Stdout, res.Stderr, 0, errDeliveryStatsOutputLimit
	}
	if errors.Is(err, process.ErrBoundedTimeout) {
		return res.Stdout, res.Stderr, 0, errDeliveryStatsTimeout
	}
	if err != nil {
		return res.Stdout, res.Stderr, 0, err
	}
	return res.Stdout, res.Stderr, res.ExitCode, nil
}

func deliveryStatsGitEnv(extra ...string) []string {
	args := make([]string, 0, 1+len(extra))
	args = append(args, "GIT_ATTR_NOSYSTEM=1")
	args = append(args, extra...)
	return process.GitDeterministicEnv(os.Environ(), args...)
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
	tmpDir, err := process.CreateChildTempDir("kander-delivery-stats-")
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

func attachBatchDeliveryStats(ctx context.Context, cwd, rangeBase string, batches []*board.ReviewPlanBatch, supported bool) {
	hasGit := false
	for _, batch := range batches {
		batch.DeliveryStats = nil
		if board.ReviewNeedsGit(*batch) {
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
	for _, batch := range batches {
		if !board.ReviewNeedsGit(*batch) {
			continue
		}
		stats, err := measureDeliveryStats(measureCtx, cwd, rangeBase, batch.TargetCommit)
		if err != nil {
			command.Notify(deliveryStatsNoticeCode, config.Text("review.delivery_stats_unmeasured", batch.BatchID, err.Error()))
			continue
		}
		batch.DeliveryStats = &stats
	}
}

func attachPlanDeliveryStats(ctx context.Context, cwd string, p *board.ReviewPlan, supported bool) {
	if len(p.Batches) == 0 {
		return
	}
	batches := make([]*board.ReviewPlanBatch, len(p.Batches))
	for i := range p.Batches {
		batches[i] = &p.Batches[i]
	}
	attachBatchDeliveryStats(ctx, cwd, p.Batches[0].Base, batches, supported)
}

func attachExtensionDeliveryStats(ctx context.Context, cwd string, plan board.ReviewPlan, x *board.ReviewPlanExtension, supported bool) {
	if x.Batch == nil {
		return
	}
	rangeBase := ""
	if len(plan.Batches) > 0 {
		rangeBase = plan.Batches[0].Base
	}
	attachBatchDeliveryStats(ctx, cwd, rangeBase, []*board.ReviewPlanBatch{x.Batch}, supported)
}

func readPlanArchiveJSON(path string, value *board.ReviewPlan) error {
	if err := readArchiveJSONWithoutDeliveryStats(path, true, value); err != nil {
		return err
	}
	if len(value.TaskIDs) != 1 {
		return newGate(2, "review.single_task_required")
	}
	for _, batch := range value.Batches {
		if len(batch.TaskIDs) != 1 || batch.TaskIDs[0] != value.TaskIDs[0] {
			return newGate(2, "review.batch_task_mismatch")
		}
	}
	return nil
}

func readExtensionArchiveJSON(path string, value *board.ReviewPlanExtension) error {
	if err := readArchiveJSONWithoutDeliveryStats(path, false, value); err != nil {
		return err
	}
	if value.Batch != nil && len(value.Batch.TaskIDs) != 1 || value.ReleaseObligation != nil && len(value.ReleaseObligation.TaskIDs) != 1 {
		return newGate(2, "review.single_task_required")
	}
	return nil
}

func readArchiveJSONWithoutDeliveryStats(path string, isPlan bool, value any) error {
	if !command.IsStdinPath(path) && !filepath.IsAbs(path) {
		return archiveError("absolute JSON file path required")
	}
	data, err := command.ReadInput(path, command.MaxJSONInputBytes)
	if err != nil {
		return err
	}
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
