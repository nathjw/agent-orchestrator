package cli

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// These DTOs mirror the restricted daemon request without execution settings.
type queueDraftAttachment struct {
	Path     string `json:"path,omitempty"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}
type queueAgentDraft struct {
	WorkflowRef     string                 `json:"workflowRef,omitempty"`
	ClientRequestID string                 `json:"clientRequestId"`
	Title           string                 `json:"title,omitempty"`
	Description     string                 `json:"description"`
	Attachments     []queueDraftAttachment `json:"attachments,omitempty"`
	Category        string                 `json:"category,omitempty"`
	LaneID          string                 `json:"laneId,omitempty"`
	DependencyIDs   []string               `json:"dependencyIds,omitempty"`
}

func draftWorkflow(refs []string) (string, error) {
	if len(refs) == 0 {
		return "", nil
	}
	if len(refs) != 1 || !domain.ValidWorkflowRevision(refs[0]) {
		return "", usageError{fmt.Errorf("provide one --workflow ID@REVISION, for example ao.implementation@1")}
	}
	return refs[0], nil
}

func newWorkQueueRaiseCommand(c *commandContext, project *string) *cobra.Command {
	var in queueAgentDraft
	var descriptionFile string
	var attachments, workflows []string
	cmd := &cobra.Command{Use: "raise", Short: "Raise an agent-authored draft for human review", Long: "Save a draft in your project with its saved defaults. Drafts cannot start until marked pending. Use mark-pending separately when authorized. You can propose the brief, files, category, lane, dependencies and a compatible workflow revision. Reuse --request-id only for an exact retry. Deleted work item IDs are retired; use a fresh request ID for a new proposal.", Args: noArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("description") && cmd.Flags().Changed("description-file") {
			return usageError{fmt.Errorf("choose --description or --description-file")}
		}
		id := strings.TrimSpace(*project)
		if id == "" {
			id = strings.TrimSpace(os.Getenv("AO_PROJECT_ID"))
		}
		if callerSession() == "" || id == "" {
			return usageError{fmt.Errorf("raise requires an agent AO_SESSION_ID and --project or AO_PROJECT_ID")}
		}
		if !domain.ValidCoordinationRequestID(in.ClientRequestID) || len(in.ClientRequestID) > 64 {
			return usageError{fmt.Errorf("provide --request-id with a safe ID of at most 64 characters")}
		}
		if err := validateDraftDependencies("wq-"+in.ClientRequestID, in.DependencyIDs); err != nil {
			return err
		}
		if descriptionFile != "" {
			data, err := readQueueDraftFile(descriptionFile, 102400)
			if err != nil {
				return err
			}
			in.Description = string(data)
		}
		if err := domain.ValidateWorkQueuePrompt(in.Description); err != nil {
			return usageError{err}
		}
		if err := domain.ValidateWorkQueueTitle(in.Title); err != nil {
			return usageError{err}
		}
		if err := domain.ValidateWorkQueueCategory(in.Category); err != nil {
			return usageError{err}
		}
		ref, err := draftWorkflow(workflows)
		if err != nil {
			return err
		}
		in.WorkflowRef = ref
		files, err := readQueueDraftAttachments(attachments)
		if err != nil {
			return err
		}
		in.Attachments = files
		var out any
		if err := c.postSetupJSON(cmd.Context(), "projects/"+url.PathEscape(id)+"/work-queue/raise", in, &out); err != nil {
			// The daemon must check exact retries before rejecting a new blank title.
			var apiErr apiResponseError
			if strings.TrimSpace(in.Title) == "" && errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest && apiErr.ErrorBody.Code == "INVALID_WORK_QUEUE" {
				return usageError{err}
			}
			return err
		}
		return writeJSON(cmd.OutOrStdout(), out)
	}}
	cmd.Flags().StringVar(&in.ClientRequestID, "request-id", "", "Stable create identity; reuse only for an exact retry (required)")
	cmd.Flags().StringVar(&in.Title, "title", "", "Short title (required, up to 120 characters)")
	cmd.Flags().StringVar(&in.Description, "description", "", "Work item description")
	cmd.Flags().StringVar(&descriptionFile, "description-file", "", "Read the description from this UTF-8 file (up to 100 KiB)")
	cmd.Flags().StringVar(&in.Category, "category", "other", "feature, bug, chore or other")
	if mode := os.Getenv(agentcli.EnvAutomationQueue); mode == "draft" || mode == "pending" {
		cmd.Long = "Propose a Planning draft in the granted destination. Reuse the same request ID and brief on retry."
		cmd.Flags().StringVar(&in.LaneID, "lane", "", "Granted lane ID (required)")
		_ = cmd.MarkFlagRequired("lane")
	} else {
		cmd.Flags().StringArrayVar(&workflows, "workflow", nil, "Propose one built-in or published project workflow `REF` (e.g. ao.implementation@1) for the default task type")
		cmd.Flags().StringArrayVar(&attachments, "attach", nil, "Attach a file; repeat up to 8 times, 10 MiB combined")
		cmd.Flags().StringVar(&in.LaneID, "lane", "", "Lane ID (defaults to the project's first lane; see work-queue list)")
		cmd.Flags().StringArrayVar(&in.DependencyIDs, "depends-on", nil, "Require `ITEM_ID` from any lane in this project to succeed (repeatable)")
	}
	return cmd
}

func readQueueDraftFile(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, usageError{fmt.Errorf("%s must be a regular file", path)}
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, usageError{fmt.Errorf("%s exceeds the remaining upload limit (%d bytes)", path, limit)}
	}
	return data, nil
}

func readQueueDraftAttachments(attachments []string) ([]queueDraftAttachment, error) {
	var files []queueDraftAttachment
	if len(attachments) > 8 {
		return nil, usageError{fmt.Errorf("attach at most 8 files")}
	}
	// Base64 plus JSON must fit the scoped transport's 16 MiB request limit.
	remaining := int64(10 << 20)
	for _, path := range attachments {
		data, err := readQueueDraftFile(path, remaining)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, usageError{fmt.Errorf("attachment %s is empty", path)}
		}
		remaining -= int64(len(data))
		media := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
		if media == "" {
			media = http.DetectContentType(data)
		}
		if parsed, _, err := mime.ParseMediaType(media); err == nil {
			media = parsed
		}
		files = append(files, queueDraftAttachment{Name: filepath.Base(path), MimeType: media, Data: base64.StdEncoding.EncodeToString(data)})
	}
	return files, nil
}
