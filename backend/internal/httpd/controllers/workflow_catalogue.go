package controllers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type WorkflowRunQuery struct {
	DraftFor       string `query:"draftFor,omitempty" description:"Request the original question for a new unsent draft from this exact ended run."`
	BeforeRevision int64  `query:"beforeRevision,omitempty" description:"Read earlier journal entries before this revision, without controls."`
	KnownSnapshot  string `query:"knownSnapshot,omitempty" description:"Omit static topology if this exact snapshot is still available."`
}

type WorkflowEdit struct {
	Launch     *flow.LaunchCheck       `json:"launch,omitempty"`
	MoveFrom   *flow.DraftOrigin       `json:"moveFrom,omitempty"`
	Review     *flow.ReviewerSelection `json:"review,omitempty"`
	Operation  string                  `json:"operation" enum:"copy,draft,preview,validate,publish,parse,replaceReview"`
	Base       string                  `json:"base,omitempty"`
	Definition flow.Definition         `json:"definition"`
}

// Only an omitted launch is a structural preview. Check presence at the wire
// boundary so zero and false are ordinary values everywhere below it.
func decodeWorkflowEdit(r *http.Request, in *WorkflowEdit) error {
	body := struct {
		*WorkflowEdit
		Launch jsontext.Value `json:"launch"`
	}{WorkflowEdit: in}
	if err := json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)); err != nil {
		return errors.New("Invalid workflow request. For launch previews send fileCount (0–8) and promptProvided (true or false).")
	}
	if body.Launch == nil {
		return nil
	}
	var wire struct {
		Task           domain.TaskType `json:"taskType"`
		Queued         *bool           `json:"queued"`
		Merge          *bool           `json:"autoMerge"`
		Draft          *bool           `json:"draft"`
		FileCount      *int            `json:"fileCount"`
		PromptProvided *bool           `json:"promptProvided"`
	}
	if in.Operation != "preview" || json.Unmarshal(body.Launch, &wire, json.RejectUnknownMembers(true)) != nil ||
		wire.Task == "" || wire.Task.Validate() != nil || wire.Queued == nil || wire.Merge == nil || wire.Draft == nil ||
		wire.FileCount == nil || wire.PromptProvided == nil ||
		*wire.FileCount < 0 || *wire.FileCount > attachmentstore.MaxFiles {
		return errors.New("Use launch only with preview. Send taskType, queued, autoMerge, draft, fileCount (0–8) and promptProvided. Include false values.")
	}
	in.Launch = &flow.LaunchCheck{
		Task: wire.Task, Queued: *wire.Queued, Merge: *wire.Merge, Draft: *wire.Draft,
		FileCount: *wire.FileCount, PromptProvided: *wire.PromptProvided,
	}
	return nil
}

// WorkflowCatalogueQuery opts in to archived definitions for inspection and exact selections.
type WorkflowCatalogueQuery struct {
	LaunchOnly      bool `query:"launchOnly,omitempty" description:"Only active published task entry points, without authoring sources."`
	IncludeArchived bool `query:"includeArchived,omitempty" description:"Return archived versions separately for inspection and saved references."`
}

type WorkflowCatalogue struct {
	DelegateReaderKeys bool                         `json:"delegateReaderKeys,omitempty" description:"Project task delegation checks workflowReaderKey against the current reader settings."`
	LaunchInputs       bool                         `json:"launchInputs,omitempty" description:"Checks fileCount and promptProvided together on launch previews."`
	LaunchChecks       bool                         `json:"launchChecks,omitempty" description:"Accepts launch metadata on a workflow preview and checks the selected published task."`
	Reserved           []string                     `json:"reserved,omitempty"`
	Retired            []string                     `json:"retired,omitempty"`
	MaxExpanded        int                          `json:"maxExpanded,omitempty"`
	MaxDepth           int                          `json:"maxDepth,omitempty"`
	Management         bool                         `json:"management,omitempty"`
	Archived           []flow.Definition            `json:"archived,omitempty"`
	ArchivedCalls      map[string]flow.CallContract `json:"archivedCalls,omitempty"`
	Calls              map[string]flow.CallContract `json:"calls,omitempty"`
	Records            map[string]map[string]string `json:"records,omitempty"`
	Contracts          []flow.NodeContract          `json:"contracts"`
	Definitions        []flow.Definition            `json:"definitions"`
	Examples           []flow.Definition            `json:"examples"`
	Replacement        string                       `json:"replacement"`
	Templates          []flow.Template              `json:"templates,omitempty"`
}

