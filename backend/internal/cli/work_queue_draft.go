package cli

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func draftPath(project, item string) (string, error) {
	if project == "" {
		project = strings.TrimSpace(os.Getenv("AO_PROJECT_ID"))
	}
	if callerSession() == "" || project == "" || strings.TrimSpace(item) == "" || len(item) > 128 {
		return "", usageError{fmt.Errorf("a work item ID, AO_SESSION_ID and --project or AO_PROJECT_ID are required")}
	}
	return "projects/" + url.PathEscape(project) + "/work-queue/drafts/" + url.PathEscape(item), nil
}

func addWorkQueueDraftCommands(parent *cobra.Command, c *commandContext, project *string) {
	parent.AddCommand(&cobra.Command{Use: "read <item-id>", Short: "Read a draft or pending item, revision and attachment paths", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		path, err := draftPath(*project, args[0])
		if err != nil {
			return err
		}
		var out any
		if err := c.getJSON(cmd.Context(), path, &out); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), out)
	}})
	parent.AddCommand(newWorkQueueEditCommand(c, project))
	addDraftTransitions(parent, c, project, false)
	var revision int64
	var yes bool
	del := &cobra.Command{Use: "delete <item-id>", Short: "Delete an unadmitted draft at an explicit revision", Long: "Delete only a planning draft. Requires confirmation or --yes. A retry after deletion returns WORK_ITEM_NOT_FOUND; it never recreates an item. Revision conflicts require inspection, not automatic retry.", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		path, err := draftPath(*project, args[0])
		if err != nil {
			return err
		}
		if revision < 1 {
			return usageError{fmt.Errorf("--revision must be positive")}
		}
		if !yes {
			accepted, err := confirm(cmd.InOrStdin(), cmd.OutOrStdout(), fmt.Sprintf("Delete draft %q at revision %d?", args[0], revision), false)
			if err != nil {
				return err
			}
			if !accepted {
				return writeJSON(cmd.OutOrStdout(), map[string]any{"id": args[0], "deleted": false})
			}
		}
		var out any
		if err := c.deleteJSON(cmd.Context(), path+"?revision="+strconv.FormatInt(revision, 10), &out); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), out)
	}}
	del.Flags().Int64Var(&revision, "revision", 0, "Revision from work-queue read (required)")
	del.Flags().BoolVarP(&yes, "yes", "y", false, "Confirm deletion without prompting")
	parent.AddCommand(del)
}

func validateDraftDependencies(item string, ids []string) error {
	if len(ids) > 1000 {
		return usageError{fmt.Errorf("choose at most 1,000 dependencies")}
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !domain.ValidCoordinationRequestID(id) || id == item || seen[id] {
			return usageError{fmt.Errorf("--depends-on requires distinct valid item IDs other than this item, got %q", id)}
		}
		seen[id] = true
	}
	return nil
}

