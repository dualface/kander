package review

import (
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

// combinedReviewRole is the role of a combined review: one reviewer invocation that
// covers PMQA and Security and is recorded as one run of each role.
const combinedReviewRole = config.CombinedReviewRole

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
