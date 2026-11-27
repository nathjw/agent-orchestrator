package domain

import (
	"errors"
	"testing"
	"time"
)

func TestProjectStartupNotificationValidation(t *testing.T) {
	base := NotificationRecord{Type: NotificationWorkQueueStartFailed, ProjectID: "p", SourceKey: "startup:item:attempt", Title: "Failed to start", Status: NotificationUnread, CreatedAt: time.Now()}
	for _, tc := range []struct {
		name   string
		change func(*NotificationRecord)
		want   error
	}{
		{"without session", func(*NotificationRecord) {}, nil},
		{"manual intervention without session", func(r *NotificationRecord) { r.Type = NotificationWorkQueueFailed }, nil},
		{"without project", func(r *NotificationRecord) { r.ProjectID = "" }, ErrInvalidNotificationRecord},
		{"without source", func(r *NotificationRecord) { r.SourceKey = "" }, ErrInvalidNotificationRecord},
		{"session notifications still need session", func(r *NotificationRecord) { r.Type = NotificationNeedsInput }, ErrInvalidNotificationRecord},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := base
			tc.change(&rec)
			if err := rec.Validate(); !errors.Is(err, tc.want) {
				t.Fatalf("Validate() = %v, want %v", err, tc.want)
			}
		})
	}
	if !base.Type.Valid() || base.Type.NeedsResolution() {
		t.Fatal("startup failures must remain historical notification facts")
	}
}
