package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

// These commands keep the task-agent API available to an orchestrator on explicit
// request. Merely creating a tab does not notify or prompt any other agent.
func newTaskAgentCommand(ctx *commandContext) *cobra.Command {
	cmd := &cobra.Command{Use: "task-agent", Short: "Manage independent agents sharing a task checkout"}
	list := &cobra.Command{Use: "list <task-id>", Short: "List named agents, including locked and archived history", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var result json.RawMessage
		if err := ctx.getJSON(cmd.Context(), "sessions/"+url.PathEscape(args[0])+"/task-agents", &result); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), result)
	}}
	list.Flags().Bool("json", false, "Output JSON (already the default)")
	cmd.AddCommand(list)
	cmd.AddCommand(&cobra.Command{Use: "terminal-history <agent-session-id>", Short: "Read retained Terminal output without starting the agent", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var result json.RawMessage
		if err := ctx.getJSON(cmd.Context(), "sessions/"+url.PathEscape(args[0])+"/task-agent/terminal-history", &result); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), result)
	}})
	var name, harness, model, effort, mode, approval, prompt, presetName string
	var useMemories bool
	var notification notificationOptions
	create := &cobra.Command{Use: "create <task-id>", Short: "Start a fresh independent agent in the task's shared checkout", Args: taskAgentArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if err := validatePresetFlags(cmd, presetName, "agent", "model", "effort", "permissions"); err != nil {
			return err
		}
		if err := notification.validate(false); err != nil {
			return err
		}
		if notification.policy == "on-completion" && strings.TrimSpace(prompt) == "" {
			return usageError{fmt.Errorf("--notify on-completion requires --prompt; use --notify none for an empty agent")}
		}
		name = strings.TrimSpace(name)
		if name == "" || utf8.RuneCountInString(name) > 100 {
			return usageError{fmt.Errorf("--name is required and must be at most 100 characters")}
		}
		if mode != "" && mode != "chat" && mode != "tui" {
			return usageError{fmt.Errorf("--mode must be chat or tui")}
		}
		if approval != "" && approval != "auto" && approval != "default" && approval != "accept-edits" && approval != "bypass-permissions" {
			return usageError{fmt.Errorf("unsupported --permissions value")}
		}
		var result json.RawMessage
		parent, err := ctx.fetchScopedSession(cmd.Context(), args[0], "")
		if err != nil {
			return err
		}
		var memories *bool
		if presetName != "" {
			list, err := ctx.loadAgentPresets(cmd.Context(), parent.ProjectID)
			if err != nil {
				return err
			}
			preset, err := findAgentPreset(list, presetName)
			if err != nil {
				return err
			}
			memories = preset.launchMemories()
			harness, model, effort, approval = preset.Harness, preset.launchModel(), preset.AgentConfig.Effort, preset.AgentConfig.Permissions
		}
		if cmd.Flags().Changed("use-memories") {
			memories = &useMemories
		}
		request := struct {
			spawnRequest
			TaskParentID string `json:"taskParentId"`
		}{spawnRequest: spawnRequest{UseMemories: memories, ProjectID: parent.ProjectID, DisplayName: name, DisplayNameExplicit: true, Harness: harness, Prompt: prompt, Model: model, Effort: effort, Mode: mode, Kind: "worker", NotificationPolicy: notification.policy, ApprovalMode: approval, EffortOverride: presetName != "" || cmd.Flags().Changed("effort")}, TaskParentID: args[0]}
		if notification.policy == "on-completion" {
			started, err := ctx.spawnWithNotification(cmd.Context(), notification, request)
			if err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), started)
		}
		if err := ctx.postSetupJSON(cmd.Context(), "sessions", request, &result); err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), result)
	}}
	create.Flags().StringVar(&name, "name", "", "Persistent tab name (required)")
	create.Flags().StringVar(&harness, "agent", "", "Harness (defaults to project worker)")
	create.Flags().StringVar(&presetName, "preset", "", "Named General agent settings from the task's project")
	create.Flags().StringVar(&prompt, "prompt", "", "Initial instructions (otherwise start with an empty conversation)")
	create.Flags().StringVar(&model, "model", "", "Model override")
	create.Flags().StringVar(&effort, "effort", "", "Effort override")
	create.Flags().StringVar(&mode, "mode", "", "chat or tui (defaults to host preference)")
	create.Flags().StringVar(&approval, "permissions", "", "auto, default, accept-edits or bypass-permissions")
	create.Flags().BoolVar(&useMemories, "use-memories", true, "Use shared memories (--use-memories=false disables; defaults on when configured)")
	notification.flags(create.Flags())
	cmd.AddCommand(create)
	for _, action := range []string{"lock", "unlock", "archive", "restore", "rename"} {
		count := 1
		if action == "rename" {
			count = 2
		}
		cmd.AddCommand(&cobra.Command{Use: action + " <agent-session-id>" + map[bool]string{true: " <name>"}[action == "rename"], Short: strings.ToUpper(action[:1]) + action[1:] + " a task agent without starting it", Args: taskAgentArgs(count), RunE: func(cmd *cobra.Command, args []string) error {
			request := struct {
				Action string `json:"action"`
				Name   string `json:"name,omitempty"`
			}{Action: action}
			if action == "rename" {
				request.Name = args[1]
			}
			var result json.RawMessage
			if err := ctx.patchJSON(cmd.Context(), "sessions/"+url.PathEscape(args[0])+"/task-agent", request, &result); err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), result)
		}})
	}
	return cmd
}

func taskAgentArgs(count int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(count)(cmd, args); err != nil {
			return usageError{err}
		}
		return nil
	}
}
