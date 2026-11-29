package domain

import (
	"net/url"
	"strconv"
)

// ReviewMatchesPublishedID joins the REST review id recorded by native reviewers
// to a provider summary without changing the summary's durable GraphQL node key.
func ReviewMatchesPublishedID(publishedID, summaryID, summaryURL string) bool {
	if publishedID == "" {
		return false
	}
	if publishedID == summaryID {
		return true
	}
	id, err := strconv.ParseUint(publishedID, 10, 64)
	if err != nil || id == 0 {
		return false
	}
	u, err := url.Parse(summaryURL)
	return err == nil && u.Fragment == "pullrequestreview-"+strconv.FormatUint(id, 10)
}

// ReviewFeedbackGuidance belongs to the daemon's complete feedback delivery,
// not a second orchestrator request queued behind the lead's active turn.
const ReviewFeedbackGuidance = "Address the entire feedback set, including any feedback received while working. Reproduce required findings, fix them, run the affected checks, push, and reply to and resolve addressed threads with evidence. Before requesting another review, reconcile ALL outstanding actionable feedback on this PR; do not treat completion of one finding as completion of the review. The daemon blocks re-review while feedback remains outstanding. If a finding needs a human decision, report that blocker instead of resolving it without addressing it. Continue the authorized workflow; this message does not authorize merging."
