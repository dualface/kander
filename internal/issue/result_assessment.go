package issue

import assessment "github.com/dualface/kander/v2/internal/statemachine/issueassessment"

func assessmentAccepts(event assessment.Event) bool {
	_, ok := assessment.Step(assessment.State{}, event, assessment.Params{})
	return ok
}

// The POST reply and a later inspection identify the same publication by the
// same evidence. The nonce is part of the exact body persisted before sending.
func matchesPublication(comment ResultComment, record *ResultRecord) bool {
	return assessmentAccepts(assessment.Comment{
		PositiveId: comment.ID > 0, SameAuthor: comment.AuthorID == record.ActorID, SameBody: comment.Body == record.Body,
	})
}

func knownOutcome(value string) bool {
	return assessmentAccepts(assessment.KnownOutcome{Met: value == "met", Unmet: value == "unmet", Unknown: value == "unknown"})
}

func publishedEvidence(record *ResultRecord, version string) bool {
	return record != nil && assessmentAccepts(assessment.PublishedEvidence{
		Published: record.Status == "published", Equivalent: record.Status == "equivalent", SameEvidence: record.EvidenceVersion == version,
	})
}
