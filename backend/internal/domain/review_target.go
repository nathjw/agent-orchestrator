package domain

import "time"

// ReviewTarget is independent of implementation PR ownership. Its snapshot is
// provider evidence, never an implementation claim or workspace assignment.
type ReviewTarget struct {
	CI                     CIState        `json:"ci,omitempty"`
	Review                 ReviewDecision `json:"review,omitempty"`
	ReviewPartial          bool           `json:"reviewPartial"`
	ObservationUnavailable bool           `json:"observationUnavailable"`
	LastAttemptAt          *time.Time     `json:"lastAttemptAt,omitempty"`
	CIObservedAt           *time.Time     `json:"ciObservedAt,omitempty"`
	ReviewObservedAt       *time.Time     `json:"reviewObservedAt,omitempty"`
	TaskID                 SessionID      `json:"taskId"`
	ProjectID              ProjectID      `json:"projectId"`
	PR                     PullRequest    `json:"-"`
	PRURL                  string         `json:"prUrl"`
	Provider               string         `json:"provider"`
	Host                   string         `json:"host"`
	Repo                   string         `json:"repo"`
	Number                 int            `json:"number"`
	Title                  string         `json:"title"`
	HeadSHA                string         `json:"headSha"`
	State                  string         `json:"state,omitempty" enum:"open,draft,merged,closed"`
	SourceBranch           string         `json:"sourceBranch,omitempty"`
	TargetBranch           string         `json:"targetBranch,omitempty"`
	Author                 string         `json:"author,omitempty"`
	AuthorAvatarURL        string         `json:"authorAvatarUrl,omitempty"`
	ChangedFiles           int            `json:"changedFiles,omitempty"`
	Additions              int            `json:"additions,omitempty"`
	Deletions              int            `json:"deletions,omitempty"`
	UpdatedAt              time.Time      `json:"updatedAt"`
}

// ReviewRequest is an explicit, idempotent attempt at one verified head. ID is
// also the primary native review run ID. New provider heads create no requests.
type ReviewRequest struct {
	Brief            string      `json:"brief,omitempty"`
	ID               string      `json:"id"`
	TaskID           SessionID   `json:"taskId"`
	RequestID        string      `json:"requestId"`
	TargetSHA        string      `json:"targetSha"`
	PR               PullRequest `json:"-"`
	Publish          bool        `json:"publish"`
	Status           string      `json:"status" enum:"pending,running,completed,failed,cancelled"`
	Error            string      `json:"error,omitempty"`
	PublicationID    string      `json:"publicationId,omitempty"`
	PublicationError string      `json:"publicationError,omitempty"`
	CreatedAt        time.Time   `json:"createdAt"`
	Result           *ReviewRun  `json:"result,omitempty"`
}

// NewReviewTarget builds the public identity without exposing implementation ownership.
func NewReviewTarget(task SessionID, project ProjectID, pr PullRequest, at time.Time) ReviewTarget {
	state := "open"
	switch {
	case pr.Merged:
		state = "merged"
	case pr.Closed:
		state = "closed"
	case pr.Draft:
		state = "draft"
	}
	target := ReviewTarget{CI: pr.CI, Review: pr.Review, ReviewPartial: pr.ReviewPartial, State: state, SourceBranch: pr.SourceBranch, TargetBranch: pr.TargetBranch, Author: pr.Author, AuthorAvatarURL: pr.AuthorAvatarURL, ChangedFiles: pr.ChangedFiles, Additions: pr.Additions, Deletions: pr.Deletions, TaskID: task, ProjectID: project, PR: pr, PRURL: pr.URL, Provider: pr.Provider, Host: pr.Host, Repo: pr.Repo, Number: pr.Number, Title: pr.Title, HeadSHA: pr.HeadSHA, UpdatedAt: at}
	if !pr.CIObservedAt.IsZero() {
		target.CIObservedAt = &pr.CIObservedAt
	}
	if !pr.ReviewObservedAt.IsZero() {
		target.ReviewObservedAt = &pr.ReviewObservedAt
	}
	return target
}

// ReviewDelivered reports completion of the latest explicit request, independent
// of its verdict or the target's current head. A newer attempt must finish first.
func (w TaskWorkflow) ReviewDelivered() bool {
	if len(w.ReviewRequests) == 0 {
		return false
	}
	r := w.ReviewRequests[0]
	return r.Status == "completed" && r.Result != nil &&
		(r.Result.Status == ReviewRunComplete || r.Result.Status == ReviewRunDelivered)
}
