package cli

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/spf13/cobra"
)

func newWorkflowsCommand(c *commandContext) *cobra.Command {
	var project, ref, base, file, presets, output string
	var revision int64
	var example bool
	cmd := &cobra.Command{
		Use:   "workflows list|get|template|copy|draft|validate|preview|publish|run|decide|recheck|inputs|save|submit [session]",
		Short: "Manage project workflow revisions and inspect execution",
		Long: `Prepare a host draft for a person to publish in Workflows → Drafts.
Project leads and orchestrators can list, get, copy, draft, validate and preview.
Use template --ref ID@VERSION for a published agent contract.
Use get --ref ID@VERSION (--example for templates) to read source and revision.
Omit --file for structural checks of a saved ref on a scoped agent connection.
Scoped agents can omit --presets to retain draft overrides.
Operators must supply --presets on draft and publish to retain overrides.
run SESSION reads an existing run. Publication, decisions, rechecks and launch
consent require an operator. See ao guide workflows.`,
		Example: `  ao workflows list --project demo
  ao workflows copy --project demo --base ao.implementation@1 --ref team.build@1
  ao workflows get --project demo --ref team.build@1
  ao workflows draft --project demo --ref team.build@1 --revision 1 --file edited.yaml
  ao workflows validate --project demo --ref team.build@1 --revision 2
  ao workflows preview --project demo --ref team.build@1 --revision 2 --base ao.implementation@1
  ao workflows run demo-1`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) < 1 || len(args) > 2 {
				return usageError{fmt.Errorf("provide an operation and optional session")}
			}
			return nil
		}}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		op := args[0]
		var result json.RawMessage
		if example && op != "get" {
			return usageError{errors.New("--example requires get")}
		}
		read := func() ([]byte, error) {
			if file == "-" {
				return io.ReadAll(io.LimitReader(cmd.InOrStdin(), (256<<10)+1))
			}
			return os.ReadFile(file)
		}
		var err error
		if op == "inputs" || op == "submit" || op == "save" {
			id := os.Getenv("AO_SESSION_ID")
			if len(args) != 1 || id == "" {
				return usageError{fmt.Errorf("run inside the assigned task agent")}
			}
			if op == "save" {
				if ref == "" || output == "" || output == "-" {
					return usageError{errors.New("use ao workflows save --ref ARTIFACT_ID --output NEW_FILE")}
				}
				return c.saveWorkflowArtifact(cmd, id, ref, output)
			}
			body := map[string]string{}
			if op == "submit" {
				b, e := read()
				if e != nil || len(b) > 256<<10 || !json.Valid(b) {
					return usageError{fmt.Errorf("provide a single JSON object up to 256 KiB with --file")}
				}
				body["result"] = string(b)
			}
			var out struct {
				Inputs   string `json:"inputs"`
				Accepted bool   `json:"accepted"`
			}
			if err := c.postJSON(cmd.Context(), "sessions/"+url.PathEscape(id)+"/workflow/agent", body, &out); err != nil {
				return err
			}
			if op == "inputs" {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), out.Inputs)
				return err
			}
			return writeJSON(cmd.OutOrStdout(), map[string]bool{"accepted": out.Accepted})
		} else if op == "run" || op == "decide" || op == "recheck" {
			if len(args) != 2 {
				return usageError{fmt.Errorf("provide the session ID")}
			}
			id, e := normalizeSessionID(args[1])
			if e != nil {
				return e
			}
			path := "sessions/" + url.PathEscape(id) + "/workflow/run"
			if op == "run" && (file != "" || ref != "" || base != "" || revision != 0 || presets != "") {
				return usageError{errors.New("run reads a session and takes no control input")}
			}
			if op == "run" {
				err = c.getJSON(cmd.Context(), path, &result)
			} else {
				b, e := read()
				if e != nil || !json.Valid(b) {
					return usageError{fmt.Errorf("provide decision JSON with --file")}
				}
				var fields map[string]json.RawMessage
				if json.Unmarshal(b, &fields) != nil || fields == nil || fields["operation"] != nil {
					return usageError{fmt.Errorf("provide run, revision, key, evidence and requestId without operation")}
				}
				if op == "recheck" {
					fields["operation"] = json.RawMessage(`"recheck"`)
				}
				err = c.postJSON(cmd.Context(), path, fields, &result)
			}
		} else {
			if len(args) != 1 || project == "" || project == "." || project == ".." {
				return usageError{fmt.Errorf("provide --project")}
			}
			path := "projects/" + url.PathEscape(project) + "/workflows"
			_, scoped, transportErr := agentcli.Client(os.Getenv)
			if transportErr != nil {
				return transportErr
			}
			switch op {
			case "template":
				if !domain.ValidWorkflowRevision(ref) {
					return usageError{errors.New("provide --ref ID@VERSION")}
				}
				if scoped {
					err = c.getJSON(cmd.Context(), path+"?template="+url.QueryEscape(ref), &result)
				} else {
					err = c.postJSON(cmd.Context(), path+"/templates", flow.TemplateRequest{Operation: "get", Ref: ref}, &result)
				}
			case "get":
				if !domain.ValidWorkflowRevision(ref) || !scoped {
					return usageError{errors.New("get requires --ref ID@VERSION on a scoped agent connection")}
				}
				path += "?ref=" + url.QueryEscape(ref)
				if example {
					path += "&example=true"
				}
				err = c.getJSON(cmd.Context(), path, &result)
			case "list":
				err = c.getJSON(cmd.Context(), path, &result)
			case "copy", "draft", "validate", "preview", "publish":
				d := flow.AgentDocument{Ref: ref, Revision: revision}
				saved := scoped && (op == "validate" || op == "preview") && file == ""
				if saved && (ref == "" || presets != "") {
					return usageError{errors.New("use --ref for saved contents or --file for an in-memory check")}
				}
				if scoped && op == "draft" && revision != 0 && ref == "" {
					return usageError{errors.New("use --ref with --revision to identify the draft to edit")}
				}
				if op == "copy" && (file != "" || presets != "" || revision != 0) {
					return usageError{errors.New("copy creates a fresh draft from --base")}
				}
				if op != "copy" && !saved {
					b, e := read()
					if e != nil {
						return usageError{fmt.Errorf("read --file: %w", e)}
					}
					source := string(b)
					d.Source = &source
					if d.Ref == "" {
						if doc, e := flow.Import(source); e == nil {
							d.Ref, _ = doc.Fields["id"].(string)
						} else if scoped && op == "draft" {
							return fmt.Errorf("read YAML id: %w", e)
						}
						if scoped && op == "draft" && d.Ref == "" {
							return usageError{errors.New("a new draft needs a YAML id such as team.build@1")}
						}
					}
				} else if op == "copy" && (base == "" || ref == "") {
					return usageError{fmt.Errorf("provide --base and --ref")}
				}
				if presets != "" {
					b, e := os.ReadFile(presets)
					values, decodeErr := flow.DecodeAgentPresets(b)
					if e != nil || decodeErr != nil {
						return usageError{fmt.Errorf("provide a JSON array of presets")}
					}
					d.Presets = &values
				}
				err = c.postJSON(cmd.Context(), path, flow.AgentEdit{Operation: op, Definition: d, Base: base}, &result)
			default:
				return usageError{fmt.Errorf("unknown workflow operation %q", op)}
			}
		}
		if err != nil {
			var response apiResponseError
			if errors.As(err, &response) && response.ErrorBody.Code == "WORKFLOW_DIAGNOSTIC" {
				_ = writeJSON(cmd.OutOrStdout(), response.ErrorBody.Details)
			}
			return err
		}
		return writeJSON(cmd.OutOrStdout(), result)
	}
	f := cmd.Flags()
	f.BoolVar(&example, "example", false, "Read the example even if the same ref exists in the project")
	f.StringVar(&project, "project", "", "Project ID")
	f.StringVar(&ref, "ref", "", "Pinned workflow revision, or the assigned Artifact ID for save")
	f.StringVar(&output, "output", "", "New local file for save (never overwritten)")
	f.StringVar(&base, "base", "", "Copy or compare against a published revision such as "+domain.ImplementationWorkflow)
	f.StringVar(&file, "file", "", "Workflow YAML or decision/recheck JSON, - for standard input")
	f.StringVar(&presets, "presets", "", "File containing a JSON array of role presets. Use [] to clear overrides")
	f.Int64Var(&revision, "revision", 0, "Expected storage revision from get, omit for create only (distinct from @version)")
	return cmd
}

