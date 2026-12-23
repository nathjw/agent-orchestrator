package specgen_test

import (
	"bytes"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec/specgen"
)

type openAPISchemaNode struct {
	MaxItems   int                          `yaml:"maxItems"`
	Ref        string                       `yaml:"$ref"`
	Type       any                          `yaml:"type"`
	Format     string                       `yaml:"format"`
	Enum       []string                     `yaml:"enum"`
	Required   []string                     `yaml:"required"`
	Properties map[string]openAPISchemaNode `yaml:"properties"`
	AnyOf      []openAPISchemaNode          `yaml:"anyOf"`
	OneOf      []openAPISchemaNode          `yaml:"oneOf"`
}

func TestBuild_CodexSwitchContractIsRedactedAndOnlyMountedRoutesAreDocumented(t *testing.T) {
	got, err := specgen.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var doc struct {
		Paths      map[string]any `yaml:"paths"`
		Components struct {
			Schemas map[string]openAPISchemaNode `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(got, &doc); err != nil {
		t.Fatalf("parse generated OpenAPI: %v", err)
	}

	phase := doc.Components.Schemas["CodexAccountSwitchResponse"].Properties["phase"]
	want := []string{
		"requested", "checkpointing_source", "activating_target",
		"completed", "failed",
	}
	if !slices.Equal(phase.Enum, want) {
		t.Fatalf("CodexAccountSwitchResponse.phase enum = %v, want %v", phase.Enum, want)
	}
	for _, obsolete := range []string{"sessions"} {
		if _, ok := doc.Components.Schemas["CodexAccountSwitchResponse"].Properties[obsolete]; ok {
			t.Fatalf("obsolete %q remains in CodexAccountSwitchResponse", obsolete)
		}
		if _, ok := doc.Components.Schemas["StartCodexAccountSwitchRequest"].Properties[obsolete]; ok {
			t.Fatalf("obsolete %q remains in StartCodexAccountSwitchRequest", obsolete)
		}
	}
	if _, ok := doc.Components.Schemas["CodexAccountSwitchSessionResponse"]; ok {
		t.Fatal("obsolete CodexAccountSwitchSessionResponse schema remains")
	}
	if _, ok := doc.Paths["/api/v1/agents/codex/account-switches/{switchId}"]; !ok {
		t.Fatal("durable switch GET path is missing from generated contract")
	}
	if _, ok := doc.Paths["/api/v1/agents/codex/account-switches/{switchId}/cancel"]; ok {
		t.Fatal("stale switch cancel path remains in generated contract")
	}
}

// TestBuild_MatchesEmbedded is the drift guard: the committed (embedded)
// openapi.yaml must equal fresh Build() output. If this fails, run
// `go generate ./...` and commit the result.
func TestBuild_MatchesEmbedded(t *testing.T) {
	got, err := specgen.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	embedded := apispec.Default().YAML()
	if !bytes.Equal(normalizeYAML(got), normalizeYAML(embedded)) {
		t.Fatalf("embedded openapi.yaml is stale — run `go generate ./...` and commit.\n"+
			"len(fresh)=%d len(embedded)=%d", len(got), len(embedded))
	}
}

func TestBuild_InstallJobTargetRemainsAnEnum(t *testing.T) {
	got, err := specgen.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]openAPISchemaNode `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(got, &doc); err != nil {
		t.Fatalf("parse generated OpenAPI: %v", err)
	}
	targets := doc.Components.Schemas["InstallJob"].Properties["target"].Enum
	for _, target := range []string{"tmux", "gh", "codex", "deepseek-harness"} {
		if !slices.Contains(targets, target) {
			t.Fatalf("InstallJob.target enum = %v, missing %q", targets, target)
		}
	}
}

func TestBuild_OpenCodeV2HarnessContracts(t *testing.T) {
	doc := buildSchemas(t)
	for schema, field := range map[string]string{
		"SpawnSessionRequest": "harness",
		"DelegateTaskRequest": "agent",
	} {
		values := doc.Components.Schemas[schema].Properties[field].Enum
		if !slices.Contains(values, "opencode-v2") {
			t.Errorf("%s.%s enum = %v, missing opencode-v2", schema, field, values)
		}
		if !slices.Contains(values, "opencode-v2") {
			t.Errorf("%s.%s enum = %v, missing existing opencode", schema, field, values)
		}
	}
	for schema, field := range map[string]string{
		"ControllersSessionView":    "reviewerHarness",
		"SetSessionReviewerRequest": "harness",
		"TriggerReviewRequest":      "harness",
	} {
		values := doc.Components.Schemas[schema].Properties[field].Enum
		if !slices.Contains(values, "opencode-v2") {
			t.Errorf("%s.%s enum = %v, missing opencode-v2", schema, field, values)
		}
		if !slices.Contains(values, "opencode-v2") {
			t.Errorf("%s.%s enum = %v, missing existing opencode reviewer", schema, field, values)
		}
	}
}

func TestBuild_OpenCodeV2InstallContracts(t *testing.T) {
	got, err := specgen.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var doc struct {
		Paths map[string]struct {
			Post struct {
				Parameters []struct {
					Name   string            `yaml:"name"`
					Schema openAPISchemaNode `yaml:"schema"`
				} `yaml:"parameters"`
			} `yaml:"post"`
		} `yaml:"paths"`
		Components struct {
			Schemas map[string]openAPISchemaNode `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(got, &doc); err != nil {
		t.Fatalf("parse generated OpenAPI: %v", err)
	}
	var targets []string
	for _, parameter := range doc.Paths["/api/v1/system/install/{target}"].Post.Parameters {
		if parameter.Name == "target" {
			targets = parameter.Schema.Enum
		}
	}
	if !slices.Contains(targets, "opencode-v2") || slices.Contains(targets, "opencode") {
		t.Fatalf("InstallTargetParam target enum = %v, expected only opencode-v2 for OpenCode", targets)
	}
	for schema := range map[string]bool{
		"AgentInstallPlan":   true,
		"AgentInstallMethod": true,
		"InstallJob":         true,
	} {
		if _, ok := doc.Components.Schemas[schema].Properties["notice"]; ok {
			t.Errorf("%s still exposes the obsolete install replacement notice", schema)
		}
	}
}

func TestBuild_UsageEstimatedCostIsNamedReusableAndNullable(t *testing.T) {
	got, err := specgen.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]openAPISchemaNode `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(got, &doc); err != nil {
		t.Fatalf("parse generated OpenAPI: %v", err)
	}

	cost, ok := doc.Components.Schemas["EstimatedCostResponse"]
	if !ok {
		t.Fatal("EstimatedCostResponse is not a named schema")
	}
	for _, field := range []string{"totalNanos", "inputNanos", "cachedInputNanos", "outputNanos", "coverage", "providerAttribution"} {
		if !slices.Contains(cost.Required, field) {
			t.Fatalf("EstimatedCostResponse required = %v, missing %s", cost.Required, field)
		}
	}
	for _, field := range []string{"totalNanos", "inputNanos", "cachedInputNanos", "outputNanos"} {
		if cost.Properties[field].Format != "int64" {
			t.Fatalf("EstimatedCostResponse.%s format = %q, want int64", field, cost.Properties[field].Format)
		}
	}
	if want := []string{"complete", "partial"}; !slices.Equal(cost.Properties["coverage"].Enum, want) {
		t.Fatalf("coverage enum = %v, want %v", cost.Properties["coverage"].Enum, want)
	}
	if want := []string{"observed", "inferred", "mixed"}; !slices.Equal(cost.Properties["providerAttribution"].Enum, want) {
		t.Fatalf("provider attribution enum = %v, want %v", cost.Properties["providerAttribution"].Enum, want)
	}

	const costRef = "#/components/schemas/EstimatedCostResponse"
	property := doc.Components.Schemas["CompactSessionUsageResponse"].Properties["estimatedCost"]
	if property.Type != nil {
		t.Fatalf("CompactSessionUsageResponse.estimatedCost has contradictory outer type %v", property.Type)
	}
	if !schemaContainsRef(property, costRef) || !schemaAllowsNull(property) {
		t.Fatalf("CompactSessionUsageResponse.estimatedCost = %+v, want nullable %s", property, costRef)
	}
}

func schemaContainsRef(node openAPISchemaNode, want string) bool {
	if node.Ref == want {
		return true
	}
	for _, child := range append(node.AnyOf, node.OneOf...) {
		if child.Ref == want {
			return true
		}
	}
	return false
}

func schemaAllowsNull(node openAPISchemaNode) bool {
	containsNull := func(value any) bool {
		switch typed := value.(type) {
		case string:
			return typed == "null"
		case []any:
			return slices.Contains(typed, any("null"))
		default:
			return false
		}
	}
	if node.Type != nil && !containsNull(node.Type) {
		return false
	}
	if len(node.AnyOf) > 0 {
		for _, child := range node.AnyOf {
			if schemaAllowsNull(child) {
				return true
			}
		}
		return false
	}
	if len(node.OneOf) > 0 {
		matches := 0
		for _, child := range node.OneOf {
			if schemaAllowsNull(child) {
				matches++
			}
		}
		return matches == 1
	}
	if node.Ref != "" {
		return false
	}
	return containsNull(node.Type)
}

type schemaDocument struct {
	Components struct {
		Schemas map[string]struct {
			Properties map[string]struct {
				Enum []string `yaml:"enum"`
			} `yaml:"properties"`
		} `yaml:"schemas"`
	} `yaml:"components"`
}

func buildSchemas(t *testing.T) schemaDocument {
	t.Helper()
	got, err := specgen.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var doc schemaDocument
	if err := yaml.Unmarshal(got, &doc); err != nil {
		t.Fatalf("parse generated OpenAPI: %v", err)
	}
	return doc
}

// TestBuild_Deterministic guards against nondeterministic output (which would
// make the drift check flaky in CI).
func TestBuild_Deterministic(t *testing.T) {
	a, err := specgen.Build()
	if err != nil {
		t.Fatalf("Build #1: %v", err)
	}
	b, err := specgen.Build()
	if err != nil {
		t.Fatalf("Build #2: %v", err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("Build() is not deterministic across calls")
	}
}

func normalizeYAML(in []byte) []byte {
	return bytes.ReplaceAll(in, []byte("\r\n"), []byte("\n"))
}

func TestBuildHarnessEnumsMatchSupportedVocabulary(t *testing.T) {
	doc := buildSchemas(t)
	workers, reviewers := []string{}, []string{}
	for _, h := range domain.AllHarnesses {
		workers = append(workers, string(h))
	}
	for _, h := range domain.AllReviewerHarnesses {
		reviewers = append(reviewers, string(h))
	}
	for _, tc := range []struct {
		schema, field string
		want          []string
	}{
		{"SpawnSessionRequest", "harness", workers}, {"DelegateTaskRequest", "agent", workers},
		{"SetSessionReviewerRequest", "harness", reviewers}, {"TriggerReviewRequest", "harness", reviewers},
	} {
		got := slices.Clone(doc.Components.Schemas[tc.schema].Properties[tc.field].Enum)
		want := slices.Clone(tc.want)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s.%s = %v, want %v", tc.schema, tc.field, got, want)
		}
	}
}

func TestBuild_AnnotationLimits(t *testing.T) {
	got, err := specgen.Build()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]openAPISchemaNode `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(got, &doc); err != nil {
		t.Fatal(err)
	}
	for schema, fields := range map[string][]string{
		"SendConversationMessageRequest": {"excerpts", "fileReferences"},
		"SendSideQuestionRequest":        {"references"},
	} {
		for _, field := range fields {
			if got := doc.Components.Schemas[schema].Properties[field].MaxItems; got != 25 {
				t.Errorf("%s.%s maxItems=%d, want 25", schema, field, got)
			}
		}
	}
}

func TestBuild_WorkQueueCreationRequiresTitleOnlyOnCreate(t *testing.T) {
	got, err := specgen.Build()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]openAPISchemaNode `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(got, &doc); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"WorkQueueCreateItemRequest", "WorkQueueAgentDraftRequest"} {
		if !slices.Contains(doc.Components.Schemas[name].Required, "title") {
			t.Errorf("%s does not require title", name)
		}
	}
	for _, name := range []string{"WorkQueueAgentDraftRequest", "WorkQueueDraftEditRequest"} {
		schema := doc.Components.Schemas[name]
		if schema.Properties["workflowRef"].Type != "string" || slices.Contains(schema.Required, "workflowRef") {
			t.Errorf("%s.workflowRef must be an optional, non-null string", name)
		}
	}
	if slices.Contains(doc.Components.Schemas["WorkQueueItemRequest"].Required, "title") {
		t.Error("edits must still accept existing untitled items")
	}
}
