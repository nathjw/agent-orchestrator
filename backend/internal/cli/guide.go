package cli

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"

	"github.com/spf13/cobra"
)

type guideDTO struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	When     string `json:"when"`
	Revision string `json:"revision"`
	Content  string `json:"content,omitempty"`
}

type guideListDTO struct {
	Guides []guideDTO `json:"guides"`
}

var guideTopicPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

func newGuideCommand(ctx *commandContext) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "guide [topic]",
		Short: "Read focused Orchestrator guidance, or list available topics",
		Long:  "Read one guide from the connected daemon. Guides explain procedure; they do not change this task's authority. Read only the relevant topic, not every guide at startup.",
		Args:  rangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				var result guideListDTO
				if err := ctx.getJSON(cmd.Context(), "guides", &result); err != nil {
					return err
				}
				if jsonOutput {
					return writeJSON(cmd.OutOrStdout(), result)
				}
				for _, g := range result.Guides {
					if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s — %s\n  %s\n", g.Topic, g.Title, g.When); err != nil {
						return err
					}
				}
				return nil
			}
			if !guideTopicPattern.MatchString(args[0]) {
				return usageError{fmt.Errorf("invalid guide topic; use ao guide to list topics")}
			}
			var result guideDTO
			if err := ctx.getJSON(cmd.Context(), "guides/"+url.PathEscape(args[0]), &result); err != nil {
				var response apiResponseError
				if errors.As(err, &response) && response.StatusCode == http.StatusNotFound && response.ErrorBody.Code == "GUIDE_NOT_FOUND" {
					return usageError{err}
				}
				return err
			}
			if jsonOutput {
				return writeJSON(cmd.OutOrStdout(), result)
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "Orchestrator guide: %s\nRevision: %s\n\n%s", result.Title, result.Revision, result.Content)
			return err
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output guide metadata and content as JSON")
	return cmd
}
