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

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/spf13/cobra"
)

func newWorkflowsCommand(c *commandContext) *cobra.Command {
	var project, ref, base, file, presets, output string
	var revision int64
	cmd := &cobra.Command{Use: "workflows list|copy|draft|validate|preview|publish|run|decide|recheck|inputs|save|submit [session]", Short: "Manage project workflow revisions and inspect execution", Args: func(cmd *cobra.Command, args []string) error {
		if len(args) < 1 || len(args) > 2 {
			return usageError{fmt.Errorf("provide an operation and optional session")}
		}
		return nil
	}}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		op := args[0]
		var result json.RawMessage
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
			switch op {
			case "list":
				err = c.getJSON(cmd.Context(), path, &result)
			case "copy", "draft", "validate", "preview", "publish":
				d := flow.Definition{Ref: ref, Revision: revision}
				if op != "copy" {
					b, e := read()
					if e != nil {
						return usageError{fmt.Errorf("read --file: %w", e)}
					}
					d.Source = string(b)
					if d.Ref == "" {
						if doc, e := flow.Import(d.Source); e == nil {
							d.Ref, _ = doc.Fields["id"].(string)
						}
					}
				} else if base == "" || ref == "" {
					return usageError{fmt.Errorf("provide --base and --ref")}
				}
				if presets != "" {
					b, e := os.ReadFile(presets)
					if e != nil || json.Unmarshal(b, &d.Presets) != nil {
						return usageError{fmt.Errorf("provide a JSON array of presets")}
					}
				}
				err = c.postJSON(cmd.Context(), path, map[string]any{"operation": op, "definition": d, "base": base}, &result)
			default:
				return usageError{fmt.Errorf("unknown workflow operation %q", op)}
			}
		}
		if err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), result)
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "Project ID")
	f.StringVar(&ref, "ref", "", "Pinned workflow revision, or the assigned Artifact ID for save")
	f.StringVar(&output, "output", "", "New local file for save (never overwritten)")
	f.StringVar(&base, "base", "", "Copy or compare against a published revision such as "+domain.ImplementationWorkflow)
	f.StringVar(&file, "file", "", "Workflow YAML or decision/recheck JSON, - for standard input")
	f.StringVar(&presets, "presets", "", "Role preset JSON file")
	f.Int64Var(&revision, "revision", 0, "Expected draft revision")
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