func workflowControl(w http.ResponseWriter, r *http.Request, result any, err error) {
	if err != nil {
		var diagnostic flow.Diagnostic
		if errors.As(err, &diagnostic) {
			envelope.WriteAPIError(w, r, 409, "conflict", "WORKFLOW_DIAGNOSTIC", diagnostic.Error(), diagnostic.Details())
			return
		}
		envelope.WriteAPIError(w, r, 409, "conflict", "WORKFLOW_CONFLICT", err.Error(), nil)
		return
	}
	envelope.WriteJSON(w, 200, result)
}

// A publisher is an operator confirmation, never an agent-supplied
// replacement for the host's identity or the approved queue selection.
func allowWorkflowPublisher(w http.ResponseWriter, r *http.Request) bool {
	ctx := r.Context()
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		envelope.WriteAPIError(w, r, http.StatusForbidden, "forbidden", "WORKFLOW_CONTROL", "Confirm the GitHub publisher on an operator connection", nil)
		return false
	}
	return true
}

func (c *SessionsController) manageWorkflow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if c.Workflows == nil || caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		envelope.WriteAPIError(w, r, 403, "forbidden", "WORKFLOW_CONTROL", "Workflow control requires an operator connection", nil)
		return
	}
	var in flow.LibraryRequest
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_WORKFLOW", "Invalid library request", nil)
		return
	}
	result, err := c.Workflows.Store.ManageWorkflow(ctx, queueProject(r), in)
	workflowControl(w, r, result, err)
}

func (c *SessionsController) workflowAPI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if c.Workflows != nil && caller.HasAgentScope(ctx) {
		c.agentWorkflowAPI(w, r)
		return
	}
	if c.Workflows == nil || caller.From(ctx) != "" || r.Header.Get(caller.Header) != "" {
		envelope.WriteAPIError(w, r, 403, "forbidden", "WORKFLOW_CONTROL", "Workflow control requires an operator connection", nil)
		return
	}
	if id := sessionID(r); id != "" {
		var input *svc.GateInput
		if r.Method == http.MethodPost {
			input = &svc.GateInput{}
			if err := decodeJSONStrict(r, input); err != nil {
				envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_DECISION", "Invalid decision", nil)
				return
			}
		}
		var v svc.Inspection
		var err error
		if r.Method == http.MethodGet && r.URL.Query().Has("beforeRevision") {
			before, parseErr := strconv.ParseInt(r.URL.Query().Get("beforeRevision"), 10, 64)
			if parseErr != nil || before < 1 {
				envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_REVISION", "Expected a positive revision", nil)
				return
			}
			v, err = c.Workflows.InspectHistory(ctx, id, before)
		} else if r.Method == http.MethodGet && r.URL.Query().Has("draftFor") {
			v, err = c.Workflows.InspectDraft(ctx, id, r.URL.Query().Get("draftFor"))
		} else {
			v, err = c.Workflows.InspectRun(ctx, id, input)
		}
		if r.Method == http.MethodGet && v.GraphAvailable && r.URL.Query().Get("knownSnapshot") == v.Snapshot {
			v.Topology = nil
		}
		workflowControl(w, r, v, err)
		return
	}
	project := queueProject(r)
	if r.Method == http.MethodPost {
		var in WorkflowEdit
		if err := decodeWorkflowEdit(r, &in); err != nil {
			envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_WORKFLOW", err.Error(), nil)
			return
		}
		if in.Launch != nil {
			if in.Review == nil {
				in.Review = &flow.ReviewerSelection{}
			}
			in.Review.Launch = in.Launch
		}
		v, err := c.Workflows.Store.EditWorkflowDocument(ctx, project, in.Operation, in.Base, in.Definition, in.Review, in.MoveFrom)
		workflowControl(w, r, v, err)
		return
	}
	docs, err := c.Workflows.Store.WorkflowDefinitions(ctx, project)
	calls := map[string]flow.CallContract{}
	for i, d := range docs {
		if doc, e := flow.Import(d.Source); e == nil {
			docs[i].Document = doc.Canonical()
		}
		if d.Published {
			if def, contract, e := flow.CatalogueEntry(d, docs); e == nil {
				docs[i], calls[d.Ref] = def, contract
			} else {
				docs[i].InspectionIssue = e.Error()
				docs[i].TaskType = ""
			}
		}
	}
	// Compile against every exact source before partitioning discovery.
	active := make([]flow.Definition, 0, len(docs))
	var archived []flow.Definition
	hidden := map[string]flow.CallContract{}
	for _, d := range docs {
		if d.Published && d.Family != nil && d.Family.Archived {
			archived = append(archived, d)
			if contract, ok := calls[d.Ref]; ok {
				hidden[d.Ref] = contract
				delete(calls, d.Ref)
			}
		} else {
			active = append(active, d)
		}
	}
	if r.URL.Query().Get("launchOnly") == "true" {
		entries := make([]flow.Definition, 0, len(active))
		for _, d := range active {
			if d.Published && d.TaskType != "" && d.InspectionIssue == "" && !d.NeedsDeliverable {
				d.Source, d.Document = "", ""
				entries = append(entries, d)
			}
		}
		workflowControl(w, r, WorkflowCatalogue{LaunchChecks: true, LaunchInputs: true, Definitions: entries, Contracts: []flow.NodeContract{}, Examples: []flow.Definition{}}, err)
		return
	}
	result := WorkflowCatalogue{
		DelegateReaderKeys: true, LaunchChecks: true, LaunchInputs: true, Management: true, Calls: calls, Records: flow.RecordContracts(), Contracts: flow.Contracts(),
		Definitions: active, Examples: flow.ExampleDefinitions(), Replacement: flow.ReviewReplacement(),
	}
	templates := flow.PublishedTemplates(docs)
	for _, t := range flow.TemplateSummaries(templates, true) {
		// Project only the portable definition and its reachable data types.
		preview, e := flow.PreviewTemplate(t.Ref, templates[t.Ref].Source)
		if e != nil {
			continue
		}
		t.Source = preview.Copy.Source(t.Ref)
		result.Templates = append(result.Templates, t)
	}
	result.MaxExpanded, result.MaxDepth = flow.AuthoringLimits()
	if err == nil {
		result.Reserved, err = c.Workflows.Store.ReservedWorkflowVersions(ctx, project)
	}
	if err == nil && r.URL.Query().Get("includeArchived") == "true" {
		result.Retired, err = c.Workflows.Store.RetiredWorkflowFamilies(ctx, project)
		result.Archived, result.ArchivedCalls = archived, hidden
	}
	workflowControl(w, r, result, err)
}

