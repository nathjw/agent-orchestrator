package store_test

import (
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestArtifactOperationOutcomeSurvivesRestartAndConcurrentRetries(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	seedProject(t, s, "p")
	sess, err := s.CreateSession(t.Context(), sampleRecord("p"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReserveArtifactOperation(t.Context(), sess.ID, "one", `{"paths":["a.png"],"show":true}`); err != nil {
		t.Fatal(err)
	}
	input := domain.ArtifactPresentResult{RequestID: "one", Registered: []string{"a.png"}, Artifacts: []domain.ArtifactReference{{ArtifactID: "a", SessionID: sess.ID, Path: "a.png", Registered: true, Presentation: "inline"}}}
	want, err := s.CompleteArtifactOperation(t.Context(), sess.ID, input, time.Now())
	if err != nil || want.Artifacts[0].Presentation != "panel_only" {
		t.Fatalf("%+v %v", want, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			raw, err := s.ReserveArtifactOperation(t.Context(), sess.ID, "one", `{"paths":["a.png"],"show":true}`)
			if err != nil {
				t.Error(err)
				return
			}
			var got domain.ArtifactPresentResult
			if err := json.Unmarshal([]byte(raw), &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got=%+v err=%v", got, err)
			}
		})
	}
	wg.Wait()
	if _, err := s.ReserveArtifactOperation(t.Context(), sess.ID, "one", `{"paths":["b.png"]}`); err == nil {
		t.Fatal("conflict accepted")
	}
}
