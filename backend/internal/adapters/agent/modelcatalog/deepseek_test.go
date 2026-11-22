package modelcatalog

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestDeepSeekDiscoveryPreservesModelSpecificEfforts(t *testing.T) {
	const selected = `["litellm","deepseek-v4.1-flash"]`
	d := Discoverer{DeepSeekModels: func(_ context.Context, request ports.AgentModelDiscoveryRequest) ([]ports.ChatModel, error) {
		if request.AgentID != "deepseek-harness" {
			t.Fatalf("request = %#v", request)
		}
		return []ports.ChatModel{
			{ID: selected, DisplayName: "Local DeepSeek", Default: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}, DefaultEffort: "medium"},
			{ID: `["local","fast"]`, DisplayName: "Fast"},
		}, nil
	}}
	catalog, err := d.Discover(context.Background(), ports.AgentModelDiscoveryRequest{AgentID: "deepseek-harness"})
	if err != nil {
		t.Fatal(err)
	}
	if catalog.Source != "acp" || len(catalog.Models) != 2 {
		t.Fatalf("catalog = %#v", catalog)
	}
	var found bool
	for _, model := range catalog.Models {
		if model.ID == selected {
			found = true
			if !reflect.DeepEqual(model.Efforts, []string{"low", "medium", "high", "xhigh", "max"}) || model.DefaultEffort != "medium" {
				t.Fatalf("model = %#v", model)
			}
		} else if len(model.Efforts) != 0 {
			t.Fatalf("invented efforts = %#v", model)
		}
	}
	if !found {
		t.Fatal("opaque model value changed")
	}
	d.DeepSeekModels = func(context.Context, ports.AgentModelDiscoveryRequest) ([]ports.ChatModel, error) {
		return nil, errors.New("offline")
	}
	if _, err := d.Discover(context.Background(), ports.AgentModelDiscoveryRequest{AgentID: "deepseek-harness"}); err == nil {
		t.Fatal("discovery failure was hidden from cache/retry coordinator")
	}
}
