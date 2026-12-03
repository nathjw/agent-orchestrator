package controllers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
)

func (c *SessionsController) taskCostLimit(w http.ResponseWriter, r *http.Request) {
	if c.Budgets == nil {
		envelope.WriteError(w, r, apierr.Conflict("TASK_BUDGET_UNAVAILABLE", "Task cost limits are unavailable", nil))
		return
	}
	var out domain.TaskCostLimit
	var err error
	if r.Method == http.MethodPut {
		var raw struct {
			MaxCostUSD json.RawMessage `json:"maxCostUsd"`
		}
		var in SetTaskCostLimitRequest
		if err = decodeJSONStrict(r, &raw); err == nil {
			if len(raw.MaxCostUSD) == 0 {
				err = errors.New("missing maxCostUsd")
			} else {
				err = json.Unmarshal(raw.MaxCostUSD, &in.MaxCostUSD)
			}
		}
		if err != nil {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_COST_LIMIT", "Enter a whole USD amount or null for unlimited", nil))
			return
		}
		if err = domain.ValidateMaxCost(in.MaxCostUSD); err != nil {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_COST_LIMIT", err.Error(), nil))
			return
		}
		out, err = c.Budgets.Set(r.Context(), sessionID(r), in.MaxCostUSD)
	} else {
		out, err = c.Budgets.Get(r.Context(), sessionID(r))
	}
	if errors.Is(err, domain.ErrTaskOperationActive) {
		err = apierr.Conflict("TASK_OPERATION_ACTIVE", err.Error(), nil)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = apierr.NotFound("TASK_NOT_FOUND", "Task not found")
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, out)
}
func (c *SessionsController) harnessCostSettings(w http.ResponseWriter, r *http.Request) {
	if c.Budgets == nil {
		envelope.WriteError(w, r, apierr.Conflict("TASK_BUDGET_UNAVAILABLE", "Task cost limits are unavailable", nil))
		return
	}
	if r.Method == http.MethodPut {
		var in struct {
			Harness            domain.AgentHarness `json:"harness"`
			CountsTowardsLimit *bool               `json:"countsTowardsLimit"`
		}
		if err := decodeJSONStrict(r, &in); err != nil || !in.Harness.IsKnown() || in.CountsTowardsLimit == nil {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_HARNESS_COST_SETTING", "Choose a supported harness", nil))
			return
		}
		if err := c.Budgets.SetHarness(r.Context(), in.Harness, *in.CountsTowardsLimit); err != nil {
			envelope.WriteError(w, r, err)
			return
		}
	}
	rows, err := c.Budgets.Harnesses(r.Context())
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, HarnessCostSettingsResponse{Harnesses: rows})
}
