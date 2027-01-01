package providers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Each repository binding shares authentication and the GitHub request budget,
// but each opening kind has its own subscription, position and journal.
type githubOpening struct {
	githubAPI
	pull bool
}

func (a githubOpening) describe(repo string) domain.EventSource {
	spec := domain.EventSource{ID: domain.IssueOpenedSource, Permission: "automation.github-issues.read",
		Coverage: "Filters use metadata when first observed. Existing items, later edits, label changes, reopens and merges do not trigger runs."}
	kind := "issue"
	add := func(name, typ string) {
		spec.Fields = append(spec.Fields, domain.EventField{Name: name, Type: typ, Operators: []string{"equals", "differs"}})
	}
	if a.pull {
		spec.ID, spec.Permission, kind = domain.PullOpenedSource, "automation.github-pulls.read", "pull_request"
		add("baseBranch", "text")
		add("draft", "boolean")
	} else {
		add("label", "text")
	}
	add("authorType", "text")
	add("number", "integer")
	add("link", "text")
	add("kind", "text")
	add("action", "text")
	spec.Required = []domain.EventPredicate{
		{Field: "kind", Operator: "equals", Value: domain.EventValue{Text: &kind}},
		{Field: "action", Operator: "equals", Value: domain.EventValue{Text: new("opened")}},
	}
	for i := range 3 {
		n := int64(724 - i)
		row := opening{ID: n, Number: n, Created: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		row.User.Type = "User"
		row.Labels = []openingLabel{{Name: "bug"}}
		if a.pull {
			row.Base.Ref = "main"
			row.Draft = new(i == 1)
			if i == 2 {
				row.Base.Ref = "release"
			}
		}
		e := row.event(repo, a.pull, "example-token")
		if !a.pull {
			// Synthetic negatives exercise the same mandatory predicates as live checks.
			if i == 1 {
				e.Fields["kind"] = domain.EventValue{Text: new("pull_request")}
				delete(e.Fields, "link")
			}
			if i == 2 {
				e.Fields["action"] = domain.EventValue{Text: new("edited")}
			}
		}
		spec.Examples = append(spec.Examples, e)
	}
	return spec
}

type openingLabel struct {
	Name string `json:"name"`
}
type opening struct {
	ID          int64          `json:"id"`
	Number      int64          `json:"number"`
	Created     time.Time      `json:"created_at"`
	URL         string         `json:"url"`
	PullRequest *struct{}      `json:"pull_request"`
	Labels      []openingLabel `json:"labels"`
	User        struct {
		Type string `json:"type"`
	} `json:"user"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Draft *bool `json:"draft"`
}

func (a githubOpening) readPage(ctx context.Context, r *Reader, c cursor, page, limit int, token string) (decodedPage, error) {
	endpoint := "issues"
	if a.pull {
		endpoint = "pulls"
	}
	q := url.Values{"state": {"all"}, "sort": {"created"}, "direction": {"desc"}, "page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(limit)}}
	body, err := r.get(ctx, "/repos/"+r.spec.Resource+"/"+endpoint+"?"+q.Encode(), token)
	if err != nil {
		return decodedPage{}, err
	}
	var rows []opening
	if json.Unmarshal(body.data, &rows) != nil || rows == nil || len(rows) > limit {
		return decodedPage{}, errRead
	}
	out := decodedPage{more: body.more || len(rows) == limit}
	ids := sha256.New()
	since := c.High.Add(-overlap)
	for _, row := range rows {
		// Fingerprint every offset slot, even on pages consisting only of PRs
		// in the issues endpoint. The pulls endpoint supplies base and draft.
		fmt.Fprintf(ids, "%d/", row.ID)
		if !row.Created.IsZero() && row.Created.Before(since) {
			out.more = false
			continue
		}
		// Missing base data alone does not identify an issue. Fail a
		// malformed pull page before the cursor can advance past it.
		pull := row.PullRequest != nil || row.Draft != nil || row.Base.Ref != ""
		if !a.pull && pull {
			continue
		}
		if a.pull && !pull && strings.EqualFold(row.URL, fmt.Sprintf("https://api.github.com/repos/%s/issues/%d", r.spec.Resource, row.Number)) {
			continue
		}
		if row.ID <= 0 || row.Number <= 0 || row.Created.IsZero() || a.pull && row.Base.Ref == "" {
			return decodedPage{}, errRead
		}
		out.events = append(out.events, row.event(r.spec.Resource, a.pull, token))
	}
	out.fingerprint = hex.EncodeToString(ids.Sum(nil))
	return out, nil
}

// Never copy provider URLs, title, body, login or update timestamps. The
// stream already identifies the repository. Edits cannot change this ID.
func (row opening) event(repo string, pull bool, token string) domain.SourceEvent {
	kind, path := "issue", "issues"
	fields := map[string]domain.EventValue{"action": {Text: new("opened")}, "number": {Integer: &row.Number}}
	switch row.User.Type {
	case "User", "Bot", "Organization", "Mannequin":
		fields["authorType"] = domain.EventValue{Text: &row.User.Type}
	}
	if pull {
		kind, path = "pull_request", "pull"
		if row.Draft != nil {
			fields["draft"] = domain.EventValue{Boolean: row.Draft}
		}
		if publicText(row.Base.Ref, token) == row.Base.Ref {
			fields["baseBranch"] = domain.EventValue{Text: &row.Base.Ref}
		}
	} else if row.Labels != nil {
		// One control-free name per line. Never match a partial or scrubbed
		// set, including for negative predicates.
		names := make([]string, 0, len(row.Labels))
		for _, l := range row.Labels {
			if l.Name == "" || publicText(l.Name, token) != l.Name {
				break
			}
			names = append(names, l.Name)
		}
		if labels := strings.Join(names, "\n"); len(names) == len(row.Labels) && len(labels) <= 4096 {
			fields["label"] = domain.EventValue{Text: &labels}
		}
	}
	fields["kind"] = domain.EventValue{Text: &kind}
	fields["link"] = domain.EventValue{Text: new(fmt.Sprintf("https://github.com/%s/%s/%d", repo, path, row.Number))}
	return domain.SourceEvent{ID: fmt.Sprintf("%d/opened", row.ID), OccurredAt: row.Created.UTC(), Fields: fields}
}
