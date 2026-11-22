//go:build ao_local

// Package localprofile defines the private daemon's compile-time capability
// boundary. Environment variables and persisted settings cannot enable it away.
package localprofile

const Enabled = true