func newWorkQueueEditCommand(c *commandContext, project *string) *cobra.Command {
	var revision int64
	var title, description, descriptionFile, category, lane string
	var add, remove, keep []string
	var dependencies, workflows []string
	var clearWorkflow bool
	var clearFiles, clearDependencies bool
	cmd := &cobra.Command{Use: "edit <item-id>", Short: "Partially edit an authorized planning draft", Long: "Edit only supplied fields at --revision. Omit workflow flags to preserve the saved choice. Use mark-pending separately when authorized. Omit dependency flags to keep all links. Repeat --depends-on to replace the entire set or use --clear-dependencies to remove all links. Omitted attachment options preserve all files. --attach adds files; --remove-attachment removes exact saved paths. --keep-attachment replaces the retained set with the listed paths; --clear-attachments retains none. Either replacement option can be combined with --attach. Bounds: 8 resulting files and 10 MiB of new uploads. Conflicts are never retried with a fresh revision.", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		path, err := draftPath(*project, args[0])
		if err != nil {
			return err
		}
		if revision < 1 {
			return usageError{fmt.Errorf("--revision must be positive")}
		}
		if cmd.Flags().Changed("description") && cmd.Flags().Changed("description-file") {
			return usageError{fmt.Errorf("choose --description or --description-file")}
		}
		if (clearFiles && len(keep) > 0) || (len(remove) > 0 && (clearFiles || len(keep) > 0)) {
			return usageError{fmt.Errorf("choose removal, keep-list replacement or clear")}
		}
		body := map[string]any{"revision": revision}
		ref, err := draftWorkflow(workflows)
		if err != nil {
			return err
		}
		if clearWorkflow && ref != "" {
			return usageError{fmt.Errorf("choose --workflow or --clear-workflow")}
		}
		if clearWorkflow || ref != "" {
			body["workflowRef"] = ref
		}
		if clearDependencies && len(dependencies) > 0 {
			return usageError{fmt.Errorf("choose --depends-on or --clear-dependencies")}
		}
		if clearDependencies {
			body["dependencyIds"] = []string{}
		} else if len(dependencies) > 0 {
			if err := validateDraftDependencies(args[0], dependencies); err != nil {
				return err
			}
			body["dependencyIds"] = dependencies
		}
		for _, field := range []struct{ flag, key, value string }{{"title", "title", title}, {"category", "category", category}, {"lane", "laneId", lane}} {
			if cmd.Flags().Changed(field.flag) {
				if strings.TrimSpace(field.value) == "" {
					return usageError{fmt.Errorf("--%s must not be empty", field.flag)}
				}
				body[field.key] = field.value
			}
		}
		if cmd.Flags().Changed("title") {
			if err := domain.ValidateWorkQueueTitle(title); err != nil {
				return usageError{err}
			}
		}
		if cmd.Flags().Changed("category") {
			if err := domain.ValidateWorkQueueCategory(category); err != nil {
				return usageError{err}
			}
		}
		if cmd.Flags().Changed("description-file") {
			if descriptionFile == "" {
				return usageError{fmt.Errorf("--description-file must not be empty")}
			}
			data, err := readQueueDraftFile(descriptionFile, 102400)
			if err != nil {
				return err
			}
			description = string(data)
		}
		if cmd.Flags().Changed("description") || cmd.Flags().Changed("description-file") {
			if err := domain.ValidateWorkQueuePrompt(description); err != nil {
				return usageError{err}
			}
			body["description"] = description
		}
		if len(add) > 0 || len(remove) > 0 || len(keep) > 0 || clearFiles {
			uploads, err := readQueueDraftAttachments(add)
			if err != nil {
				return err
			}
			// Read only to construct a file list; never adopt a newer revision.
			var saved struct {
				Item domain.WorkQueueItem `json:"item"`
			}
			if err := c.getJSON(cmd.Context(), path, &saved); err != nil {
				return err
			}
			if saved.Item.Revision != revision {
				return fmt.Errorf("WORK_QUEUE_CHANGED: draft revision changed; read and review it before editing")
			}
			available := map[string]bool{}
			for _, a := range saved.Item.Attachments {
				available[a.Path] = true
			}
			for _, refs := range [][]string{remove, keep} {
				seen := map[string]bool{}
				for _, ref := range refs {
					if !available[ref] || seen[ref] {
						return usageError{fmt.Errorf("unknown or duplicate attachment path %q", ref)}
					}
					seen[ref] = true
				}
			}
			files := make([]queueDraftAttachment, 0)
			if len(keep) > 0 {
				for _, ref := range keep {
					files = append(files, queueDraftAttachment{Path: ref})
				}
			} else if !clearFiles {
				removed := map[string]bool{}
				for _, ref := range remove {
					removed[ref] = true
				}
				for _, a := range saved.Item.Attachments {
					if !removed[a.Path] {
						files = append(files, queueDraftAttachment{Path: a.Path})
					}
				}
			}
			files = append(files, uploads...)
			if len(files) > 8 {
				return usageError{fmt.Errorf("the resulting draft can contain at most 8 files")}
			}
			body["attachments"] = files
		}
		if len(body) == 1 {
			return usageError{fmt.Errorf("provide at least one field or attachment edit")}
		}
		var out any
		if err := c.putJSON(cmd.Context(), path, body, &out); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), out)
	}}
	cmd.Flags().Int64Var(&revision, "revision", 0, "Revision from work-queue read (required)")
	cmd.Flags().StringArrayVar(&workflows, "workflow", nil, "Propose one built-in or published project workflow `REF` (e.g. ao.implementation@1) for the saved task type")
	cmd.Flags().BoolVar(&clearWorkflow, "clear-workflow", false, "Restore the Default workflow choice")
	cmd.Flags().StringVar(&title, "title", "", "Replace the title")
	cmd.Flags().StringVar(&description, "description", "", "Replace the description")
	cmd.Flags().StringVar(&descriptionFile, "description-file", "", "Read a replacement description from a UTF-8 file (100 KiB maximum)")
	cmd.Flags().StringVar(&category, "category", "", "feature, bug, chore or other")
	cmd.Flags().StringVar(&lane, "lane", "", "Move to this project lane ID")
	cmd.Flags().StringArrayVar(&dependencies, "depends-on", nil, "Replace prerequisites with `ITEM_ID` from any lane in this project (repeatable)")
	cmd.Flags().BoolVar(&clearDependencies, "clear-dependencies", false, "Remove all prerequisites")
	cmd.Flags().StringArrayVar(&add, "attach", nil, "Add a file; repeat for multiple uploads")
	cmd.Flags().StringArrayVar(&remove, "remove-attachment", nil, "Remove an exact saved attachment path; repeat as needed")
	cmd.Flags().StringArrayVar(&keep, "keep-attachment", nil, "Replace retained files with these exact saved paths; repeat as needed")
	cmd.Flags().BoolVar(&clearFiles, "clear-attachments", false, "Remove all saved attachments (combine with --attach to replace all)")
	return cmd
}

func addDraftTransitions(parent *cobra.Command, c *commandContext, project *string, scheduled bool) {
	for _, action := range []struct{ name, help string }{
		{"mark-pending", "Make a draft eligible to run with its saved settings when authorized"},
		{"return-to-draft", "Remove pending work from scheduling before pickup so it can be edited"},
	} {
		if scheduled && action.name != "mark-pending" {
			continue
		}
		var revision int64
		cmd := &cobra.Command{
			Use: action.name + " <item-id>", Short: action.help, Args: taskAgentArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				path, err := draftPath(*project, args[0])
				if err != nil {
					return err
				}
				if revision < 1 {
					return usageError{fmt.Errorf("--revision must be positive")}
				}
				body := map[string]any{"revision": revision, "transition": action.name}
				var out any
				if err := c.putJSON(cmd.Context(), path, body, &out); err != nil {
					return err
				}
				return writeJSON(cmd.OutOrStdout(), out)
			},
		}
		cmd.Flags().Int64Var(&revision, "revision", 0, "Item revision from the creation receipt or work-queue read (required)")
		parent.AddCommand(cmd)
	}
}
