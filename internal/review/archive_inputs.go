package review

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const cardContextArgument = "--card-context"

func (f archiveFlags) positionals(args []string) []string {
	if !f.cardContext {
		return args
	}
	at := 4
	if _, rest, err := splitAgentArgs(args); err == nil {
		at += len(args) - len(rest)
	}
	if at > len(args) {
		return args
	}
	return slices.Insert(slices.Clone(args), at, cardContextArgument)
}

func writeCardContext(store reviewStore, options archiveOptions) (path string, remove func(), err error) {
	text, err := cardContextText(store, options)
	if err != nil {
		return "", nil, err
	}
	directory, err := os.MkdirTemp("", "kander-card-context-")
	if err != nil {
		return "", nil, err
	}
	remove = func() { _ = os.RemoveAll(directory) }
	path = filepath.Join(directory, "spec.md")
	if err := fs.WriteTextAtomic(directory, path, text, false); err != nil {
		remove()
		return "", nil, err
	}
	return path, remove, nil
}

func cardContextText(store reviewStore, options archiveOptions) (string, error) {
	card, err := store.Snapshot(options.tasks[0])
	if err != nil {
		return "", err
	}
	batch, err := store.Batch(options.batchID)
	if err != nil {
		return "", err
	}
	frozen := batch.TaskContextHash
	if frozen == "" || board.ReviewDigest(taskContextBytes(card.Text, frozen)) == frozen {
		return card.Text, nil
	}
	indexes, err := board.ParseReviewIndexes(card.Text)
	if err != nil {
		return "", err
	}
	for _, index := range indexes {
		if index.BatchID != options.batchID {
			continue
		}
		data, err := store.Input(index.RunID, "task-context.md")
		if err != nil {
			return "", err
		}
		if board.ReviewDigest(data) == frozen {
			return string(data), nil
		}
	}
	return "", newGate(2, "review.card_context_unavailable", options.batchID)
}

func deriveReviewAdvance(ctx reviewContext, store reviewStore, options archiveOptions) (*board.ReviewAdvance, error) {
	batch, err := store.Batch(options.batchID)
	if err != nil {
		return nil, err
	}
	if len(batch.TaskIDs) != 1 {
		return nil, newGate(2, "review.advance_reason_multi_card", options.batchID)
	}
	for _, recorded := range batch.Advances {
		if recorded.Target == ctx.commit && recorded.Reason == options.advanceReason {
			return &recorded, nil
		}
	}
	revisions := batch.TargetCommit + ".." + ctx.commit
	commits, err := gitRevisions(ctx.root, revisions)
	if err != nil {
		return nil, err
	}
	card, err := store.Snapshot(batch.TaskIDs[0])
	if err != nil {
		return nil, err
	}
	outside, err := outsideCommits(ctx.root, revisions, card.Text)
	if err != nil {
		return nil, err
	}
	if len(outside) > 0 {
		return nil, newGate(2, "review.advance_reason_foreign", strings.Join(outside, ", "))
	}
	advance := &board.ReviewAdvance{PreviousTarget: batch.TargetCommit, Target: ctx.commit, Reason: options.advanceReason, Deliveries: map[string]string{}}
	for _, commit := range commits {
		advance.Deliveries[commit] = batch.TaskIDs[0]
	}
	return advance, nil
}

func outsideCommits(root, revisions, cardText string) ([]string, error) {
	branch, err := board.IntegrationTargetOf(cardText)
	if err != nil {
		return nil, err
	}
	if branch == "" {
		cfg, err := config.Load(true)
		if err != nil {
			return nil, err
		}
		branch = config.MainlineBranch(cfg)
	}
	identity, err := gitText(root, "var", "GIT_AUTHOR_IDENT")
	if err != nil {
		return nil, err
	}
	start, end := strings.LastIndex(identity, "<"), strings.LastIndex(identity, ">")
	if start < 0 || end < start {
		return nil, archiveError("git author identity required")
	}
	arguments := []string{"log", "--format=%H %ae", revisions, "--not", "--glob=refs/remotes/*/" + branch}
	local := "refs/heads/" + branch
	if _, _, code, err := gitCommand([]string{"show-ref", "--verify", "--quiet", local}, root, ""); err != nil {
		return nil, err
	} else if code == 0 {
		arguments = append(arguments, local)
	}
	own, err := gitText(root, arguments...)
	if err != nil {
		return nil, err
	}
	outside, err := gitRevisions(root, revisions)
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(own) {
		if commit, email, _ := strings.Cut(strings.TrimSpace(line), " "); email == identity[start+1:end] {
			outside = slices.DeleteFunc(outside, func(other string) bool { return other == commit })
		}
	}
	return outside, nil
}

func gitRevisions(root, revisions string) ([]string, error) {
	output, err := gitText(root, "rev-list", revisions)
	return strings.Fields(output), err
}

func gitText(root string, arguments ...string) (string, error) {
	output, detail, code, err := gitCommand(arguments, root, "")
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", archiveError("git " + arguments[0] + ": " + strings.TrimSpace(detail))
	}
	return output, nil
}
