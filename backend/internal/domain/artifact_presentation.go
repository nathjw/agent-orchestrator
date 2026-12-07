package domain

import "errors"

// ErrArtifactTooLarge reports a file over the version size limit.
var ErrArtifactTooLarge = errors.New("artifact file exceeds the version size limit")

// ErrArtifactUnsettled reports a file that changed while it was being captured.
var ErrArtifactUnsettled = errors.New("artifact file changed during capture")

// ArtifactPresentInput identifies an exact retry. Reusing RequestID with a
// different payload is a conflict; completed outcomes survive turn/daemon changes.
type ArtifactPresentInput struct {
	Results   []PlanningReference `json:"results,omitempty"`
	Paths     []string            `json:"paths,omitempty"`
	Show      bool                `json:"show"`
	Title     string              `json:"title,omitempty"`
	RequestID string              `json:"requestId"`
}

// ArtifactReference is agent-safe: Href is canonical, never a transport capability.
// Version zero denotes a live document. Saved versions may eventually be pruned.
type ArtifactReference struct {
	ArtifactID   string    `json:"artifactId"`
	SessionID    SessionID `json:"sessionId"`
	ProjectID    ProjectID `json:"projectId"`
	Path         string    `json:"path"`
	Href         string    `json:"href"`
	MediaType    string    `json:"mediaType"`
	Version      int64     `json:"version"`
	Fingerprint  string    `json:"fingerprint,omitempty"`
	Registered   bool      `json:"registered"`
	Presentation string    `json:"presentation"`
	Reason       string    `json:"reason,omitempty"`
	Title        string    `json:"title,omitempty"`
}

// ArtifactPresentResult preserves successful registration independently of display.
type ArtifactPresentResult struct {
	Results        []PlanningReference `json:"results,omitempty"`
	RequestID      string              `json:"requestId"`
	Registered     []string            `json:"registered"`
	OtherFiles     int                 `json:"otherFiles"`
	OtherRootFiles []string            `json:"otherRootFiles"`
	Artifacts      []ArtifactReference `json:"artifacts"`
	Partial        bool                `json:"partial"`
}
