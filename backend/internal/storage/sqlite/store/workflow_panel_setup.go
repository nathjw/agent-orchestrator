package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func reviewerRole(c domain.ReviewerConfig) flow.Role {
	return flow.Role{Harness: string(c.Harness), Model: cmp.Or(c.AgentConfig.Model, "default"), Effort: cmp.Or(c.AgentConfig.Effort, "default")}
}

func panelMembers(roster []domain.ReviewerConfig) []domain.TaskReviewer {
	members := make([]domain.TaskReviewer, len(roster))
	for i, c := range roster {
		id := "primary"
		if i > 0 {
			id = fmt.Sprintf("additional-%d", i)
		}
		members[i] = domain.TaskReviewer{ID: id, Harness: c.Harness, AgentConfig: c.AgentConfig}
	}
	return members
}

func panelRoster(project domain.ProjectConfig, review *flow.ReviewerSelection) ([]domain.ReviewerConfig, string) {
	if review.Reviewers != nil {
		return review.Reviewers, "Work item"
	}
	primary := project.ResolveReviewer(domain.AgentHarness(review.Worker))
	source := "Project reviewers"
	if len(project.Reviewers) == 0 {
		source = "Project defaults and lead"
		if h, _ := project.DefaultWorkerReviewer(); h != "" {
			source = "Project worker and supporting reviewers"
		}
	}
	if override := review.Override; override != nil {
		if override.Harness != "" && override.Harness != primary.Harness {
			primary = *override
		} else {
			primary.AgentConfig.Model = cmp.Or(override.AgentConfig.Model, primary.AgentConfig.Model)
			primary.AgentConfig.Effort = cmp.Or(override.AgentConfig.Effort, primary.AgentConfig.Effort)
		}
	}
	return append([]domain.ReviewerConfig{primary}, project.AdditionalReviewers...), source
}

// Compare all slots, even when the first one fails. Reserve exact positional
// matches before assigning moves, so identical agents still get distinct votes.
func (s *Store) comparePanel(ctx context.Context, id domain.ProjectID, p flow.Plan, current []domain.ReviewerConfig, source string, agents map[string]flow.TaskAgentSettings) *flow.PanelSetup {
	roles := p.PanelRoles()
	setup := &flow.PanelSetup{Active: true, Source: source, Matches: len(current) == len(roles)}
	type lookup struct {
		agent   flow.PanelAgent
		blocker error
	}
	cache := map[[3]string]lookup{}
	resolve := func(c domain.ReviewerConfig) lookup {
		r := reviewerRole(c)
		key := [3]string{r.Harness, r.Model, r.Effort}
		v := lookup{blocker: flow.ErrReviewerUnavailable, agent: flow.PanelAgent{Harness: r.Harness, Model: r.Model, Effort: r.Effort}}
		if c.AgentConfig.Validate() != nil {
			v.blocker = flow.ErrReviewerModel
			return v
		}
		if hit, ok := cache[key]; ok {
			return hit
		}
		if c.Harness.IsKnown() {
			a, err := s.resolveAgent(ctx, id, r)
			switch {
			case errors.Is(err, flow.ErrReviewerAccount):
				v.blocker = flow.ErrReviewerAccount
			case errors.Is(err, flow.ErrReviewerModel), err == nil && (r.Model != "default" && r.Model != a.Model || r.Effort != "default" && r.Effort != a.Effort):
				v.blocker = flow.ErrReviewerModel
			case err == nil:
				v = lookup{flow.PanelAgent{Harness: r.Harness, Model: a.Model, Effort: a.Effort, Account: a.AccountID}, nil}
			}
		}
		cache[key] = v
		return v
	}
	old := make([]lookup, len(current))
	used := make([]bool, len(current))
	for i, c := range current {
		old[i] = resolve(c)
	}
	matches := func(i, j int) bool {
		if j >= len(current) || old[j].blocker != nil || !p.MatchesReader(roles[i], domain.TaskReviewer{Harness: current[j].Harness, AgentConfig: current[j].AgentConfig}) {
			return false
		}
		r := p.PanelRole(roles[i])
		a := old[j].agent
		return (r.Model == "default" || r.Model == a.Model) && (r.Effort == "default" || r.Effort == a.Effort)
	}
	// Allocate each current reviewer at most once. Look for moves across the
	// entire roster before replacing a slot, including a surplus tail member.
	from := make([]int, len(roles))
	for i := range roles {
		from[i] = -1
		if matches(i, i) {
			from[i] = i
			used[i] = true
		}
	}
	for i := range roles {
		if from[i] != -1 {
			continue
		}
		setup.Matches = false
		for j := range current {
			if !used[j] && matches(i, j) {
				from[i] = j
				used[j] = true
				break
			}
		}
	}
	for i, name := range roles {
		role := p.PanelRole(name)
		row := flow.PanelRow{Role: name, Action: "Keep"}
		if i < len(current) && current[i].Harness != "" {
			row.Current = &old[i].agent
		}
		c := domain.ReviewerConfig{Harness: domain.ReviewerHarness(role.Harness)}
		if j := from[i]; j >= 0 {
			c = current[j]
			if j != i {
				row.Action = "Move"
				row.From = j + 1
			}
		} else {
			row.Action = "Add"
			j := i
			if j >= len(current) || used[j] {
				j = slices.Index(used, false)
			}
			if j >= 0 {
				used[j] = true
				if current[j].Harness != "" {
					row.Action = "Change"
					c.AgentConfig.Permissions = current[j].AgentConfig.Permissions
					if c.Harness == current[j].Harness {
						c.AgentConfig = current[j].AgentConfig
					}
					if j != i {
						row.From = j + 1
					}
				}
			}
			if role.Model != "default" {
				c.AgentConfig.Model = role.Model
			}
			if role.Effort != "default" {
				c.AgentConfig.Effort = role.Effort
			}
		}
		result := resolve(c)
		// A compatible reviewer preference wins over a role default. If a
		// replacement rejects that tuning, let the host resolve only the
		// unconstrained fields. Never fall back on account or access failures.
		if row.Action == "Change" && errors.Is(result.blocker, flow.ErrReviewerModel) {
			if role.Model == "default" {
				c.AgentConfig.Model = ""
			}
			if role.Effort == "default" {
				c.AgentConfig.Effort = ""
			}
			result = resolve(c)
		}
		row.Required = &result.agent
		if result.blocker != nil {
			row.Blocker = result.blocker.Error()
		} else {
			a := result.agent
			agents[p.PanelAgentKey(name)] = flow.TaskAgentSettings{Model: a.Model, Effort: a.Effort, AccountID: a.Account}
		}
		setup.Reviewers = append(setup.Reviewers, c)
		setup.Rows = append(setup.Rows, row)
	}
	for i, taken := range used {
		if !taken {
			setup.Rows = append(setup.Rows, flow.PanelRow{Action: "Remove", From: i + 1, Current: &old[i].agent})
		}
	}
	if err := domain.ValidateAdditionalReviewers(setup.Reviewers[1:]); err != nil {
		setup.Blocker = err.Error()
	}
	return setup
}
