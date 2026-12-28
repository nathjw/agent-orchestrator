package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// agentPreset mirrors domain.AgentPreset without coupling CLI to controllers.
type agentPreset struct {
	UseMemories *bool       `json:"useMemories,omitempty"`
	Name        string      `json:"name"`
	Harness     string      `json:"harness"`
	AgentConfig agentConfig `json:"agentConfig"`
}

func (p agentPreset) launchModel() string {
	if p.AgentConfig.Model != "" {
		return p.AgentConfig.Model
	}
	// The spawn API uses model for native mode-list harnesses too (e.g. Amp).
	return p.AgentConfig.Mode
}

// A preset can retain an opt-in after switching to Claude Code. Apply the
// effective preference here so an explicit --use-memories still takes precedence.
func (p agentPreset) launchMemories() *bool {
	if p.UseMemories == nil {
		return nil
	}
	return new(*p.UseMemories && domain.AgentHarness(p.Harness).SupportsAOMemories())
}

type agentPresetList struct {
	Source    string        `json:"source"`
	ProjectID string        `json:"projectId,omitempty"`
	Agents    []agentPreset `json:"agents"`
}

func newAgentPresetCommand(ctx *commandContext) *cobra.Command {
	var project string
	var global bool
	cmd := &cobra.Command{Use: "agent-preset", Short: "Discover named General agent launch settings", Long: "Read named General agents from the daemon. Projects inherit host defaults unless they customize the list. Use --preset NAME on spawn or task-agent create; mode and tab name remain your choice."}
	cmd.PersistentFlags().StringVar(&project, "project", "", "Project ID (default: AO_PROJECT_ID or the invoking session's project)")
	cmd.PersistentFlags().BoolVar(&global, "global", false, "Read host defaults, ignoring project overrides")
	lookup := func(cmd *cobra.Command) (agentPresetList, error) {
		if global && project != "" {
			return agentPresetList{}, usageError{fmt.Errorf("--global and --project cannot be combined")}
		}
		id := project
		if !global && id == "" {
			id = strings.TrimSpace(os.Getenv("AO_PROJECT_ID"))
			if id == "" && strings.TrimSpace(os.Getenv("AO_SESSION_ID")) != "" {
				sess, err := ctx.fetchScopedSession(cmd.Context(), strings.TrimSpace(os.Getenv("AO_SESSION_ID")), "")
				if err != nil {
					return agentPresetList{}, err
				}
				id = sess.ProjectID
			}
		}
		if global {
			return ctx.loadAgentPresetsWithoutQueue(cmd.Context(), "")
		}
		return ctx.loadAgentPresets(cmd.Context(), id)
	}
	cmd.AddCommand(&cobra.Command{Use: "list", Short: "List effective presets and their source as JSON", Args: noArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		list, err := lookup(cmd)
		if err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), list)
	}})
	cmd.AddCommand(&cobra.Command{Use: "get <name>", Short: "Read one preset as JSON (name is case insensitive)", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		list, err := lookup(cmd)
		if err != nil {
			return err
		}
		preset, err := findAgentPreset(list, args[0])
		if err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), struct {
			Source    string `json:"source"`
			ProjectID string `json:"projectId,omitempty"`
			agentPreset
		}{list.Source, list.ProjectID, preset})
	}})
	return cmd
}

func (c *commandContext) loadAgentPresets(ctx context.Context, projectID string) (agentPresetList, error) {
	if sessionID := strings.TrimSpace(os.Getenv("AO_SESSION_ID")); sessionID != "" && projectID != "" && projectID == strings.TrimSpace(os.Getenv("AO_PROJECT_ID")) {
		var saved struct {
			Found  bool          `json:"found"`
			Agents []agentPreset `json:"agents"`
		}
		if err := c.getJSON(ctx, "sessions/"+url.PathEscape(sessionID)+"/work-queue-presets", &saved); err != nil {
			var oldDaemon apiResponseError
			if !errors.As(err, &oldDaemon) || (oldDaemon.StatusCode != http.StatusNotFound && oldDaemon.StatusCode != http.StatusNotImplemented) {
				return agentPresetList{}, err
			}
		}
		if saved.Found {
			return agentPresetList{Source: "work-queue", ProjectID: projectID, Agents: saved.Agents}, nil
		}
	}
	return c.loadAgentPresetsWithoutQueue(ctx, projectID)
}
func (c *commandContext) loadAgentPresetsWithoutQueue(ctx context.Context, projectID string) (agentPresetList, error) {
	result := agentPresetList{Source: "global", ProjectID: projectID, Agents: []agentPreset{}}
	if projectID != "" {
		project, err := c.fetchProjectDetails(ctx, projectID)
		if err != nil {
			return result, err
		}
		if project.ResolveError != "" {
			return result, fmt.Errorf("project %s is degraded: %s", projectID, project.ResolveError)
		}
		if project.Config != nil && project.Config.GeneralAgents != nil {
			result.Source, result.Agents = "project", *project.Config.GeneralAgents
			return result, nil
		}
	}
	var settings struct {
		GeneralAgents []agentPreset `json:"generalAgents"`
	}
	if err := c.getJSON(ctx, "settings", &settings); err != nil {
		return result, err
	}
	if settings.GeneralAgents != nil {
		result.Agents = settings.GeneralAgents
	}
	return result, nil
}

func findAgentPreset(list agentPresetList, name string) (agentPreset, error) {
	for _, preset := range list.Agents {
		if strings.EqualFold(preset.Name, strings.TrimSpace(name)) {
			return preset, nil
		}
	}
	return agentPreset{}, usageError{fmt.Errorf("general agent preset %q was not found (%s settings); run ao agent-preset list", name, list.Source)}
}

func validatePresetFlags(cmd *cobra.Command, preset string, flags ...string) error {
	if strings.TrimSpace(preset) == "" {
		if cmd.Flags().Changed("preset") {
			return usageError{fmt.Errorf("--preset requires a nonempty name")}
		}
		return nil
	}
	for _, flag := range flags {
		if cmd.Flags().Changed(flag) {
			return usageError{fmt.Errorf("--preset cannot be combined with --%s; edit the named preset or omit --preset", flag)}
		}
	}
	return nil
}
