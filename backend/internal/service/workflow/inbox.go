package workflow

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// InboxEntry is a navigation reference, never authority to submit an action.
// No transcript, command payload, queue brief or decision answer is returned.
type InboxEntry struct {
	Project         string     `json:"project"`
	Kind            string     `json:"kind" enum:"gate,inspection,planning,approval,user_input,waiting_input,blocked,setup,recovery,item,queue,cost,group_cost,merge,review,ci_pending,ci_failing,ci_passing,automation,active,idle,exited,needs_input,review_completed,review_changes_requested,pr_closed_unmerged,pr_merged,ready_to_merge,work_queue_start_failed,work_queue_failed"`
	Ref             string     `json:"ref"`
	Title           string     `json:"title"`
	Task            string     `json:"task,omitempty"`
	Created         *time.Time `json:"created,omitempty"`
	Agent           string     `json:"agent,omitempty"`
	AgentCreated    *time.Time `json:"agentCreated,omitempty"`
	Chat            bool       `json:"chat,omitempty"`
	Run             string     `json:"run,omitempty"`
	Revision        int64      `json:"revision,omitempty"`
	Evidence        string     `json:"evidence,omitempty"`
	PRURL           string     `json:"prUrl,omitempty"`
	Number          int64      `json:"number,omitempty"`
	Updated         *time.Time `json:"updated,omitempty"`
	ActivityVersion *int64     `json:"activityVersion,omitempty"`
	Status          string     `json:"status,omitempty"`
	Item            string     `json:"item,omitempty"`
	Group           string     `json:"group,omitempty"`
}

const inboxSize = 60

// Inbox uses one committed snapshot. Only indexed live command candidates
// need checkpoint validation. Never replay history or inspect every run.
func (c *Coordinator) Inbox(ctx context.Context, activity bool, project string, page int64) ([]InboxEntry, bool, string, error) {
	var snapshot string
	entries := []InboxEntry{}
	more := false
	offset := (page - 1) * inboxSize
	err := c.Store.WorkflowRead(ctx, func(q *gen.Queries) error {
		if activity {
			clock, err := q.InboxSnapshot(ctx, project)
			if err != nil {
				return err
			}
			snapshot = clock.Epoch + ":" + strconv.FormatInt(clock.Version, 10)
			rows, err := q.InboxActivity(ctx, gen.InboxActivityParams{Project: project, PageLimit: inboxSize + 1, PageOffset: offset, WindowSize: offset + inboxSize + 1})
			if err != nil {
				return err
			}
			more = len(rows) > inboxSize
			for _, a := range rows[:min(len(rows), inboxSize)] {
				entry := InboxEntry{
					Project: project, Kind: a.Category, Ref: a.Reference, Title: a.Title,
					Task: a.Task, Agent: a.AgentID, Chat: a.SessionMode == "chat",
					Updated: &a.Stamp, ActivityVersion: &a.ActivityVersion, Status: a.Seen, PRURL: a.PRURL, Number: a.Number,
				}
				if a.Created.Valid && a.AgentCreated.Valid {
					entry.Created = &a.Created.Time
					entry.AgentCreated = &a.AgentCreated.Time
				}
				prefix, id, _ := strings.Cut(a.SourceKey.String, ":")
				id, suffix, _ := strings.Cut(id, ":")
				switch prefix {
				case "work-queue-start", "work-queue-manual":
					w, err := q.GetWorkQueueItem(ctx, id)
					if err != nil && !errors.Is(err, sql.ErrNoRows) {
						return err
					}
					// Delayed notifications still belong in Activity. Never point an
					// old attempt at a replacement work item with the same ID.
					attempt, _, _ := strings.Cut(suffix, ":")
					if err == nil && w.ProjectID == project && !w.CreatedAt.After(a.Stamp) && attempt != "" && attempt == w.Attempt {
						entry.Item = id
						entry.Created = &w.CreatedAt
						entry.Revision = w.Revision
					}
				case "group-cost":
					entry.Group = id
				}
				entries = append(entries, entry)
			}
			return nil
		}
		rows, err := q.InboxAttention(ctx, gen.InboxAttentionParams{PageLimit: inboxSize + 1, PageOffset: offset})
		if err != nil {
			return err
		}
		more = len(rows) > inboxSize
		for _, a := range rows[:min(len(rows), inboxSize)] {
			entry := InboxEntry{
				Project: a.Project, Kind: a.Category, Ref: a.Reference, Title: a.Title,
				Task: string(a.Task), Created: &a.Created, Agent: string(a.AgentID), AgentCreated: &a.AgentCreated,
				Chat: a.SessionMode == "chat", Revision: a.Revision, Run: a.RunID,
			}
			switch a.Category {
			case "planning":
				if !a.DeliveredAt.Valid || a.DeliveryAfter.Valid && !a.DeliveredAt.Time.After(a.DeliveryAfter.Time) {
					continue
				}
				held, err := q.PlanningDeliveryHeld(ctx, a.Task)
				if err != nil {
					return err
				}
				if !held.Valid || held.Bool {
					continue
				}
			case "gate", "inspection":
				evidence, err := c.inboxEvidence(ctx, q, a)
				if err != nil {
					return err
				}
				if evidence == "" {
					continue
				}
				entry.Evidence = evidence
			case "merge", "comment":
				kind, err := inboxPRAction(ctx, q, a.Reference, a.Category == "merge")
				if err != nil {
					return err
				}
				if kind == "" {
					continue
				}
				entry.Kind = kind
				fallthrough
			case "review":
				entry.PRURL, entry.Number, entry.Revision = a.Reference, a.Revision, 0
			}
			entries = append(entries, entry)
		}
		blockers, err := q.InboxBlockers(ctx, gen.InboxBlockersParams{PageLimit: inboxSize + 1, PageOffset: offset})
		if err != nil {
			return err
		}
		more = more || len(blockers) > inboxSize
		for _, b := range blockers[:min(len(blockers), inboxSize)] {
			entry := InboxEntry{Project: b.ProjectID, Kind: b.Category, Ref: b.ID, Title: b.Title, Revision: b.Revision}
			if b.Category == "item" {
				entry.Item = b.ID
				entry.Created = &b.CreatedAt
			}
			if b.Category == "group_cost" {
				entry.Group = b.ID
			}
			entries = append(entries, entry)
		}
		return nil
	})
	return entries, more, snapshot, err
}

