package domain

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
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

// ErrReviewFeedbackPanelPending keeps lifecycle unacknowledged while a native
// panel runs, without requesting an extra provider snapshot.
var ErrReviewFeedbackPanelPending = errors.New("review feedback is pending panel completion")

// ErrReviewFeedbackSnapshotPending asks the observer for another complete review
// fetch before lifecycle can acknowledge the current observation.
var ErrReviewFeedbackSnapshotPending = errors.New("review feedback snapshot is pending a complete provider observation")

// ErrReviewFeedbackDeliveryBlocked means the saved delivery cannot safely be
// retried under another handle. A person must reconcile the provider outcome.
var ErrReviewFeedbackDeliveryBlocked = errors.New("review feedback delivery requires human intervention")

// ReviewFeedbackItem excludes moving display anchors from delivery identity.
type ReviewFeedbackItem struct{ Kind, ID, ThreadID, ReviewID, Body string }

// Key hashes the feedback identity and body for content-aware acceptance.
func (i ReviewFeedbackItem) Key() string {
	raw, _ := json.Marshal(i)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// Identity hashes the stable feedback fields without its editable body.
func (i ReviewFeedbackItem) Identity() string {
	i.Body = ""
	return i.Key()
}

// ReviewFeedbackDeliveryState is part of the PR's durable reaction payload.
// Acceptance tracks content; blockers track identities even if the body changes.
type ReviewFeedbackDeliveryState struct {
	Accepted map[string]bool                `json:"accepted,omitempty"`
	Blocked  map[string]string              `json:"blocked,omitempty"`
	Pending  map[string]ReviewFeedbackBatch `json:"pending,omitempty"`
}

// Blocker returns the first saved delivery blocker for the supplied feedback identities.
func (s ReviewFeedbackDeliveryState) Blocker(items []ReviewFeedbackItem) string {
	for _, item := range items {
		if reason := s.Blocked[item.Identity()]; reason != "" {
			return reason
		}
	}
	return ""
}

// WithoutPRAuthorReviewReplies drops the PR author's replies in review threads.
// The worker uses the author's account, so a reply by the author is the
// worker answering feedback (or the author answering it), not feedback for
// the worker. A thread the author starts is kept: that is the author
// reviewing their own PR, which the worker should act on. Comments arrive
// oldest first, so a thread's first comment is its root.
func WithoutPRAuthorReviewReplies(comments []PullRequestComment, prAuthor string) []PullRequestComment {
	author := normalizeCommentAuthor(prAuthor)
	if author == "" {
		return comments
	}
	seenThread := make(map[string]bool, len(comments))
	out := make([]PullRequestComment, 0, len(comments))
	for _, comment := range comments {
		thread := strings.TrimSpace(comment.ThreadID)
		reply := thread != "" && seenThread[thread]
		if thread != "" {
			seenThread[thread] = true
		}
		if reply && normalizeCommentAuthor(comment.Author) == author {
			continue
		}
		out = append(out, comment)
	}
	return out
}

// normalizeCommentAuthor compares logins as GitHub does: case-insensitive,
// with a leading "@" ignored. "[bot]" stays, so an app named after the
// author is still a different author.
func normalizeCommentAuthor(login string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(login), "@"))
}

// StoredReviewFeedback uses the same actionable-comment and author-reply policy
// as delivery. The excluded flag preserves each finding's saved injection policy.
func StoredReviewFeedback(author string, decision ReviewDecision, comments []PullRequestComment, reviews []PullRequestReview) (items []ReviewFeedbackItem, excluded bool) {
	for _, c := range WithoutPRAuthorReviewReplies(comments, author) {
		if !IsActionableReviewComment(c.Resolved, c.IsBot, c.File, c.Line) {
			continue
		}
		excluded = excluded || !c.AutoInjectReview
		items = append(items, ReviewFeedbackItem{Kind: "comment", ID: c.ID, ThreadID: c.ThreadID, ReviewID: c.ReviewID, Body: c.Body})
	}
	if decision == ReviewChangesRequest {
		for _, r := range reviews {
			if r.State != ReviewChangesRequest {
				continue
			}
			excluded = excluded || !r.AutoInjectReview
			items = append(items, ReviewFeedbackItem{Kind: "review", ID: r.ID, Body: r.Body})
		}
	}
	return items, excluded
}

// ReviewFeedbackBatch retains membership until the reserved receipt is settled.
// A resolution or edit cannot silently replace an unconfirmed receipt handle.
type ReviewFeedbackBatch struct {
	Signature string               `json:"signature"`
	Items     []ReviewFeedbackItem `json:"items"`
}

// ReviewFeedbackOverlaps reports whether two batches share a feedback identity.
func ReviewFeedbackOverlaps(a, b []ReviewFeedbackItem) bool {
	ids := make(map[string]bool, len(a))
	for _, i := range a {
		ids[i.Identity()] = true
	}
	for _, i := range b {
		if ids[i.Identity()] {
			return true
		}
	}
	return false
}
