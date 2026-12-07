package domain

import "time"

// ReviewTarget is independent of implementation PR ownership. Its snapshot is
// provider evidence, never an implementation claim or workspace assignment.
type ReviewTarget struct {
	TaskID    SessionID   `json:"taskId"`
	ProjectID ProjectID   `json:"projectId"`
	PR        PullRequest `json:"-"`
	PRURL     string      `json:"prUrl"`
	Provider  string      `json:"provider"`
	Host      string      `json:"host"`
	Repo      string      `json:"repo"`
	Number    int         `json:"number"`
	Title     string      `json:"title"`
	HeadSHA   string      `json:"headSha"`
	UpdatedAt time.Time   `json:"updatedAt"`
}

// ReviewRequest is an explicit, idempotent attempt at one verified head. ID is
// also the primary native review run ID. New provider heads create no requests.
type ReviewRequest struct {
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
	return ReviewTarget{TaskID: task, ProjectID: project, PR: pr, PRURL: pr.URL, Provider: pr.Provider, Host: pr.Host, Repo: pr.Repo, Number: pr.Number, Title: pr.Title, HeadSHA: pr.HeadSHA, UpdatedAt: at}
}
