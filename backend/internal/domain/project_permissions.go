package domain

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var ErrProjectPermissionsChanged = errors.New("project permissions changed")

// ProjectPermissions contains the raw overrides so a confirmation can explain
// everything the focused write clears, including an override for the other role.
type ProjectPermissions struct {
	ProjectID    string         `json:"projectId"`
	Name         string         `json:"name"`
	Revision     string         `json:"revision"`
	Shared       PermissionMode `json:"shared,omitempty"`
	Worker       PermissionMode `json:"worker,omitempty"`
	Orchestrator PermissionMode `json:"orchestrator,omitempty"`
}

func (p ProjectRecord) PermissionDefaults() ProjectPermissions {
	v := ProjectPermissions{ProjectID: p.ID, Name: p.DisplayName, Shared: p.Config.AgentConfig.Permissions,
		Worker: p.Config.Worker.AgentConfig.Permissions, Orchestrator: p.Config.Orchestrator.AgentConfig.Permissions}
	if strings.TrimSpace(v.Name) == "" {
		v.Name = p.ID
	}
	data, _ := json.Marshal([]any{p.RegisteredAt.UTC(), v})
	v.Revision = fmt.Sprintf("%x", sha256.Sum256(data))
	return v
}
