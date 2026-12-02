package review

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

// openReviewStore returns the store of the board that holds the tasks of a
// review run; the commits are the range the run reviews. The client binds it
// to the server project of the checkout; tests bind it to a board directory.
var openReviewStore = openServerReviewStore

func openServerReviewStore(cfg *config.Config, cwd string, commits ...string) (reviewStore, error) {
	if err := remote.RequireBinding(cfg); err != nil {
		return nil, err
	}
	session, err := remote.Open(context.Background(), cfg, cwd)
	if err != nil {
		return nil, err
	}
	if session.Info.Remote != "" {
		for _, commit := range commits {
			if err := session.FetchCommit(context.Background(), cwd, commit); err != nil {
				return nil, err
			}
		}
	}
	return newRemoteReviewStore(session)
}

// runReview is the single review of `kander review`: one reviewer run over a delivery. args are
// the positional arguments. Every board-backed form goes through the server.
func runReview(options archiveOptions, args []string) (exitCode int) {
	applyUmask()
	config.BindEffectiveLanguage()
	resetJSONRun()
	// The command checked the arguments before the review started.
	agent, rest, _ := splitAgentArgs(args)
	if role, _ := parseReviewRole(rest[3]); role == combinedReviewRole {
		return runCombinedReview(options, agent, rest)
	}
	archiveRoot := ""
	var stores []reviewStore
	replay := false
	var existing board.ReviewRun
	if len(options.tasks) > 0 {
		cfg, loadErr := config.Effective(nil)
		if loadErr != nil {
			userError(loadErr.Error())
			return 2
		}
		store, err := openReviewStore(cfg, rest[0], rest[1], rest[2])
		if err != nil {
			userError(err.Error())
			return 2
		}
		archiveRoot = store.Root()
		stores = []reviewStore{store}
		unlock, old, exists, e := lockReviewRun(store, options.runID, options)
		if e != nil {
			userError(e.Error())
			return 2
		}
		defer func() {
			if e := unlock(); e != nil {
				exitCode = 2
				userError(e.Error())
			}
		}()
		replay = exists
		existing = old
	}
	role, ok := parseReviewRole(rest[3])
	if !ok || !admitReviewRole(role, archiveRoot, options, replay, existing, stores...) {
		userError(config.Text("review.unsupported_role", rest[3]))
		return 2
	}
	rest[3] = role
	pinRole := reviewerConfigRole(role)
	var pinning reviewPinning
	if len(options.tasks) > 0 {
		var err error
		pinning, err = boundReviewPinning(archiveRoot, options.tasks, pinRole, stores...)
		if err != nil {
			userError(err.Error())
			return 2
		}
	}
	scale := pinning.scale
	if scale == "" {
		scale = "large"
		if len(rest) >= 5 {
			scale = reviewScaleFromTask(rest[4])
		}
	}
	agent, agentSource, err := pinnedReviewer(pinning, pinRole, agent)
	if err != nil {
		userError(err.Error())
		return 2
	}
	if agent == "" {
		agent, err = reviewerFromConfig(pinRole, scale)
		if err != nil {
			userError(err.Error())
			return 1
		}
	}
	if len(options.tasks) > 0 {
		rest, err = hydrateIncremental(archiveRoot, options, rest, replay, stores...)
		if err != nil {
			userError(err.Error())
			return 2
		}
	}
	ctx, err := validateContextMode(agent, rest, replay, pinning.scale)
	if err == nil {
		ctx.resolved, err = applyReviewPin(&ctx, pinning, pinRole, agentSource, scale)
	}
	if err != nil {
		return setupFailure(err)
	}
	if len(options.tasks) > 0 {
		findingsSchema := board.FindingsSchemaReceiver
		if replay {
			findingsSchema = existing.FindingsSchema
		}
		fresh, e := archiveInvocation(&ctx, options, rest, archiveRoot, findingsSchema, stores...)
		if e != nil {
			userError(e.Error())
			return 2
		}
		if !fresh {
			return ctx.archive.recover()
		}
	}
	return executeInterruptible(ctx)
}

// executeInterruptible runs the reviewer of ctx and ends it like a timeout on SIGINT or SIGTERM.
func executeInterruptible(ctx reviewContext) int {
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(interrupt)
	return executeReview(ctx, interrupt)
}

// setupFailure reports an error found before the reviewer starts and returns its exit status.
func setupFailure(err error) int {
	var ge *gateError
	if errors.As(err, &ge) {
		if ge.message != "" {
			userError(ge.message)
		}
		return ge.code
	}
	userError(err.Error())
	return 2
}

// lockReviewRun locks runID and reads its run. An existing run must belong to the batch and
// members of this invocation and still hold the inputs a replay compares; the lock is released
// when it does not.
func lockReviewRun(store reviewStore, runID string, options archiveOptions) (func() error, board.ReviewRun, bool, error) {
	unlock, err := store.Lock(runID)
	if err != nil {
		return nil, board.ReviewRun{}, false, err
	}
	old, exists, err := store.Lookup(runID)
	if err == nil && exists && !sameReplayTarget(old, options) {
		err = errors.New(config.Text("review.archive_invalid", "run identity conflict"))
	}
	if err == nil && exists {
		// A compacted run lost the inputs a replay compares, so it is refused
		// before any authority, pin or Git check, and no reviewer starts.
		var compacted bool
		compacted, err = store.Compacted(runID)
		if err == nil && compacted {
			err = errors.New(config.Text("board.review_run_compacted", runID))
		}
	}
	if err != nil {
		return nil, board.ReviewRun{}, false, errors.Join(err, unlock())
	}
	return unlock, old, exists, nil
}
