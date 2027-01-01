package automation

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

const (
	pageLimit       = 50
	checkLimit      = 100
	eventQueueLimit = 100
	maxOriginDepth  = 8
)

// EventReader is a host-owned adapter, registered once per source and scope.
// Credentials and raw provider objects stay inside Poll. An empty cursor
// requests a baseline through the current head, including any overlap that
// can be replayed. Subsequent pages are in discovery order. Readers report
// lost coverage explicitly and must respect cancellation and the page limit.
type EventReader interface {
	Describe() domain.EventSource
	Poll(ctx context.Context, cursor string, limit int) (domain.EventPage, error)
}

// Managed readers supply their own cadence and classify private provider
// failures. Only these sources support operator probes and explicit resync.
type managedReader interface {
	EventReader
	Schedule(domain.SourcePosition, domain.EventPage, error, time.Time) (next *time.Time, failure string, resync bool)
}

type workflowReader interface {
	managedReader
	SelectWorkflow(string) EventReader
	DiscoverWorkflows(context.Context, string, int) (domain.WorkflowDiscovery, error)
}

type linearReader interface {
	managedReader
	SelectLabel(string) EventReader
	DiscoverLinear(context.Context, string, string) (domain.LinearDiscovery, error)
}

type eventStore interface {
	ResyncAutomationSource(context.Context, string, int64) error
	AutomationRepositories(context.Context) ([]string, error)
	AutomationSourceProjects(context.Context) ([]domain.ProjectID, error)
	SubscribedAutomationStreams(context.Context, bool) ([]string, error)
	AutomationSourceHealth(context.Context, string) (domain.SourceHealth, error)
	AutomationSourcePosition(context.Context, string) (domain.SourcePosition, bool, error)
	CommitAutomationPage(context.Context, domain.EventSource, domain.SourcePosition, domain.EventPage, string, time.Time) error
	MatchAutomationEvents(context.Context, time.Time, int64, int64, domain.EventMatcher) error
	ListAutomationChecks(context.Context, domain.AutomationID, int64, int64) ([]domain.EventCheck, error)
}

type registeredSource struct {
	spec   domain.EventSource
	reader EventReader
}

