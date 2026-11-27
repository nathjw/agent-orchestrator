package domain

import "time"

// ReviewChatRetirement records an admitted shutdown operation, not a runtime
// observation. HostIdentity is an opaque instance fence, never a credential.
// It is private storage/service state and is not part of the review API.
type ReviewChatRetirement struct {
	ReviewID             string
	ControllerGeneration string
	HostIdentity         string
	Attempts             int64
	RetryAt              time.Time
	State                string
	LastError            string
}
