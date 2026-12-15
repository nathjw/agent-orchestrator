// Package updatetest provides a local installer for daemon integration tests.
package updatetest

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/service/daemonupdate"
)

type Installer struct{}

func (Installer) Check(context.Context) (daemonupdate.Offer, error) {
	return daemonupdate.Offer{Tag: "v2.0.0"}, nil
}
func (Installer) Stage(context.Context, daemonupdate.Offer, string) error   { return nil }
func (Installer) Submit(context.Context, daemonupdate.Offer, string) error  { return nil }
func (Installer) Result(context.Context, daemonupdate.Offer, string) string { return "ready" }
func (Installer) Clean(string)                                              {}
