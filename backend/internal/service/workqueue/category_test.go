package workqueue

import (
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func TestCategoriesAreSavedValidatedAndRevisionFenced(t *testing.T) {
	s, _, _ := fixture(t)
	v := view(t, s)
	if !v.CategorySupported {
		t.Fatal("missing category capability")
	}
	for _, category := range []string{"feature", "bug", "chore", "other"} {
		t.Run(category, func(t *testing.T) {
			in := ItemInput{Title: "Test work", ClientRequestID: category, LaneID: v.Lanes[0].ID, Prompt: "Categorized brief", Category: &category}
			item, err := s.Create(t.Context(), "p", in)
			if err != nil || item.Category != category {
				t.Fatal("create", item, err)
			}
			retry, err := s.Create(t.Context(), "p", in)
			if err != nil || retry.Category != category {
				t.Fatal("retry", retry, err)
			}
			if summary(item).Category != category {
				t.Fatal("summary lost category")
			}
			in.Revision = item.Revision
			in.Category = nil // Editing from older clients must preserve the saved category.
			edited, err := s.Edit(t.Context(), "p", item.ID, in)
			if err != nil || edited.Category != category {
				t.Fatal("omitted edit", edited, err)
			}
			other := "other"
			in.Category = &other
			if _, err = s.Edit(t.Context(), "p", item.ID, in); err == nil {
				t.Fatal("stale edit accepted")
			}
			in.Revision = edited.Revision
			edited, err = s.Edit(t.Context(), "p", item.ID, in)
			if err != nil || edited.Category != "other" {
				t.Fatal("explicit edit", edited, err)
			}
			in.Category = &category
			if category != "other" {
				if _, err = s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: category, LaneID: in.LaneID, Prompt: in.Prompt, Category: &other}); err == nil {
					t.Fatal("changed create intent accepted")
				}
			}
		})
	}
	for _, category := range []string{"", "Feature", "custom", "bug ", "feature,bug"} {
		in := ItemInput{Title: "Test work", ClientRequestID: "invalid", LaneID: v.Lanes[0].ID, Prompt: "Invalid category", Category: &category}
		var apiError *apierr.Error
		if _, err := s.Create(t.Context(), "p", in); !errors.As(err, &apiError) || apiError.Code != "INVALID_WORK_QUEUE" {
			t.Fatal("invalid create", category, err)
		}
		item := read(t, s, "wq-bug")
		in.Revision = item.Revision
		if _, err := s.Edit(t.Context(), "p", item.ID, in); !errors.As(err, &apiError) || apiError.Code != "INVALID_WORK_QUEUE" {
			t.Fatal("invalid edit", category, err)
		}
	}
	// Admission retains the category and freezes the saved brief.
	start(t, s)
	sweep(t, s, 3)
	item := read(t, s, "wq-feature")
	if item.State != "in_progress" || item.Category != "other" {
		t.Fatal("claim lost category", item)
	}
	bug := "bug"
	if _, err := s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision, Category: &bug}); err == nil {
		t.Fatal("admitted category edited")
	}
}

func TestOtherCategoryCreateRetainsLegacyRetryIdentity(t *testing.T) {
	for _, explicitFirst := range []bool{true, false} {
		s, _, _ := fixture(t)
		other := "other"
		in := ItemInput{Title: "Retry work", ClientRequestID: "legacy", LaneID: view(t, s).Lanes[0].ID, Prompt: "Legacy brief"}
		if explicitFirst {
			in.Category = &other
		}
		first, err := s.Create(t.Context(), "p", in)
		if err != nil || first.Category != "other" {
			t.Fatal(first, err)
		}
		in.Category = &other
		if explicitFirst {
			in.Category = nil
		}
		retry, err := s.Create(t.Context(), "p", in)
		if err != nil || retry.ID != first.ID || retry.Category != "other" {
			t.Fatal("legacy retry diverged", retry, err)
		}
	}
}
