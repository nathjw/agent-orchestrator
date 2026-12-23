package workflow

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestCatalogueRoundTrip(t *testing.T) {
	docs := append(Builtins(), ExampleDefinitions()...)
	for i := range docs {
		docs[i].Published = true
	}
	for _, d := range docs {
		v, err := InspectDefinition(d, docs, "")
		if err != nil {
			t.Fatalf("%s: %v", d.Ref, err)
		}
		w, err := InspectDefinition(v.Definition, docs, "")
		if err != nil || w.Digest != v.Digest {
			t.Fatalf("%s: %v %s", d.Ref, err, w.Digest)
		}
		if d.Ref == "team.review-panel@1" {
			continue
		}
		for _, queued := range []bool{false, true} {
			s := Selection{Ref: d.Ref, Task: domain.TaskType(v.Definition.TaskType), Harness: "codex", Queued: queued}
			launch, err := s.Resolve(docs)
			if err != nil {
				t.Fatalf("%s: %v", d.Ref, err)
			}
			if _, err := PinnedImplementation(launch.Graph, launch.Snapshot, d.Ref, queued, false); err != nil {
				t.Fatalf("%s: %v", d.Ref, err)
			}
		}
	}
}
