package claudeacp

import (
	"context"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func (d *checkpointDriver) ExportConversation(ctx context.Context, cfg ports.ChatResumeConfig) (ports.ConversationExport, error) {
	var out ports.ConversationExport
	config, ok := d.plugin.(ports.AgentNativeSessionConfigProvider)
	if !ok {
		return out, fmt.Errorf("claude account resolver unavailable")
	}
	exporter, ok := d.plugin.(ports.AgentConversationExporter)
	if !ok {
		return out, fmt.Errorf("claude strict exporter unavailable")
	}
	root, err := config.NativeSessionConfigDir(ctx, cfg.Env)
	if err != nil {
		return out, err
	}
	return exporter.ExportConversation(ctx, ports.ConversationExportRequest{NativeSessionRef: ports.NativeSessionRef{NativeSessionID: cfg.ProviderConversationID, ConfigDir: root}, Workspace: cfg.WorkspacePath})
}
