package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// AgentEdit is the private broker contract. Keep operator selections,
// publication flags and derived fields out even when explicitly zero.
type AgentEdit struct {
	Operation  string        `json:"operation"`
	Base       string        `json:"base,omitempty"`
	Definition AgentDocument `json:"definition"`
}

type AgentDocument struct {
	Ref      string    `json:"ref"`
	Revision int64     `json:"revision,omitempty"`
	Source   *string   `json:"source,omitempty"`
	Presets  *[]Preset `json:"presets,omitempty"`
}

func AuthorAllowed(s domain.SessionRecord) bool {
	return s.ProjectID != "" && s.TaskParentID == "" && (s.Kind == domain.KindWorker || s.Kind == domain.KindOrchestrator) &&
		(s.TaskType.WithDefault() == domain.TaskImplementation || s.TaskType == domain.TaskPlanning) &&
		!s.IsTerminated && s.Activity.State != domain.ActivityExited && !s.ExecutionBlocked() && !s.WorkQueueCancelled
}

func AuthorQuery(raw string) (ref string, example bool, ok bool) {
	if raw == "" {
		return "", false, true
	}
	q, err := url.ParseQuery(raw)
	ref = q.Get("ref")
	example = q.Get("example") == "true"
	return ref, example, err == nil && domain.ValidWorkflowRevision(ref) && len(q["ref"]) == 1 && (len(q) == 1 || example && len(q) == 2 && len(q["example"]) == 1)
}

var ErrAgentEdit = errors.New("expected copy, draft, validate or preview with only the applicable workflow fields")

func (in AgentEdit) Check() error {
	d := in.Definition
	if d.Revision < 0 || d.Ref != "" && !domain.ValidWorkflowRevision(d.Ref) || in.Base != "" && !domain.ValidWorkflowRevision(in.Base) ||
		d.Source != nil && len(*d.Source) > maxBytes || d.Presets != nil && len(*d.Presets) > 32 {
		return errors.New("invalid workflow ref, revision or document size")
	}
	switch in.Operation {
	case "copy":
		if in.Base != "" && d.Ref != "" && d.Revision == 0 && d.Source == nil && d.Presets == nil {
			return nil
		}
	case "draft":
		if in.Base == "" && d.Ref != "" && d.Source != nil {
			return nil
		}
	case "validate", "preview":
		if d.Source != nil || d.Ref != "" && d.Presets == nil {
			return nil
		}
	}
	return ErrAgentEdit
}

// Both transport and controller decode the same closed request. Reject
// ambiguous duplicate keys and nulls (especially presets, where [] clears).
func DecodeAgentEdit(data []byte) (AgentEdit, error) {
	var in AgentEdit
	if !strictAuthorInput(data, &in) {
		return in, ErrAgentEdit
	}
	return in, in.Check()
}

func DecodeAgentPresets(data []byte) ([]Preset, error) {
	var presets []Preset
	if !strictAuthorInput(data, &presets) {
		return nil, ErrAgentEdit
	}
	return presets, nil
}

func strictAuthorInput(data []byte, out any) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return false
	}
	return uniqueValue(json.NewDecoder(bytes.NewReader(data)))
}

func uniqueValue(dec *json.Decoder) bool {
	tok, err := dec.Token()
	if err != nil || tok == nil {
		return false
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return true
	}
	seen := map[string]bool{}
	for dec.More() {
		if delim == '{' {
			key, err := dec.Token()
			name, ok := key.(string)
			if err != nil || !ok || name != strings.ToLower(name) || seen[name] {
				return false
			}
			seen[name] = true
		}
		if !uniqueValue(dec) {
			return false
		}
	}
	_, err = dec.Token()
	return err == nil
}

func TemplateQuery(raw string) (string, bool) {
	q, err := url.ParseQuery(raw)
	ref := q.Get("template")
	return ref, err == nil && len(q) == 1 && len(q["template"]) == 1 && domain.ValidWorkflowRevision(ref)
}