// Stage in the chosen directory. Neither the remote path nor the ID ever
// determines a filename. Link publishes only a complete, verified new file.
func (c *commandContext) saveWorkflowArtifact(cmd *cobra.Command, id, ref, output string) error {
	tmp, err := os.CreateTemp(filepath.Dir(output), ".ao-input-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	defer func() { _ = tmp.Close() }()

	path := "sessions/" + url.PathEscape(id) + "/workflow/agent/artifact"
	digest := sha256.New()
	dst := io.MultiWriter(tmp, digest)
	offset := 0
	for {
		chunk := rawAPIResponse{Limit: flow.ArtifactChunkBytes}
		if err := c.postJSON(cmd.Context(), path, map[string]any{"ref": ref, "offset": offset}, &chunk); err != nil {
			return err
		}
		if chunk.Data == nil || len(chunk.Data) > attachmentstore.MaxFileBytes-offset {
			return errors.New("missing or oversized workflow artifact response")
		}
		if _, err := dst.Write(chunk.Data); err != nil {
			return err
		}
		offset += len(chunk.Data)
		if len(chunk.Data) < flow.ArtifactChunkBytes {
			break
		}
	}
	if !strings.HasSuffix(ref, fmt.Sprintf("/%x", digest.Sum(nil))) {
		return errors.New("workflow artifact digest mismatch")
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := cmd.Context().Err(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), output); err != nil {
		return fmt.Errorf("save workflow artifact to a new file: %w", err)
	}
	return nil
}