var sourceName = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,128}$`)

func registerSources(readers []EventReader) map[string]registeredSource {
	sources := make(map[string]registeredSource)
	for _, reader := range readers {
		spec := reader.Describe()
		if !sourceName.MatchString(spec.ID) || !sourceName.MatchString(spec.Scope) || strings.Contains(spec.Scope, "://") || strings.Contains(spec.ID, "://") || len(spec.Fields) == 0 || len(spec.Fields) > 64 {
			panic("invalid automation event source")
		}
		if _, ok := sources[spec.Stream()]; ok {
			panic("duplicate automation event source")
		}
		seen := map[string]bool{}
		for _, f := range spec.Fields {
			if !sourceName.MatchString(f.Name) || seen[f.Name] || !slices.Contains([]string{"text", "integer", "boolean"}, f.Type) || len(f.Operators) == 0 {
				panic("invalid automation event field")
			}
			seen[f.Name] = true
			for _, op := range f.Operators {
				if op != "equals" && op != "differs" && !(op == "contains" && f.Type == "text") {
					panic("invalid automation event operator")
				}
			}
		}
		if !validPredicates(spec, spec.Required) {
			panic("invalid required event predicate")
		}
		sources[spec.Stream()] = registeredSource{spec, reader}
	}
	return sources
}

func field(spec domain.EventSource, key string) domain.EventField {
	for _, f := range spec.Fields {
		if f.Name == key {
			return f
		}
	}
	return domain.EventField{}
}

func valueType(v domain.EventValue) string {
	switch {
	case v.Text != nil && v.Integer == nil && v.Boolean == nil && len(*v.Text) <= 4096 && utf8.ValidString(*v.Text):
		return "text"
	case v.Text == nil && v.Integer != nil && v.Boolean == nil:
		return "integer"
	case v.Text == nil && v.Integer == nil && v.Boolean != nil:
		return "boolean"
	}
	return ""
}

func validPredicates(spec domain.EventSource, filters []domain.EventPredicate) bool {
	if len(filters) > 32 {
		return false
	}
	for _, p := range filters {
		f := field(spec, p.Field)
		if spec.ID == domain.IssueOpenedSource && p.Field == "label" && (p.Value.Text == nil || *p.Value.Text == "" || strings.ContainsAny(*p.Value.Text, "\r\n")) {
			return false
		}
		if spec.ID == domain.LinearLabelSource {
			switch p.Field {
			case "teamId", "statusId", "labelId", "issueId":
				if p.Value.Text == nil || !domain.ValidLinearID(*p.Value.Text) {
					return false
				}
			case "priority":
				if p.Value.Integer == nil || *p.Value.Integer < 0 || *p.Value.Integer > 4 {
					return false
				}
			}
		}
		if f.Type == "" || valueType(p.Value) != f.Type || !slices.Contains(f.Operators, p.Operator) || p.Operator == "contains" && *p.Value.Text == "" {
			return false
		}
	}
	return true
}

func (s *Service) lookupSource(id, scope string) (registeredSource, bool) {
	bind := s.projectReaders[id]
	if id == domain.AOMergeSource {
		if s.mergeReader == nil || scope == "" || domain.MergeRepository("https://"+scope) != scope {
			return registeredSource{}, false
		}
		bind = s.mergeReader
	}
	if bind != nil {
		if !sourceName.MatchString(scope) || strings.Contains(scope, "://") {
			return registeredSource{}, false
		}
		reader := bind(scope)
		spec := reader.Describe()
		return registeredSource{spec, reader}, spec.ID == id && spec.Scope == scope && spec.Permission != ""
	}
	if parent, selection, scoped := strings.Cut(scope, "."); scoped && (id == domain.LinearLabelSource || id == domain.WorkflowRunSource) {
		root := s.sources[id+"@"+parent]
		var child EventReader
		if reader, ok := root.reader.(linearReader); ok && root.spec.DiscoverLinear {
			child = reader.SelectLabel(selection)
		} else if reader, ok := root.reader.(workflowReader); ok && root.spec.DiscoverWorkflows {
			child = reader.SelectWorkflow(selection)
		}
		if child == nil {
			return registeredSource{}, false
		}
		spec := child.Describe()
		return registeredSource{spec, child}, spec.Scope == scope && spec.ID == id
	}
	src, ok := s.sources[id+"@"+scope]
	return src, ok && src.spec.ID == id && src.spec.Scope == scope
}

func (s *Service) source(t domain.AutomationTrigger) (registeredSource, error) {
	src, ok := s.lookupSource(t.Source, t.Scope)
	if !ok || src.spec.DiscoverLinear || src.spec.DiscoverWorkflows || src.spec.Permission != t.Permission || t.Kind != "event" || t.Match != "all" && t.Match != "any" || t.Match == "any" && len(t.Filters) == 0 || !validPredicates(src.spec, t.Filters) {
		return registeredSource{}, apierr.Invalid("INVALID_EVENT_TRIGGER", "Select a registered source, scope, permission and supported typed filters", nil)
	}
	return src, nil
}

func validEvent(spec domain.EventSource, e domain.SourceEvent) bool {
	if e.ID == "" || len(e.ID) > 256 || !utf8.ValidString(e.ID) || strings.TrimSpace(e.ID) != e.ID || len(e.Fields) > len(spec.Fields) || len(e.Origin) > maxOriginDepth+1 {
		return false
	}
	for k, v := range e.Fields {
		if typ := valueType(v); typ == "" || field(spec, k).Type != typ {
			return false
		}
	}
	for _, id := range e.Origin {
		if id == "" || len(id) > 256 {
			return false
		}
	}
	data, err := json.Marshal(e)
	return err == nil && len(data) <= 16<<10
}

func predicate(source string, p domain.EventPredicate, e domain.SourceEvent) bool {
	v, ok := e.Fields[p.Field]
	if !ok || valueType(v) != valueType(p.Value) {
		return false
	}
	var equal bool
	switch {
	case v.Text != nil:
		if p.Operator == "contains" {
			return strings.Contains(*v.Text, *p.Value.Text)
		}
		if source == domain.IssueOpenedSource && p.Field == "label" {
			equal = slices.Contains(strings.Split(*v.Text, "\n"), *p.Value.Text)
		} else if (p.Field == "branch" || p.Field == "targetBranch") && e.BranchDigest != "" {
			equal = domain.WorkflowBranchDigest(*p.Value.Text) == e.BranchDigest
		} else {
			equal = *v.Text == *p.Value.Text
		}
	case v.Boolean != nil:
		equal = *v.Boolean == *p.Value.Boolean
	case v.Integer != nil:
		equal = *v.Integer == *p.Value.Integer
	default:
		return false
	}
	return p.Operator == "equals" && equal || p.Operator == "differs" && !equal
}

func decide(spec domain.EventSource, t domain.AutomationTrigger, id domain.AutomationID, e domain.SourceEvent) domain.EventDecision {
	if spec.ExcludeAutomationOrigin && e.AutomationOrigin() {
		return domain.EventDecision{Reason: "origin"}
	}
	if spec.ID == domain.AOMergeSource {
		if a := e.Fields["attribution"].Text; a != nil && *a == "unknown" {
			return domain.EventDecision{Reason: "uncertain"}
		}
		commit, branch, number := e.Fields["mergeCommit"].Text, e.Fields["targetBranch"].Text, e.Fields["prNumber"].Integer
		if commit == nil || !domain.ValidMergeCommit(*commit) || branch == nil || *branch == "" || number == nil || *number <= 0 {
			return domain.EventDecision{Reason: "required"}
		}
	}
	for _, p := range spec.Required {
		if !predicate(spec.ID, p, e) {
			return domain.EventDecision{Reason: "required"}
		}
	}
	if slices.Contains(e.Origin, id) || len(e.Origin) >= maxOriginDepth {
		return domain.EventDecision{Reason: "origin"}
	}
	matched := domain.EventDecision{Matched: true, Reason: "matched"}
	skipped := domain.EventDecision{Reason: "filter"}
	for _, p := range t.Filters {
		pass := predicate(spec.ID, p, e)
		if t.Match == "all" && !pass {
			return skipped
		}
		if t.Match == "any" && pass {
			return matched
		}
	}
	if t.Match == "any" {
		return skipped
	}
	return matched
}

// PreviewEvents runs the same predicates as a live check without accessing the reader or store.
func (s *Service) PreviewEvents(t domain.AutomationTrigger, id domain.AutomationID, samples []domain.SourceEvent) ([]domain.EventDecision, error) {
	src, err := s.source(t)
	if err != nil {
		return nil, err
	}
	invalid := apierr.Invalid("INVALID_EVENT_SAMPLE", "Provide 1 to 50 normalized source samples", nil)
	if len(samples) < 1 || len(samples) > pageLimit {
		return nil, invalid
	}
	out := make([]domain.EventDecision, 0, len(samples))
	for _, e := range samples {
		if !validEvent(src.spec, e) {
			return nil, invalid
		}
		out = append(out, decide(src.spec, t, id, e))
	}
	return out, nil
}

// EventCatalog returns public reader capabilities and health in stable order.
func (s *Service) EventCatalog(ctx context.Context) ([]domain.EventCatalogEntry, error) {
	store, ok := s.store.(eventStore)
	failure := apierr.Internal("AUTOMATION_SOURCE_FAILED", "Failed to read source health")
	if !ok {
		return nil, failure
	}
	sources := make([]registeredSource, 0, len(s.sources))
	hasSelections := false
	for _, src := range s.sources {
		sources = append(sources, src)
		hasSelections = hasSelections || src.spec.DiscoverWorkflows || src.spec.DiscoverLinear
	}
	// Include durable health even when discovery is offline or the selection
	// has been removed. Never make live provider calls from the catalog.
	if hasSelections {
		streams, err := store.SubscribedAutomationStreams(ctx, true)
		if err != nil {
			return nil, failure
		}
		for _, stream := range streams {
			id, scope, _ := strings.Cut(stream, "@")
			if id == domain.WorkflowRunSource || id == domain.LinearLabelSource {
				if src, ok := s.lookupSource(id, scope); ok && (src.spec.WorkflowID != "" || src.spec.LabelID != "") {
					sources = append(sources, src)
				}
			}
		}
	}
	if s.mergeReader != nil {
		repos, err := store.AutomationRepositories(ctx)
		if err != nil {
			return nil, failure
		}
		for _, repo := range repos {
			if src, ok := s.lookupSource(domain.AOMergeSource, repo); ok {
				sources = append(sources, src)
			}
		}
	}
	if len(s.projectReaders) > 0 {
		projects, err := store.AutomationSourceProjects(ctx)
		if err != nil {
			return nil, failure
		}
		for id := range s.projectReaders {
			for _, project := range append(projects, domain.StandaloneTaskScope) {
				if src, ok := s.lookupSource(id, string(project)); ok {
					sources = append(sources, src)
				}
			}
		}
	}
	out := make([]domain.EventCatalogEntry, 0, len(sources))
	for _, src := range sources {
		health, err := store.AutomationSourceHealth(ctx, src.spec.Stream())
		if err != nil {
			return nil, failure
		}
		out = append(out, domain.EventCatalogEntry{Source: src.spec, Health: health})
	}
	slices.SortFunc(out, func(a, b domain.EventCatalogEntry) int { return strings.Compare(a.Source.Stream(), b.Source.Stream()) })
	return out, nil
}

// Checks pages through durable decisions using an exclusive sequence cursor.
func (s *Service) Checks(ctx context.Context, id domain.AutomationID, before, limit int64) ([]domain.EventCheck, int64, error) {
	if before < 0 || limit < 1 || limit > 100 {
		return nil, 0, apierr.Invalid("INVALID_PAGINATION", "Invalid event check page", nil)
	}
	if _, err := s.readDefinition(ctx, id); err != nil {
		return nil, 0, err
	}
	if before == 0 {
		before = math.MaxInt64
	}
	store, ok := s.store.(eventStore)
	failure := apierr.Internal("AUTOMATION_CHECKS_FAILED", "Failed to read event checks")
	if !ok {
		return nil, 0, failure
	}
	rows, err := store.ListAutomationChecks(ctx, id, before, limit+1)
	if err != nil {
		return nil, 0, failure
	}
	if int64(len(rows)) > limit {
		return rows[:limit], rows[limit-1].Sequence, nil
	}
	return rows, 0, nil
}

func (s *Service) matchEvent(id domain.AutomationID, t domain.AutomationTrigger, e domain.AutomationEvent) (string, domain.AutomationRunID) {
	src, err := s.source(t)
	if err != nil || e.Source != t.Source || e.Scope != t.Scope || !validEvent(src.spec, e.SourceEvent) {
		return "invalid", ""
	}
	d := decide(src.spec, t, id, e.SourceEvent)
	if !d.Matched {
		return d.Reason, ""
	}
	return d.Reason, domain.AutomationRunID("automation-run-" + s.newID())
}

func pollSource(ctx context.Context, store eventStore, src registeredSource, now, deadline time.Time) error {
	pos, ok, err := store.AutomationSourcePosition(ctx, src.spec.Stream())
	if err != nil || !ok || pos.ResyncRequired || pos.NextPollAt != nil && now.Before(*pos.NextPollAt) {
		return err
	}
	page, failure := readPage(ctx, src, pos, now, deadline, pageLimit)
	return store.CommitAutomationPage(ctx, src.spec, pos, page, failure, now)
}

func readPage(ctx context.Context, src registeredSource, pos domain.SourcePosition, now, deadline time.Time, limit int) (domain.EventPage, string) {
	// Keep the writer on the scheduler context so a timed out reader can
	// still record its health without advancing the provider cursor.
	readCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	page, err := src.reader.Poll(readCtx, pos.Cursor, limit)
	failure := ""
	switch {
	case readCtx.Err() != nil:
		err = readCtx.Err()
		failure = "timeout"
	case err != nil:
		// Provider errors may include authorization headers or private URLs.
		failure = "read_failed"
	case page.NextCursor == "" || len(page.NextCursor) > 4096 || len(page.Events) > limit || page.More && page.NextCursor == pos.Cursor:
		failure = "invalid_page"
	default:
		for _, e := range page.Events {
			if !validEvent(src.spec, e) {
				failure = "invalid_event"
				break
			}
		}
	}
	if failure != "" {
		page = domain.EventPage{}
		if err == nil {
			err = errors.New(failure)
		}
	}
	if reader, ok := src.reader.(managedReader); ok {
		page.NextPollAt, failure, page.ResyncRequired = reader.Schedule(pos, page, err, now)
	}
	return page, failure
}

func (s *Service) managedSource(id, scope string) (registeredSource, eventStore, error) {
	src, found := s.lookupSource(id, scope)
	_, managed := src.reader.(managedReader)
	store, ok := s.store.(eventStore)
	if !found || !managed || !ok {
		return registeredSource{}, nil, apierr.Invalid("INVALID_EVENT_SOURCE", "Select an installed provider resource", nil)
	}
	return src, store, nil
}

// DiscoverLinear reads one operator-selected catalog page without changing poll positions.
func (s *Service) DiscoverLinear(ctx context.Context, scope, kind, after string) (domain.LinearDiscovery, error) {
	src := s.sources[domain.LinearLabelSource+"@"+scope]
	r, ok := src.reader.(linearReader)
	if !ok || !src.spec.DiscoverLinear || !slices.Contains([]string{"workspace", "teams", "labels", "statuses"}, kind) ||
		src.spec.Resource == "discover" && kind != "workspace" || kind == "workspace" && after != "" || len(after) > 512 {
		return domain.LinearDiscovery{}, apierr.Invalid("INVALID_EVENT_SOURCE", "Select an installed Linear workspace and discovery kind", nil)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	now := s.clock().UTC()
	result, err := r.DiscoverLinear(ctx, kind, after)
	if err != nil {
		next, failure, _ := r.Schedule(domain.SourcePosition{}, domain.EventPage{}, err, now)
		return domain.LinearDiscovery{Health: domain.SourceHealth{CheckedAt: &now, Failure: failure, NextPollAt: next}}, nil
	}
	result.Health = domain.SourceHealth{CheckedAt: &now, SucceededAt: &now}
	return result, nil
}

// DiscoverWorkflows lists repositories or workflows without modifying
// subscription state. Provider errors share the same classification as probes.
func (s *Service) DiscoverWorkflows(ctx context.Context, scope, kind string, page int) (domain.WorkflowDiscovery, error) {
	src, ok := s.sources[domain.WorkflowRunSource+"@"+scope]
	r, supported := src.reader.(workflowReader)
	if !ok || !supported || !src.spec.DiscoverWorkflows || kind != "repositories" && kind != "workflows" || page < 1 || page > 200 {
		return domain.WorkflowDiscovery{}, apierr.Invalid("INVALID_EVENT_SOURCE", "Select an installed workflow repository and page", nil)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	now := s.clock().UTC()
	result, err := r.DiscoverWorkflows(ctx, kind, page)
	if err != nil {
		next, failure, _ := r.Schedule(domain.SourcePosition{}, domain.EventPage{}, err, now)
		return domain.WorkflowDiscovery{Health: domain.SourceHealth{CheckedAt: &now, Failure: failure, NextPollAt: next}}, nil
	}
	result.Health = domain.SourceHealth{CheckedAt: &now, SucceededAt: &now}
	return result, nil
}

// TestSource reads one row without changing the journal, saved health,
// baseline, subscriptions or dispatch queue. Never return the row or cursor.
func (s *Service) TestSource(ctx context.Context, id, scope string) (domain.SourceHealth, error) {
	src, store, err := s.managedSource(id, scope)
	if err != nil {
		return domain.SourceHealth{}, err
	}
	if src.spec.DiscoverLinear {
		result, err := s.DiscoverLinear(ctx, scope, "workspace", "")
		return result.Health, err
	}
	if src.spec.DiscoverWorkflows {
		result, err := s.DiscoverWorkflows(ctx, scope, "workflows", 1)
		return result.Health, err
	}
	health, err := store.AutomationSourceHealth(ctx, src.spec.Stream())
	if err != nil {
		return domain.SourceHealth{}, apierr.Internal("AUTOMATION_SOURCE_FAILED", "Failed to read source health")
	}
	now := s.clock().UTC()
	if health.Failure == "rate_limited" && health.NextPollAt != nil && now.Before(*health.NextPollAt) {
		return domain.SourceHealth{Failure: health.Failure, NextPollAt: health.NextPollAt}, nil
	}
	page, failure := readPage(ctx, src, domain.SourcePosition{}, now, time.Now().Add(5*time.Second), 1)
	result := domain.SourceHealth{CheckedAt: &now, Failure: failure}
	if failure == "" {
		result.SucceededAt = &now
	} else {
		result.NextPollAt = page.NextPollAt
	}
	return result, nil
}

// ResyncSource acknowledges one specific coverage gap for all subscribers.
func (s *Service) ResyncSource(ctx context.Context, id, scope string, gaps int64) (domain.SourceHealth, error) {
	src, store, err := s.managedSource(id, scope)
	if err != nil {
		return domain.SourceHealth{}, err
	}
	if err = store.ResyncAutomationSource(ctx, src.spec.Stream(), gaps); errors.Is(err, domain.ErrAutomationChanged) {
		return domain.SourceHealth{}, apierr.Conflict("SOURCE_CHANGED", "Refresh source health before resyncing", nil)
	}
	if err != nil {
		return domain.SourceHealth{}, apierr.Internal("AUTOMATION_SOURCE_FAILED", "Failed to resync source")
	}
	health, err := store.AutomationSourceHealth(ctx, src.spec.Stream())
	if err != nil {
		return domain.SourceHealth{}, apierr.Internal("AUTOMATION_SOURCE_FAILED", "Failed to read source health")
	}
	return health, nil
}

func (s *Service) collectEvents(ctx context.Context, now time.Time) error {
	if s.mergeReader == nil && len(s.sources) == 0 && len(s.projectReaders) == 0 {
		return nil
	}
	store, ok := s.store.(eventStore)
	if !ok {
		return errors.New("automation event storage unavailable")
	}
	// Bound source time independently from ordinary timer and manual work.
	deadline := time.Now().Add(5 * time.Second)
	var problems []error
	streams, err := store.SubscribedAutomationStreams(ctx, false)
	if err != nil {
		problems = append(problems, err)
	}
	for _, stream := range streams {
		id, scope, _ := strings.Cut(stream, "@")
		src, ok := s.lookupSource(id, scope)
		if !ok {
			continue
		}
		if time.Now().After(deadline) {
			break
		}
		if err := pollSource(ctx, store, src, now, deadline); err != nil {
			problems = append(problems, err)
		}
	}
	problems = append(problems, store.MatchAutomationEvents(ctx, now, checkLimit, eventQueueLimit, s.matchEvent))
	return errors.Join(problems...)
}

func (s *Service) validateTrigger(ctx context.Context, t *domain.AutomationTrigger, target string, timerFields bool) (*domain.AutomationTrigger, error) {
	if t == nil || t.Kind == "timer" && t.Permission == "" && t.Source == "" && t.Scope == "" && t.Match == "" && len(t.Filters) == 0 {
		return nil, nil
	}
	if timerFields || !domain.RestrictedAutomation(target) {
		return nil, apierr.Invalid("INVALID_EVENT_TRIGGER", "Event subscriptions require an unattended Chat definition without timer fields", nil)
	}
	if _, err := s.source(*t); err != nil {
		return nil, err
	}
	if t.Source == domain.AOMergeSource {
		store, ok := s.store.(eventStore)
		if !ok {
			return nil, apierr.Internal("AUTOMATION_SOURCE_FAILED", "Repository catalog unavailable")
		}
		repos, err := store.AutomationRepositories(ctx)
		if err != nil {
			return nil, apierr.Internal("AUTOMATION_SOURCE_FAILED", "Failed to read repositories")
		}
		if !slices.Contains(repos, t.Scope) {
			return nil, apierr.Invalid("INVALID_EVENT_TRIGGER", "Select a source repository", nil)
		}
	}
	if s.projectReaders[t.Source] != nil && t.Scope != domain.StandaloneTaskScope {
		project, found, err := s.store.GetProject(ctx, t.Scope)
		if err != nil {
			return nil, apierr.Internal("AUTOMATION_SOURCE_FAILED", "Failed to read source project")
		}
		if !found || !project.ArchivedAt.IsZero() {
			return nil, apierr.Invalid("INVALID_EVENT_TRIGGER", "Select an active source project", nil)
		}
	}
	// Match the persisted JSON representation before revision comparison.
	if len(t.Filters) == 0 {
		normalized := *t
		normalized.Filters = nil
		return &normalized, nil
	}
	return t, nil
}
