package skillassets

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
)

// ErrGuideNotFound distinguishes an unknown topic from an unavailable asset.
var ErrGuideNotFound = errors.New("unknown guide topic")

// Guide is trusted, static documentation, never session authority or filesystem input.
type Guide struct {
	Topic    string
	Title    string
	When     string
	Revision string
	Content  string
}

var guideTopics = []Guide{
	{Topic: "pr-workflow", Title: "PR workflow", When: "Before continuing a PR, choosing a PR branch, or publishing authorized work"},
	{Topic: "coordination", Title: "Coordination", When: "Before delegating, messaging agents, or joining their results"},
	{Topic: "checkpoints", Title: "Checkpoint pauses", When: "Before requesting, acknowledging, or resuming a cooperative pause"},
	{Topic: "task-agents", Title: "Task agents", When: "Before managing additional agents in a shared checkout"},
	{Topic: "review", Title: "Code review", When: "Before requesting or inspecting a native review"},
	{Topic: "queue", Title: "Work queues", When: "Before proposing work or supervising a queue lead"},
	{Topic: "workflows", Title: "Project workflows", When: "Before preparing a workflow draft for publication or explaining a recorded run"},
	{Topic: "planning", Title: "Planning delivery", When: "Before delivering a saved Planning task for acceptance"},
	{Topic: "memories", Title: "Shared memories", When: "Before saving or updating a shared memory"},
	{Topic: "artifacts", Title: "File deliverables", When: "Before returning a requested file deliverable"},
	{Topic: "rendering", Title: "HTML previews", When: "Before rendering or presenting a visual result"},
	{Topic: "reporting", Title: "Worker reports", When: "When explicitly asked to submit an Orchestrator report"},
	{Topic: "links", Title: "Session links", When: "Before constructing an in-app session or artifact link"},
	{Topic: "containers", Title: "Task containers", When: "Before starting a Docker container"},
}

// Guides returns bounded metadata only; callers load one topic, not the catalog bodies.
func Guides(ctx context.Context) ([]Guide, error) {
	out := make([]Guide, 0, len(guideTopics))
	for _, topic := range guideTopics {
		guide, err := ReadGuide(ctx, topic.Topic)
		if err != nil {
			return nil, err
		}
		guide.Content = ""
		out = append(out, guide)
	}
	return out, nil
}

// ReadGuide resolves only a catalog key. The same embedded bytes are installed by Install.
func ReadGuide(ctx context.Context, topic string) (Guide, error) {
	if err := ctx.Err(); err != nil {
		return Guide{}, err
	}
	for _, guide := range guideTopics {
		if guide.Topic != topic {
			continue
		}
		body, err := files.ReadFile("using-ao/guides/" + guide.Topic + ".md")
		if err != nil {
			return Guide{}, fmt.Errorf("read guide %s: %w", topic, err)
		}
		guide.Content = string(body)
		guide.Revision = fmt.Sprintf("%x", sha256.Sum256(body))
		return guide, nil
	}
	return Guide{}, ErrGuideNotFound
}
