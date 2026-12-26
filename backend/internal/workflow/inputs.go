package workflow

import (
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// InputRequirement describes the port boundary. Expressions still see the
// original schema, including named records, enums and identity projections.
type InputRequirement struct {
	Type     string `json:"type"`
	NonBlank bool   `json:"nonBlank,omitempty"`
	MinItems *int   `json:"minItems,omitempty"`
}

type InputIssue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Minimum *int   `json:"minimum,omitempty"`
	Actual  *int   `json:"actual,omitempty"`
}

type InputIssues []InputIssue

func (issues InputIssues) Error() string {
	var messages []string
	for _, issue := range issues {
		messages = append(messages, issue.Path+": "+issue.Message)
	}
	return strings.Join(messages, " · ")
}

func (s *schemas) workflowInputs(fn *program) {
	fields := s.object("$.inputs", s.Fields["inputs"])
	fn.inputs = scope{}
	fn.requirements = map[string]InputRequirement{}
	for _, k := range keys(fields) {
		path, v := "$.inputs."+k, fields[k]
		desc, ok := v.(Record)
		var r InputRequirement
		if ok && desc["enum"] == nil {
			s.closed(path, desc, "type nonBlank minItems")
			name, ok := desc["type"].(string)
			if !ok || name == "" {
				s.reject(path+".type", "expected a type name", "input_type", "", "")
			}
			t := s.resolve(path+".type", name, 1)
			if t.optional {
				s.reject(path+".type", "Use shorthand for optional inputs. Constraints require a required port.", "optional_input", "", "")
			}
			if val, exists := desc["nonBlank"]; exists {
				if val != true || !textType.same(t) {
					s.reject(path+".nonBlank", "nonBlank must be true on Text", "non_blank", "Text", name)
				}
				r.NonBlank = true
			}
			if val, exists := desc["minItems"]; exists {
				limit := 32
				if t.displayType() == "Artifact[]" {
					limit = attachmentstore.MaxFiles
				}
				n, ok := val.(int)
				if t.elem == nil || !ok || n < 0 || n > limit {
					s.reject(path+".minItems", fmt.Sprintf("minItems needs a list and an integer from 0 to %d", limit), "min_items", fmt.Sprint(limit), fmt.Sprint(val))
				}
				r.MinItems = &n
			}
			fn.inputs[k] = t
		} else {
			fn.inputs[k] = s.resolve(path, v, 1)
		}
		r.Type = fn.inputs[k].displayType()
		fn.requirements[k] = r
	}
}

// A task supplies exactly one question and one list of immutable artifacts.
// Additional required values or ambiguous bindings need an explicit caller.
func (fn *program) taskPorts() (prompt, files string, ok bool) {
	var questions, attachments, optionalQuestions, optionalFiles []string
	ok = true
	for k, t := range fn.inputs {
		switch {
		case textType.same(t):
			questions = append(questions, k)
		case t.displayType() == "Artifact[]":
			attachments = append(attachments, k)
		case t.accepts(textType):
			optionalQuestions = append(optionalQuestions, k)
		case t.displayType() == "Artifact[]?":
			optionalFiles = append(optionalFiles, k)
		case !t.optional:
			ok = false
		}
	}
	// Optional shorthand still accepts a supplied task value. It must never
	// displace a required port or make an ambiguous binding look definite.
	if len(questions) == 0 {
		questions = optionalQuestions
	}
	if len(attachments) == 0 {
		attachments = optionalFiles
	}
	if len(questions) == 1 {
		prompt = questions[0]
	}
	if len(attachments) == 1 {
		files = attachments[0]
	}
	return prompt, files, ok && prompt != "" && files != ""
}

func (p Plan) TaskPrompt(inputs Record) string {
	if p.root == nil {
		return ""
	}
	key, _, _ := p.root.taskPorts()
	prompt, _ := inputs[key].(string)
	return prompt
}

func (p Plan) TaskInputs(prompt string, files []any) Record {
	question, attachments, _ := p.root.taskPorts()
	return Record{question: prompt, attachments: files}
}

func (r InputRequirement) issue(path string, blank bool, count int) InputIssues {
	if r.NonBlank && blank {
		return InputIssues{{Path: path, Code: "non_blank", Message: "Enter non-blank text."}}
	}
	if r.MinItems != nil && count < *r.MinItems {
		missing := *r.MinItems - count
		unit := "item"
		if r.Type == "Artifact[]" {
			unit = "file"
		}
		if missing != 1 {
			unit += "s"
		}
		return InputIssues{{Path: path, Code: "min_items", Message: fmt.Sprintf("Add %d more %s (%d of %d ready).", missing, unit, count, *r.MinItems), Minimum: r.MinItems, Actual: &count}}
	}
	return nil
}

func (fn *program) checkInputs(path string, inputs Record, assigned bool) error {
	if err := checked(record(fn.inputs), path, inputs); err != nil {
		if field, ok := err.(valueError); ok {
			return InputIssues{{Path: field.path, Code: field.code, Message: field.message}}
		}
		return err
	}
	if assigned {
		return fn.checkConstraints(path, inputs)
	}
	return nil
}

func (fn *program) checkConstraints(path string, inputs Record) error {
	var issues InputIssues
	for _, name := range keys(fn.requirements) {
		text, _ := inputs[name].(string)
		list, _ := inputs[name].([]any)
		issues = append(issues, fn.requirements[name].issue(path+"."+name, strings.TrimSpace(text) == "", len(list))...)
	}
	if len(issues) > 0 {
		return issues
	}
	return nil
}

// Advisory checks use only bounded metadata. Actual launches derive both
// values again from the original brief and accepted upload contents.
func (p Plan) AssignmentIssues(promptProvided bool, count int) InputIssues {
	q, f, ok := p.root.taskPorts()
	if !ok || count < 0 || count > attachmentstore.MaxFiles {
		return InputIssues{{Path: "$.inputs", Code: "invalid_assignment", Message: "Check the task inputs and attachment count."}}
	}
	issues := p.root.requirements[f].issue("$.inputs."+f, false, count)
	return append(issues, p.root.requirements[q].issue("$.inputs."+q, !promptProvided, 0)...)
}

func (p Plan) CheckAssignment(prompt string, count int) error {
	if issues := p.AssignmentIssues(strings.TrimSpace(prompt) != "", count); len(issues) > 0 {
		return issues
	}
	return nil
}

func QueueFileCount(files []domain.WorkQueueAttachment) int {
	seen := map[string]bool{}
	for _, file := range files {
		if strings.TrimSpace(file.Path) != "" && file.Bytes > 0 && file.Bytes <= attachmentstore.MaxFileBytes {
			seen[file.Path] = true
		}
	}
	return len(seen)
}
