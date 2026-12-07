package scm

import (
	"context"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// fetchReviewTarget shares provider cooldowns with implementation PR observation,
// without entering ownership attribution, lifecycle reactions or review dispatch.
// Poll invokes this fetch only after its credential gate succeeds.
func (o *Observer) fetchReviewTarget(ctx context.Context, ref ports.SCMPRRef) (ports.SCMObservation, error) {
	now := o.clock().UTC()
	if o.inRateLimitCooldown(now, ref.Repo.Provider) {
		return ports.SCMObservation{}, nil
	}
	started := time.Now()
	batch, err := o.provider.FetchPullRequests(ctx, []ports.SCMPRRef{ref})
	o.logProviderRequest("fetch_review_target", repoNames([]ports.SCMPRRef{ref}), started, err)
	var obs ports.SCMObservation
	if len(batch) > 0 {
		obs = batch[0]
	}
	if err == nil {
		err = obs.Error
	}
	if err != nil {
		if cooldown, limited := rateLimitCooldown(now, err); limited {
			o.setRateLimitCooldown(now, ref.Repo.Provider, cooldown)
		}
		return ports.SCMObservation{}, err
	}
	return obs, nil
}
