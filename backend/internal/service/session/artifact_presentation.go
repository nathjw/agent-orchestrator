package session

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/url"
	"path"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/renderpage"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
)

type artifactOperationStore interface {
	ReserveArtifactOperation(context.Context, domain.SessionID, string, string) (string, error)
	CompleteArtifactOperation(context.Context, domain.SessionID, domain.ArtifactPresentResult, time.Time) (domain.ArtifactPresentResult, error)
}
type artifactSnapshots interface {
	Snapshot(context.Context, domain.SessionRecord, string) (string, error)
	List(context.Context, domain.SessionID, string) ([]domain.SessionArtifactVersion, error)
	ReadVersion(domain.SessionRecord, domain.SessionArtifactVersion) ([]byte, error)
}

// PresentArtifacts is the common shell/native-tool operation. Registration is
// all-or-nothing; presentation limitations are explicit successful partial results.
func (s *Service) PresentArtifacts(ctx context.Context, id domain.SessionID, in domain.ArtifactPresentInput) (domain.ArtifactPresentResult, error) {
	return s.presentArtifacts(ctx, id, in, in.Show || len(in.Results) > 0)
}

// RegisterRetainedArtifact pins the render's saved bytes without publishing a
// second activity. The existing render owns its presentation.
func (s *Service) RegisterRetainedArtifact(ctx context.Context, id domain.SessionID, in domain.ArtifactPresentInput) (domain.ArtifactPresentResult, error) {
	return s.presentArtifacts(ctx, id, in, true)
}