type WorkflowAgentRequest struct {
	Assignment string  `json:"assignment" minLength:"1" maxLength:"96"`
	Result     *string `json:"result,omitempty" maxLength:"262144"`
}
type WorkflowAgentResponse struct {
	Inputs   string `json:"inputs,omitempty"`
	Accepted bool   `json:"accepted"`
}

func (c *SessionsController) workflowAgent(w http.ResponseWriter, r *http.Request) {
	if c.Workflows == nil || !caller.HasAgentScope(r.Context()) {
		envelope.WriteAPIError(w, r, 403, "forbidden", "WORKFLOW_AGENT", "Use the assigned task agent CLI", nil)
		return
	}
	var in WorkflowAgentRequest
	if err := decodeJSONStrict(r, &in); err != nil || !domain.WorkflowAgentRequest(in.Assignment) {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_RESULT", "Supply the assignment from the current prompt and an optional result", nil)
		return
	}
	data, err := c.Workflows.AgentIO(r.Context(), sessionID(r), in.Assignment, in.Result)
	workflowControl(w, r, WorkflowAgentResponse{Inputs: data, Accepted: in.Result != nil && err == nil}, err)
}

// WorkflowAgentArtifactRequest identifies a byte offset in a bound Artifact ID.
type WorkflowAgentArtifactRequest struct {
	Assignment string `json:"assignment" minLength:"1" maxLength:"96"`
	Ref        string `json:"ref"`
	Offset     int    `json:"offset" minimum:"0"`
}

