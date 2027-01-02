package agentcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func (b *Broker) session(ctx context.Context, p Principal, id string) (domain.SessionRecord, error) {
	s, found, err := b.store.GetSession(ctx, domain.SessionID(id))
	if err != nil || !found {
		return s, fmt.Errorf("session is unavailable to this agent")
	}
	if p.ProjectID != "" && string(s.ProjectID) == p.ProjectID {
		return s, nil
	}
	if p.ProjectID == "" && s.ProjectID == "" {
		if string(s.ID) == p.SessionID || string(s.TaskParentID) == p.SessionID {
			return s, nil
		}
		owner, found, err := b.store.GetSession(ctx, domain.SessionID(p.SessionID))
		if err == nil && found && owner.TaskParentID != "" && (s.ID == owner.TaskParentID || s.TaskParentID == owner.TaskParentID) {
			return s, nil
		}
	}
	return s, fmt.Errorf("session is outside this agent's project or standalone task")
}

func (b *Broker) authorize(ctx context.Context, p Principal, in request) error {
	u, err := url.ParseRequestURI(in.Path)
	if err != nil {
		return err
	}
	if p.AutomationRunID == "" && in.Method == http.MethodGet && (u.Path == "/healthz" || u.Path == "/readyz") {
		return nil
	}
	actor, err := b.session(ctx, p, p.SessionID)
	if err != nil || string(actor.ProjectID) != p.ProjectID || !actor.CreatedAt.IsZero() && actor.CreatedAt.UTC().Format(time.RFC3339Nano) != p.Epoch {
		return fmt.Errorf("agent identity no longer owns its project")
	}
	write := in.Method != http.MethodGet
	if write && (actor.IsTerminated || actor.TaskAgentLocked || actor.TaskAgentArchived) {
		return fmt.Errorf("this agent is stopped, locked or archived")
	}
	// Check before reviewer, project, queue and same-session grants. A
	// previously issued project key must never widen an invocation.
	if actor.AutomationInvocation || p.AutomationRunID != "" {
		return b.authorizeAutomation(ctx, actor, p, in)
	}
	if p.ReviewID != "" {
		return b.authorizeReview(ctx, p, in, u.Path)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 || parts[0] != "api" || parts[1] != "v1" {
		return fmt.Errorf("daemon control is unavailable to agent CLI connections")
	}
	parts = parts[2:]
	var body struct {
		SessionID       string `json:"sessionId"`
		CallerSessionID string `json:"callerSessionId"`
		SenderSessionID string `json:"senderSessionId"`
		TargetSessionID string `json:"targetSessionId"`
		ProjectID       string `json:"projectId"`
		TaskParentID    string `json:"taskParentId"`
		ParentSessionID string `json:"parentSessionId"`
		ForkSessionID   string `json:"forkSessionId"`
		RequestID       string `json:"requestId"`
		UserAuthored    bool   `json:"userAuthored"`
		LeadSessionID   string `json:"leadSessionId"`
		ReportTo        string `json:"reportTo"`
		Spawn           *struct {
			ProjectID    string `json:"projectId"`
			TaskParentID string `json:"taskParentId"`
		} `json:"spawn"`
	}
	if len(in.Body) > 0 && json.Unmarshal(in.Body, &body) != nil {
		return fmt.Errorf("invalid request body")
	}
	if body.CallerSessionID != "" && body.CallerSessionID != p.SessionID || body.SenderSessionID != "" && body.SenderSessionID != p.SessionID {
		return fmt.Errorf("the agent CLI caller cannot be changed")
	}
	if body.UserAuthored {
		return fmt.Errorf("an agent cannot impersonate a human-authored message")
	}
	if body.TargetSessionID != "" {
		if _, err := b.session(ctx, p, body.TargetSessionID); err != nil {
			return err
		}
	}
	for _, ref := range []string{body.ParentSessionID, body.ForkSessionID} {
		if ref != "" {
			if _, err := b.session(ctx, p, ref); err != nil {
				return err
			}
		}
	}
	switch parts[0] {
	case "dev":
		// Only active project leads and orchestrators may request a bounded
		// local capture. No profile reads or other developer routes.
		if in.Path == "/api/v1/dev/heap-profile" && len(in.Body) == 0 &&
			p.ProjectID != "" && actor.TaskParentID == "" && (actor.Kind == domain.KindWorker || actor.Kind == domain.KindOrchestrator) &&
			!actor.IsTerminated && actor.Activity.State != domain.ActivityExited && !actor.ExecutionBlocked() && !actor.WorkQueueCancelled &&
			(in.Method == http.MethodPost || in.Method == http.MethodGet || in.Method == http.MethodDelete) {
			return nil
		}
	case "guides":
		if in.Method == http.MethodGet && (len(parts) == 1 || len(parts) == 2) {
			return nil // static allowlisted documentation, no session or filesystem data
		}
	case "settings":
		if in.Method == http.MethodGet && len(parts) == 1 {
			return nil // preset discovery; provider credentials have separate APIs
		}
	case "agents":
		if in.Method == http.MethodGet || in.Method == http.MethodPost && (u.Path == "/api/v1/agents/readiness/ensure" || u.Path == "/api/v1/agents/refresh") {
			return nil
		}
	case "projects":
		if len(parts) >= 3 && parts[2] == "workflows" {
			if len(parts) != 3 || parts[1] != p.ProjectID || !flow.AuthorAllowed(actor) {
				return fmt.Errorf("workflow authoring requires an active project lead or orchestrator")
			}
			if in.Method == http.MethodGet && len(in.Body) == 0 {
				if _, ok := flow.TemplateQuery(u.RawQuery); ok {
					return nil
				}
				if _, _, ok := flow.AuthorQuery(u.RawQuery); ok {
					return nil
				}
			}
			if in.Method == http.MethodPost && u.RawQuery == "" {
				_, err := flow.DecodeAgentEdit(in.Body)
				return err
			}
			return fmt.Errorf("workflow control is unavailable to agents")
		}
		if len(parts) == 5 && p.ProjectID != "" && parts[1] == p.ProjectID && parts[2] == "work-queue" && parts[3] == "drafts" && (in.Method == http.MethodGet || in.Method == http.MethodPut || in.Method == http.MethodDelete) {
			return nil // scoped caller, strict draft DTO and transactional draft fence
		}
		if in.Method == http.MethodPost && len(parts) == 4 && p.ProjectID != "" && parts[1] == p.ProjectID && parts[2] == "work-queue" && parts[3] == "raise" {
			return nil // strict draft DTO and service own defaults, provenance and draft status
		}
		if in.Method == http.MethodGet && len(parts) == 1 {
			return nil // filterListing returns only this project
		}
		if in.Method == http.MethodGet && len(parts) > 1 && parts[1] == p.ProjectID {
			return nil
		}
	case "work-queue":
		if len(parts) == 4 && parts[1] == "items" && (parts[3] == "inspect" || parts[3] == "launch" || parts[3] == "message") {
			item, found, err := b.store.GetWorkQueueItem(ctx, parts[2])
			if err == nil && found && string(item.ProjectID) == p.ProjectID {
				return nil // existing service owns original-caller, Stop/cancel and attempt fences
			}
		}
	case "work-pauses":
		if len(parts) == 1 && in.Method == http.MethodPost && body.CallerSessionID == p.SessionID {
			_, err := b.session(ctx, p, body.TargetSessionID)
			return err
		}
		if len(parts) >= 2 && (in.Method == http.MethodGet || body.CallerSessionID == p.SessionID) {
			if store, ok := b.store.(interface {
				GetCooperativePause(context.Context, string) (domain.CooperativePause, bool, error)
			}); ok {
				pause, found, err := store.GetCooperativePause(ctx, parts[1])
				if err != nil {
					return err
				}
				if found && (string(pause.CallerSessionID) == p.SessionID || string(pause.TargetSessionID) == p.SessionID) {
					return nil
				}
			}
		}
	case "work-requests":
		if len(parts) == 1 && in.Method == http.MethodPost {
			if body.CallerSessionID != p.SessionID {
				return fmt.Errorf("tracked work must use this agent as caller")
			}
			if body.Spawn != nil {
				if body.Spawn.ProjectID != p.ProjectID {
					return fmt.Errorf("spawn is outside this agent's project")
				}
				if body.Spawn.TaskParentID != "" {
					_, err := b.session(ctx, p, body.Spawn.TaskParentID)
					return err
				}
			}
			return nil
		}
		if in.Method == http.MethodGet {
			if len(parts) == 1 && u.Query().Get("callerSessionId") == p.SessionID {
				return nil
			}
			if len(parts) >= 2 {
				return b.authorizeWork(ctx, p, parts[1])
			}
		}
	case "work-progress":
		if in.Method == http.MethodPost {
			work, found, err := b.store.GetCoordinationWork(ctx, body.RequestID)
			if err == nil && found && string(work.TargetSessionID) == p.SessionID {
				return nil
			}
		}
	case "work-joins":
		if len(parts) == 1 && in.Method == http.MethodPost && body.LeadSessionID == p.SessionID {
			if body.ReportTo != "" {
				_, err := b.session(ctx, p, body.ReportTo)
				return err
			}
			return nil // coordination validates that selected children belong to this lead
		}
	case "reports":
		if in.Method == http.MethodGet && u.Query().Get("projectId") == p.ProjectID && p.ProjectID != "" || in.Method == http.MethodPost && body.SessionID == p.SessionID {
			return nil
		}
	case "sessions":
		if len(parts) == 1 {
			if in.Method == http.MethodGet {
				for _, key := range []string{"project", "projectId"} {
					for _, value := range u.Query()[key] {
						if value != "" && value != p.ProjectID {
							return fmt.Errorf("session listing is outside this agent's project")
						}
					}
				}
				return nil
			}
			if in.Method == http.MethodPost && body.ProjectID == p.ProjectID {
				if body.TaskParentID != "" {
					_, err := b.session(ctx, p, body.TaskParentID)
					return err
				}
				return nil
			}
			break
		}
		target, err := b.session(ctx, p, parts[1])
		if err != nil {
			return err
		}
		tail := strings.Join(parts[2:], "/")
		if in.Method == http.MethodGet {
			switch tail {
			case "workflow/run":
				if flow.AuthorAllowed(actor) && len(in.Body) == 0 && u.RawQuery == "" {
					return nil
				}
			case "", "pr", "reviews", "task-agents", "task-agent/terminal-history", "work-queue-presets", "conversation", "context", "timeline", "history", "fork-options", "workflow":
				return nil
			}
			if strings.HasPrefix(tail, "preview/files/") && u.Query().Get("source") == "artifact" {
				return nil // existing confined artifact reader
			}
		}
		if write {
			if tail == "activity" && target.ID == actor.ID {
				return nil
			}
			switch tail {
			case "send", "conversation/steer-or-send":
				return nil
			}
			owned := target.ID == actor.ID || target.TaskParentID == actor.ID || actor.TaskParentID != "" && target.TaskParentID == actor.TaskParentID || actor.Kind == domain.KindOrchestrator
			if !owned {
				return fmt.Errorf("only this task's agents or its orchestrator may manage the session")
			}
			if in.Method == http.MethodPost && (tail == "workflow/agent" || tail == "workflow/agent/artifact") && target.ID == actor.ID && actor.TaskParentID != "" {
				return nil
			}
			if in.Method == http.MethodPost && tail == "workflow/deliver" {
				return nil // service validates planning roots, references and execution fences; never accepts completion
			}
			switch tail {
			case "", "pr/claim", "reviews/trigger", "reviews/cancel", "exit-agent", "resume-agent", "restore", "kill", "rollback", "task-agent", "auto-review", "auto-inject-ci", "auto-inject-review", "artifact-registrations", "preview", "renders", "fork":
				return nil
			}
			if strings.HasPrefix(tail, "hooks/") && target.ID == actor.ID {
				return nil
			}
		}
	}
	return fmt.Errorf("this operation is unavailable through the scoped agent CLI transport")
}

func (b *Broker) authorizeWork(ctx context.Context, p Principal, id string) error {
	work, found, err := b.store.GetCoordinationWork(ctx, id)
	if err != nil || !found {
		return fmt.Errorf("work request is unavailable to this agent")
	}
	if string(work.CallerSessionID) == p.SessionID || string(work.TargetSessionID) == p.SessionID {
		return nil
	}
	if _, err := b.session(ctx, p, string(work.CallerSessionID)); err != nil {
		return err
	}
	return nil
}

func (b *Broker) authorizeReview(ctx context.Context, p Principal, in request, path string) error {
	review, found, err := b.store.GetReviewByID(ctx, p.ReviewID)
	if err != nil || !found || review.IsArchived || string(review.SessionID) != p.SessionID {
		return fmt.Errorf("reviewer no longer owns its review")
	}
	if in.Method == http.MethodGet && (path == "/api/v1/sessions/"+p.SessionID+"/reviews" || path == "/api/v1/reviews/"+p.ReviewID+"/conversation") {
		return nil
	}
	if in.Method == http.MethodPost && path == "/api/v1/reviews/"+p.ReviewID+"/activity" {
		return nil
	}
	if in.Method != http.MethodPost || path != "/api/v1/sessions/"+p.SessionID+"/reviews/submit" {
		return fmt.Errorf("reviewer CLI permits only its own review submission, inspection and activity")
	}
	var body struct {
		RunID   string `json:"runId"`
		Reviews []struct {
			RunID string `json:"runId"`
		} `json:"reviews"`
	}
	if json.Unmarshal(in.Body, &body) != nil {
		return fmt.Errorf("invalid review submission")
	}
	ids := []string{}
	if body.RunID != "" {
		ids = append(ids, body.RunID)
	}
	for _, item := range body.Reviews {
		ids = append(ids, item.RunID)
	}
	if len(ids) == 0 || len(ids) > 100 {
		return fmt.Errorf("provide this reviewer's exact run IDs")
	}
	for _, id := range ids {
		run, found, err := b.store.GetReviewRun(ctx, id)
		if err != nil || !found || run.ReviewID != p.ReviewID || string(run.SessionID) != p.SessionID {
			return fmt.Errorf("review run does not belong to this reviewer")
		}
	}
	return nil // original service retains current-run, verdict and retry guards
}

func (b *Broker) authorizeAutomation(ctx context.Context, actor domain.SessionRecord, p Principal, in request) error {
	denied := fmt.Errorf("this operation is outside the scheduled session")
	if !actor.AutomationInvocation || actor.AutomationRunID == nil || p.AutomationRunID == "" || string(*actor.AutomationRunID) != p.AutomationRunID ||
		actor.IsTerminated || actor.CreatedAt.IsZero() || p.ReviewID != "" || in.Headers.Get("X-AO-Side-Conversation") != "" || !caller.InvocationRoute(in.Method, in.Path, p.SessionID) {
		return denied
	}
	if project, id, ok := caller.InvocationPendingDraft(in.Method, in.Path); ok {
		var body struct {
			Revision   int64  `json:"revision"`
			Transition string `json:"transition"`
		}
		store, ok := b.store.(interface {
			AutomationPendingReceipt(context.Context, string, domain.ProjectID, string) (domain.AutomationDraftReceipt, error)
		})
		if !ok || b.HostID == "" || readJSON(in.Body, &body) != nil || body.Transition != "mark-pending" || body.Revision != domain.AutomationDraftCreationRevision {
			return denied
		}
		signed := caller.WithAutomationIdentity(ctx, p.SessionID, p.ProjectID, p.Epoch, p.AutomationRunID)
		if _, err := store.AutomationPendingReceipt(signed, b.HostID, domain.ProjectID(project), id); err != nil {
			return denied
		}
		return nil
	}
	if project, ok := caller.InvocationDraftProject(in.Method, in.Path); ok {
		var body struct {
			ClientRequestID string `json:"clientRequestId"`
			Title           string `json:"title"`
			Description     string `json:"description"`
			Category        string `json:"category"`
			LaneID          string `json:"laneId"`
		}
		store, ok := b.store.(interface {
			AutomationDraftGrant(context.Context, string, domain.ProjectID, string) (*domain.AutomationDraftGrant, error)
		})
		if !ok || b.HostID == "" || readJSON(in.Body, &body) != nil || body.LaneID == "" || body.ClientRequestID == "" {
			return denied
		}
		signed := caller.WithAutomationIdentity(ctx, p.SessionID, p.ProjectID, p.Epoch, p.AutomationRunID)
		if _, err := store.AutomationDraftGrant(signed, b.HostID, domain.ProjectID(project), body.LaneID); err != nil {
			return denied
		}
		return nil
	}
	if in.Path != "/api/v1/sessions/"+p.SessionID+"/artifact-registrations" {
		return nil
	}
	var body struct {
		Paths     []string `json:"paths"`
		Show      bool     `json:"show"`
		RequestID string   `json:"requestId"`
	}
	if readJSON(in.Body, &body) != nil || body.Show || len(body.Paths) == 0 || len(body.Paths) > domain.MaxArtifactRegistrationPaths {
		return denied
	}
	for _, name := range body.Paths {
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") {
			return denied
		}
	}
	return nil
}
