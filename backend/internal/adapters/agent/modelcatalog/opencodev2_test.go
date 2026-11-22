package modelcatalog

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestOpenCodeV2DiscoveryPreservesLiveModelEfforts(t *testing.T) {
	d := Discoverer{OpenCodeV2Models: func(_ context.Context, request ports.AgentModelDiscoveryRequest) ([]ports.ChatModel, error) {
		if request.AgentID != "opencode-v2" {
			t.Fatalf("request=%#v", request)
		}
		return []ports.ChatModel{{ID: "local/deepseek", DisplayName: "My model", Default: true, Efforts: []string{"25", "80"}, DefaultEffort: "80"}, {ID: "local/fast"}}, nil
	}}
	got, err := d.Discover(context.Background(), ports.AgentModelDiscoveryRequest{AgentID: "opencode-v2"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "acp" || len(got.Models) != 2 {
		t.Fatalf("catalog=%#v", got)
	}
	for _, model := range got.Models {
		if model.ID == "local/deepseek" && (!reflect.DeepEqual(model.Efforts, []string{"25", "80"}) || model.DefaultEffort != "80") {
			t.Fatalf("model=%#v", model)
		}
		if model.ID == "local/fast" && len(model.Efforts) != 0 {
			t.Fatalf("invented efforts=%#v", model)
		}
	}
	d.OpenCodeV2Models = func(context.Context, ports.AgentModelDiscoveryRequest) ([]ports.ChatModel, error) {
		return nil, errors.New("offline")
	}
	if _, err := d.Discover(context.Background(), ports.AgentModelDiscoveryRequest{AgentID: "opencode-v2"}); err == nil {
		t.Fatal("discovery error must reach cache/retry coordinator")
	}
}