func (c *SessionsController) workflowAgentArtifact(w http.ResponseWriter, r *http.Request) {
	if c.Workflows == nil || !caller.HasAgentScope(r.Context()) {
		envelope.WriteAPIError(w, r, 403, "forbidden", "WORKFLOW_AGENT", "Use the assigned task agent CLI", nil)
		return
	}
	var in WorkflowAgentArtifactRequest
	if err := decodeJSONStrict(r, &in); err != nil || !domain.WorkflowAgentRequest(in.Assignment) || in.Ref == "" || in.Offset < 0 {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_ARTIFACT", "Supply the current assignment, artifact ID and nonnegative offset", nil)
		return
	}
	chunk, err := c.Workflows.AgentArtifact(r.Context(), sessionID(r), in.Assignment, in.Ref, in.Offset)
	if err != nil {
		workflowControl(w, r, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(chunk)
}

// Only the authenticated bridge receives these private projections. Never
// fall through to an operator operation or its response on a malformed call.
func (c *SessionsController) agentWorkflowAPI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	deny := func() {
		envelope.WriteAPIError(w, r, 403, "forbidden", "WORKFLOW_CONTROL", "Workflow operation unavailable to this agent", nil)
	}
	if caller.From(ctx) == "" || r.Header.Get(caller.Header) != "" && r.Header.Get(caller.Header) != caller.From(ctx) {
		deny()
		return
	}
	var result any
	var err error
	project := queueProject(r)
	id := sessionID(r)
	switch {
	case r.Method == http.MethodGet && r.ContentLength == 0:
		if id != "" {
			if r.URL.RawQuery != "" {
				deny()
				return
			}
			result, err = c.Workflows.InspectAgentRun(ctx, id)
		} else {
			if template, ok := flow.TemplateQuery(r.URL.RawQuery); ok {
				if !caller.AgentScopeMatches(ctx, caller.From(ctx), string(project)) {
					deny()
					return
				}
				result, err = c.Workflows.AgentTemplate(ctx, project, template)
				break
			}
			ref, example, ok := flow.AuthorQuery(r.URL.RawQuery)
			if !ok || !caller.AgentScopeMatches(ctx, caller.From(ctx), string(project)) {
				deny()
				return
			}
			result, err = c.Workflows.AgentCatalogue(ctx, project, ref, example)
		}
	case r.Method == http.MethodPost && id == "" && r.URL.RawQuery == "" && caller.AgentScopeMatches(ctx, caller.From(ctx), string(project)):
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		if e != nil {
			deny()
			return
		}
		in, e := flow.DecodeAgentEdit(data)
		if e != nil {
			deny()
			return
		}
		result, err = c.Workflows.AgentAuthor(ctx, project, in)
	default:
		deny()
		return
	}
	if errors.Is(err, store.ErrWorkflowScope) {
		deny()
		return
	}
	var diag flow.Diagnostic
	if errors.As(err, &diag) {
		envelope.WriteAPIError(w, r, 409, "conflict", "WORKFLOW_DIAGNOSTIC", diag.Error(), diag.Details())
		return
	}
	workflowControl(w, r, result, err)
}

func (c *SessionsController) workflowTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if c.Workflows == nil || caller.HasAgentScope(ctx) || caller.From(ctx) != "" || r.Header.Get(caller.Header) != "" {
		envelope.WriteAPIError(w, r, 403, "forbidden", "WORKFLOW_CONTROL", "Template management requires an operator connection", nil)
		return
	}
	var in flow.TemplateRequest
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_TEMPLATE", "Invalid agent template request", nil)
		return
	}
	result, err := c.Workflows.Store.AgentTemplates(ctx, queueProject(r), in)
	workflowControl(w, r, result, err)
}

func (c *SessionsController) workflowActivity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if c.Workflows == nil || caller.HasAgentScope(ctx) || caller.From(ctx) != "" || r.Header.Get(caller.Header) != "" {
		envelope.WriteAPIError(w, r, 403, "forbidden", "WORKFLOW_CONTROL", "Workflow activity requires an operator connection", nil)
		return
	}
	var in store.WorkflowActivityRequest
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_WORKFLOW", "Invalid workflow activity request", nil)
		return
	}
	page, err := c.Workflows.WorkflowActivity(ctx, queueProject(r), in)
	workflowControl(w, r, page, err)
}

// The simulation handler receives only the catalogue read capability.
// Keep the coordinator and all execution adapters out of its scope.
type simulationReader func(context.Context, domain.ProjectID) ([]flow.Definition, error)

func (c *SessionsController) simulationHandler() http.HandlerFunc {
	var read simulationReader
	if c.Workflows != nil && c.Workflows.Store != nil {
		read = c.Workflows.Store.SimulationDefinitions
	}
	return read.serve
}

func (read simulationReader) serve(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if read == nil || caller.HasAgentScope(ctx) || caller.From(ctx) != "" || r.Header.Get(caller.Header) != "" {
		envelope.WriteAPIError(w, r, 403, "forbidden", "WORKFLOW_CONTROL", "Workflow simulation requires an operator connection", nil)
		return
	}
	var in flow.SimulationRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 768<<10))
	if err != nil || !flow.DecodeSimulation(body, &in) {
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_WORKFLOW", "Invalid or oversized simulation request", nil)
		return
	}
	project := queueProject(r)
	docs, err := read(ctx, project)
	if err != nil {
		workflowControl(w, r, nil, err)
		return
	}
	trace, err := flow.Simulate(ctx, string(project), docs, in)
	workflowControl(w, r, trace, err)
}
