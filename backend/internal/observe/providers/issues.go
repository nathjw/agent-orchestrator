package providers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/tracker/httpkit"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type githubIssues struct{}
type gitlabIssues struct{}

func (githubIssues) host() string        { return "api.github.com" }
func (githubIssues) accountPath() string { return "/user" }
func (githubIssues) authorize(req *http.Request, token string) {
	req.Header.Set("Authorization", "Bearer "+token)
}
func (githubIssues) secondaryLimit(data []byte) bool {
	message := strings.ToLower(httpkit.Message(data))
	return strings.Contains(message, "rate limit") || strings.Contains(message, "abuse detection") || strings.Contains(message, "secondary rate")
}
func (githubIssues) describe() domain.EventSource     { return issueSpec("github.issue.updated") }
func (githubIssues) resource(s string) (string, bool) { return repository(s, 2) }
func (githubIssues) pagePath(repo string, since time.Time, page, limit int) string {
	q := url.Values{"state": {"all"}, "sort": {"updated"}, "direction": {"desc"}, "since": {since.Format(time.RFC3339)}, "page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(limit)}}
	return "/repos/" + repo + "/issues?" + q.Encode()
}
func (githubIssues) decode(data []byte, limit int) (decodedPage, error) {
	return issues(data, limit, false)
}

func (gitlabIssues) host() string        { return "gitlab.com" }
func (gitlabIssues) accountPath() string { return "/api/v4/user" }
func (gitlabIssues) authorize(req *http.Request, token string) {
	req.Header.Set("PRIVATE-TOKEN", token)
}
func (gitlabIssues) secondaryLimit([]byte) bool       { return false }
func (gitlabIssues) describe() domain.EventSource     { return issueSpec("gitlab.issue.updated") }
func (gitlabIssues) resource(s string) (string, bool) { return repository(s, 16) }
func (gitlabIssues) pagePath(repo string, since time.Time, page, limit int) string {
	q := url.Values{"scope": {"all"}, "state": {"all"}, "order_by": {"updated_at"}, "sort": {"desc"}, "updated_after": {since.Format(time.RFC3339)}, "page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(limit)}}
	return "/api/v4/projects/" + url.PathEscape(repo) + "/issues?" + q.Encode()
}
func (gitlabIssues) decode(data []byte, limit int) (decodedPage, error) {
	return issues(data, limit, true)
}

var pathSegment = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9._-]{0,99}$`)

func repository(s string, depth int) (string, bool) {
	parts := strings.Split(s, "/")
	if len(s) > 256 || len(parts) < 2 || len(parts) > depth {
		return "", false
	}
	for _, part := range parts {
		if !pathSegment.MatchString(part) {
			return "", false
		}
	}
	return strings.ToLower(s), true
}

func issueSpec(id string) domain.EventSource {
	return domain.EventSource{ID: id, Fields: []domain.EventField{
		{Name: "number", Type: "integer", Operators: []string{"equals", "differs"}},
		{Name: "open", Type: "boolean", Operators: []string{"equals", "differs"}},
	}}
}

// Deliberately project only numbers, timestamps and a state bit. Titles,
// descriptions, links, author details and echoed credentials are untrusted.
func issues(data []byte, limit int, gitlab bool) (decodedPage, error) {
	var rows []struct {
		ID          int64     `json:"id"`
		Number      int64     `json:"number"`
		IID         int64     `json:"iid"`
		State       string    `json:"state"`
		Updated     time.Time `json:"updated_at"`
		PullRequest *struct{} `json:"pull_request"`
	}
	if json.Unmarshal(data, &rows) != nil || rows == nil || len(rows) > limit {
		return decodedPage{}, errRead
	}
	var page decodedPage
	// Include PRs in the offset check even though they never produce events.
	ids := sha256.New()
	for _, row := range rows {
		fmt.Fprintf(ids, "%d/", row.ID)
		if !gitlab && row.PullRequest != nil {
			continue
		}
		number, openState := row.Number, "open"
		if gitlab {
			number, openState = row.IID, "opened"
		}
		if number <= 0 || row.ID <= 0 || row.Updated.IsZero() || row.State != openState && row.State != "closed" {
			return decodedPage{}, errRead
		}
		at := row.Updated.UTC()
		page.events = append(page.events, domain.SourceEvent{ID: fmt.Sprintf("%d/%s", row.ID, at.Format(time.RFC3339Nano)), OccurredAt: at,
			Fields: map[string]domain.EventValue{"number": {Integer: &number}, "open": {Boolean: new(row.State == openState)}}})
	}
	// Count the original rows, including pull requests. Construct the next
	// page locally even when the server supplies an absolute Link URL.
	page.fingerprint = hex.EncodeToString(ids.Sum(nil))
	page.more = len(rows) == limit
	return page, nil
}