func (s *Service) presentArtifacts(ctx context.Context, id domain.SessionID, in domain.ArtifactPresentInput, pin bool) (domain.ArtifactPresentResult, error) {
	var result domain.ArtifactPresentResult
	if actor := caller.AgentSession(ctx); actor != "" {
		rec, found, err := s.store.GetSession(ctx, domain.SessionID(actor))
		if err != nil {
			return result, err
		}
		if found && rec.AutomationInvocation && (id != rec.ID || in.Show || len(in.Results) != 0 || !workerArtifactOwner(ctx, rec)) {
			return result, automationForbidden()
		}
	}
	if (len(in.Paths) == 0 && len(in.Results) == 0) || len(in.Paths) > domain.MaxArtifactRegistrationPaths || utf8.RuneCountInString(in.Title) > 200 || len(in.RequestID) > 128 || (in.Title != "" && (!in.Show || len(in.Paths) != 1)) {
		return result, apierr.Invalid("INVALID_ARTIFACT_PRESENTATION", "Use 1-100 paths or explicit results; a title (up to 200 characters) requires --show and exactly one path; request ID is at most 128 bytes", nil)
	}
	if err := domain.ValidateResultReferences(in.Results); err != nil {
		return result, apierr.Invalid("INVALID_RESULT_REFERENCES", err.Error(), nil)
	}
	for _, p := range in.Paths {
		if (runtime.GOOS != "windows" && strings.Contains(p, "\\")) || strings.ContainsFunc(p, unicode.IsControl) {
			return result, apierr.Invalid("INVALID_ARTIFACT_PATH", "Artifact paths cannot contain control characters or non-native separators", nil)
		}
	}
	if in.RequestID == "" {
		in.RequestID = uuid.NewString()
	}
	st, ok := s.store.(artifactOperationStore)
	if !ok {
		return result, errors.New("artifact operation storage is not configured")
	}
	in.Results = defaultResultOwners(in.Results, id)
	raw, _ := json.Marshal(in)
	if pin && !in.Show {
		raw, _ = json.Marshal(struct {
			Input    domain.ArtifactPresentInput
			Retained bool
		}{in, true})
	}
	saved, err := st.ReserveArtifactOperation(ctx, id, in.RequestID, string(raw))
	if err != nil {
		return result, err
	}
	if saved != "" {
		err = json.Unmarshal([]byte(saved), &result)
		return result, err
	}
	rec, err := s.GetRecord(ctx, id)
	if err != nil {
		return result, err
	}
	registration, err := s.RegisterArtifacts(ctx, id, in.Paths)
	result = domain.ArtifactPresentResult{RequestID: in.RequestID, Registered: registration.Registered, OtherFiles: registration.OtherFiles, OtherRootFiles: registration.OtherRootFiles, Artifacts: []domain.ArtifactReference{}}
	seen := map[string]bool{}
	for _, p := range registration.Registered {
		if seen[p] {
			continue
		}
		seen[p] = true
		result.Artifacts = append(result.Artifacts, domain.ArtifactReference{SessionID: id, ProjectID: rec.ProjectID, Path: p, Href: ArtifactHref(rec, p), MediaType: cmp.Or(mime.TypeByExtension(strings.ToLower(path.Ext(p))), "application/octet-stream"), Registered: true, Title: cmp.Or(strings.TrimSpace(in.Title), path.Base(p)), Presentation: "panel_only", Reason: "metadata_unavailable"})
	}
	if err != nil {
		if len(result.Registered) > 0 {
			return registrationReadFailure(result)
		}
		return result, err
	}
	rows, err := s.store.ListSessionArtifactsForSessions(ctx, []domain.SessionID{id})
	if err != nil {
		return registrationReadFailure(result)
	}
	// Registration reads may not have an artifact dir backfill yet.
	rec.Metadata.ArtifactDir = cmp.Or(rec.Metadata.ArtifactDir, sessionartifacts.Dir(s.dataDir, id))
	versions, _ := s.artifactTracker.(artifactSnapshots)
	for i := range result.Artifacts {
		ref := result.Artifacts[i]
		ref.Reason = "not_requested"
		for _, row := range rows[id] {
			if row.Path == ref.Path {
				ref.ArtifactID = row.ID
				break
			}
		}
		if pin {
			ref = snapshotArtifactReference(ctx, versions, rec, ref)
			if ref.Presentation != "inline" {
				result.Partial = true
			}
		}
		if !in.Show && ref.Presentation == "inline" {
			ref.Presentation, ref.Reason = "panel_only", "not_requested"
		}
		result.Artifacts[i] = ref
	}
	if len(in.Results) > 0 {
		validator, ok := s.store.(interface {
			ValidatePresentationReferences(context.Context, domain.SessionID, []domain.PlanningReference) ([]domain.PlanningReference, error)
		})
		if !ok {
			return result, errors.New("result reference validation unavailable")
		}
		refs, validationErr := validator.ValidatePresentationReferences(ctx, id, in.Results)
		if validationErr != nil {
			return result, apierr.Invalid("INVALID_RESULT_REFERENCES", validationErr.Error(), nil)
		}
		owners := map[domain.SessionID]bool{}
		for _, primary := range refs {
			for _, ref := range append([]domain.PlanningReference{primary}, primary.Supporting...) {
				if ref.Kind == "artifact" && !owners[ref.SessionID] {
					if _, err := s.Get(ctx, ref.SessionID); err != nil {
						return result, err
					}
					owners[ref.SessionID] = true
				}
			}
		}
		refs, validationErr = validator.ValidatePresentationReferences(ctx, id, refs)
		if validationErr != nil {
			return result, apierr.Invalid("INVALID_RESULT_REFERENCES", validationErr.Error(), nil)
		}
		var pinReferences func([]domain.PlanningReference) error
		pinReferences = func(refs []domain.PlanningReference) error {
			for i := range refs {
				ref := &refs[i]
				if ref.Kind == "artifact" {
					owner, e := s.GetRecord(ctx, ref.SessionID)
					if e != nil {
						return e
					}
					if ref.Version == 0 {
						if versions == nil {
							return errors.New("artifact snapshots unavailable")
						}
						sum, e := versions.Snapshot(ctx, owner, ref.Reference)
						if e != nil {
							return e
						}
						history, e := versions.List(ctx, ref.SessionID, ref.Reference)
						if e != nil {
							return e
						}
						for _, v := range history {
							if v.SHA256 == sum {
								ref.Version, ref.Fingerprint = v.Version, sum
								break
							}
						}
						if ref.Version == 0 {
							return errors.New("artifact snapshot unavailable")
						}
					}
				}
				if e := pinReferences(ref.Supporting); e != nil {
					return e
				}
			}
			return nil
		}
		if err := pinReferences(refs); err != nil {
			return result, apierr.Invalid("RESULT_SNAPSHOT_UNAVAILABLE", err.Error(), nil)
		}
		result.Results = refs
	}
	completed, err := st.CompleteArtifactOperation(ctx, id, result, s.clock())
	if err == nil {
		return completed, nil
	}
	// A failed event transaction rolls back. Save a truthful partial outcome in
	// a second transaction; if storage remains unavailable return the partial data.
	for i := range result.Artifacts {
		if result.Artifacts[i].Presentation == "inline" {
			result.Artifacts[i].Presentation = "panel_only"
			result.Artifacts[i].Reason = "presentation_storage_failed"
		}
	}
	result.Partial = true
	retryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	completed, retryErr := st.CompleteArtifactOperation(retryCtx, id, result, s.clock())
	if retryErr == nil {
		return completed, nil
	}
	return result, apierr.New(apierr.KindInternal, "ARTIFACT_PARTIAL_FAILURE", "Artifacts registered; presentation outcome could not be persisted. Retry the same request ID.", map[string]any{"result": result})
}

