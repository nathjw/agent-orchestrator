// Package localprofile temporarily names the sole daemon capability policy.
// The private remote-daemon behavior is unconditional in every build.
// Call sites are removed as the retired feature implementations are deleted.
package localprofile

// Enabled selects the private remote-daemon capability policy.
const Enabled = true
