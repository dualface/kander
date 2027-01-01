package review

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

const combinedReviewRole = config.CombinedReviewRole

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

func openBoundReviewStore(rest []string) (reviewStore, error) {
	cfg, err := config.Effective(nil)
	if err != nil {
		return nil, err
	}
	return openReviewStore(cfg, rest[0], rest[1], rest[2])
}

func releaseReviewLock(unlock func() error, exitCode *int) {
	if err := unlock(); err != nil {
		*exitCode = 2
		userError(err.Error())
	}
}

func runReview(cfg *config.Config, options archiveOptions, args []string) (exitCode int) {
	applyUmask()
	config.BindEffectiveLanguage()
	resetJSONRun()
	if command.IsStdinPath(options.requirementsFile) {
		if _, err := command.ReadInput(options.requirementsFile, command.MaxJSONInputBytes); err != nil {
			userError(err.Error())
			return 2
		}
	}
	if command.IsStdinPath(options.advanceFile) {
		if _, err := command.ReadInput(options.advanceFile, command.MaxJSONInputBytes); err != nil {
			userError(err.Error())
			return 2
		}
	}
	agent, rest, _ := splitAgentArgs(args)
	if role, _ := parseReviewRole(rest[3]); role == combinedReviewRole {
		if options.cardContext || options.advanceReason != "" {
			userError(config.Text("review.combined_short_forms_refused"))
			return 2
		}
		return runCombinedReview(options, agent, rest)
	}
	archiveRoot := ""
	var stores []reviewStore
	replay := false
	var existing board.ReviewRun
	if len(options.tasks) > 0 {
		store, err := openBoundReviewStore(rest)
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
		defer releaseReviewLock(unlock, &exitCode)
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
	if options.cardContext {
		path, remove, err := writeCardContext(stores[0], options)
		if err != nil {
			userError(err.Error())
			return 2
		}
		defer remove()
		rest[4] = path
	}
	if len(options.tasks) == 1 {
		args, err := options.handoffArguments(stores[0], rest, &pinning)
		if err != nil {
			userError(err.Error())
			return 2
		}
		rest = args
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
	combinedScale := cmp.Or(pinning.cardScale, scale)
	settingsRole := config.ReviewSettingsRole(cfg, combinedScale, role)
	if settingsRole == combinedReviewRole {
		scale = combinedScale
	}
	if options.previousID != "" && len(options.tasks) > 0 {
		var previousReviewer board.ResolvedItem
		rest, previousReviewer, err = hydrateIncremental(archiveRoot, options, rest, replay, stores...)
		if err != nil {
			userError(err.Error())
			return 2
		}
		if agent == "" && settingsRole == combinedReviewRole {
			agent, agentSource = previousReviewer.Value, previousReviewer.Source
		}
	}
	if agent == "" {
		agent, err = reviewerFromConfig(reviewerConfigRole(settingsRole), scale)
		if err != nil {
			userError(err.Error())
			return 1
		}
	}
	ctx, err := validateContextWithSettings(agent, rest, replay, scale, settingsRole)
	if err == nil {
		if options.cumulative {
			ctx.taskSpec = "handoff"
		}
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

func executeInterruptible(ctx reviewContext) int {
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(interrupt)
	return executeReview(ctx, interrupt)
}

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

func parseReviewRole(roleInput string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(roleInput)) {
	case "pmqa":
		return "PMQA", true
	case "pmqa+security":
		return combinedReviewRole, true
	case "security":
		return "Security", true
	case "pm":
		return "PM", true
	case "qa":
		return "QA", true
	case "csa", "codesecurityanalyst":
		return "CSA", true
	case "hacker":
		return "Hacker", true
	default:
		return "", false
	}
}

func currentReviewRole(role string) bool {
	return role == "PMQA" || role == "Security"
}

func reviewerConfigRole(role string) string { return board.PinRole(role) }

func admitReviewRole(role string, root string, options archiveOptions, replay bool, existing board.ReviewRun, stores ...reviewStore) bool {
	if currentReviewRole(role) {
		return true
	}
	if replay && existing.Role == role {
		return true
	}
	if root == "" || options.batchID == "" {
		return false
	}
	batch, err := selectedReviewStore(root, stores).Batch(options.batchID)
	if err != nil {
		return false
	}
	return batch.Requirements[role] == "required"
}