func registrationReadFailure(result domain.ArtifactPresentResult) (domain.ArtifactPresentResult, error) {
	result.Partial = true
	return result, apierr.New(apierr.KindInternal, "ARTIFACT_PARTIAL_FAILURE", "Artifacts registered; metadata could not be read. Retry the same request ID.", map[string]any{"result": result})
}

// snapshotArtifactReference keeps explicit evidence out of the inline-HTML
// argument path and reports bounded fallback codes instead of filesystem errors.
func snapshotArtifactReference(ctx context.Context, versions artifactSnapshots, rec domain.SessionRecord, ref domain.ArtifactReference) domain.ArtifactReference {
	ref.Presentation, ref.Reason = "panel_only", "snapshot_unavailable"
	if !presentableArtifact(ref.Path) {
		ref.Presentation, ref.Reason = "unsupported", "unsupported_media_type"
		return ref
	}
	if versions == nil {
		return ref
	}
	sum, err := versions.Snapshot(ctx, rec, ref.Path)
	if err != nil {
		if errors.Is(err, domain.ErrArtifactTooLarge) {
			ref.Reason = "file_too_large"
		}
		if errors.Is(err, domain.ErrArtifactUnsettled) {
			ref.Reason = "file_changed_during_snapshot"
		}
		return ref
	}
	history, err := versions.List(ctx, rec.ID, ref.Path)
	if err != nil {
		return ref
	}
	for _, v := range history {
		if v.SHA256 != sum {
			continue
		}
		ref.Version, ref.Fingerprint = v.Version, sum
		if strings.HasPrefix(ref.MediaType, "text/html") {
			data, err := versions.ReadVersion(rec, v)
			if err != nil {
				return ref
			}
			if renderpage.HasBlockedResources(data) {
				ref.Presentation, ref.Reason = "unsupported", "html_requires_blocked_resources"
				return ref
			}
		}
		ref.Presentation, ref.Reason = "inline", ""
		return ref
	}
	return ref
}

// ArtifactHref returns the stable owner-qualified document link.
func ArtifactHref(rec domain.SessionRecord, p string) string {
	project := cmp.Or(string(rec.ProjectID), "__standalone__")
	return "ao://sessions/" + url.PathEscape(project) + "/" + url.PathEscape(string(rec.ID)) + "/artifacts/" + (&url.URL{Path: p}).EscapedPath()
}
func presentableArtifact(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".htm", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg", ".bmp", ".ico", ".md", ".markdown", ".pdf", ".mp4", ".webm", ".mov", ".mp3", ".wav", ".ogg", ".m4a", ".txt":
		return true
	}
	return false
}

func defaultResultOwners(refs []domain.PlanningReference, id domain.SessionID) []domain.PlanningReference {
	if refs == nil {
		return nil
	}
	result := make([]domain.PlanningReference, len(refs))
	for i, ref := range refs {
		if ref.Kind == "artifact" && ref.SessionID == "" {
			ref.SessionID = id
		}
		ref.Supporting = defaultResultOwners(ref.Supporting, id)
		result[i] = ref
	}
	return result
}