func (c *Coordinator) inboxEvidence(ctx context.Context, q *gen.Queries, a gen.InboxAttentionRow) (string, error) {
	row, err := q.CurrentWorkflowRun(ctx, a.RunID)
	if err != nil {
		return "", err
	}
	state, err := checkpoint(row)
	if err != nil {
		return "", err
	}
	if state.Hold != "" || state.Outcome != "" {
		return "", nil
	}
	cmd, err := q.WorkflowCommand(ctx, a.Reference)
	if err != nil {
		return "", err
	}
	effect, err := request(cmd)
	if err != nil {
		return "", err
	}
	if cmd.Status == "inspection" {
		return inspectionEvidence(cmd), nil
	}
	if effect.Kind != "human" || !effect.MatchesEvidence() || !state.GateSourceCurrent(effect) {
		return "", nil
	}
	err = checkPRHeads(ctx, q, domain.SessionID(row.Root), effect.Subjects)
	if err == nil {
		err = allowed(ctx, q, row, state, effect, c.now())
	}
	if errors.Is(err, ErrStale) || errors.Is(err, errRevoked) || errors.Is(err, domain.ErrTaskExecutionClosed) {
		return "", nil
	}
	return effect.Evidence, err
}

// A manual finding takes precedence over a possible merge. Use the same
// ordered thread history and per-comment policy as feedback delivery.
func inboxPRAction(ctx context.Context, q *gen.Queries, url string, manualMerge bool) (string, error) {
	pr, err := q.GetPR(ctx, url)
	if err != nil {
		return "", err
	}
	rows, err := q.InboxReviewComments(ctx, url)
	if err != nil {
		return "", err
	}
	ready := domain.MergeReadiness{
		Draft: pr.IsDraft != 0, Merged: pr.IsMerged != 0, Closed: pr.IsClosed != 0,
		CI: pr.CIState, Review: pr.ReviewDecision, Mergeability: pr.Mergeability,
	}
	comments := make([]domain.PullRequestComment, 0, len(rows))
	for _, row := range rows {
		comment := domain.PullRequestComment{
			ID: row.CommentID, ThreadID: row.ThreadID, Author: row.Author, IsBot: row.IsBot != 0,
			File: row.File, Line: int(row.Line), Resolved: row.Resolved, AutoInjectReview: row.AutoInjectReview,
		}
		comments = append(comments, comment)
		if domain.IsActionableReviewComment(comment.Resolved, comment.IsBot, comment.File, comment.Line) {
			ready.UnresolvedComments = true
		}
	}
	if _, manual := domain.StoredReviewFeedback(pr.Author, pr.ReviewDecision, comments, nil); manual {
		return "review", nil
	}
	if manualMerge && ready.ReadyToMerge() {
		return "merge", nil
	}
	return "", nil
}
