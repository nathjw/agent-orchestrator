package workflow

import "time"

// ImplementationChecks adapts the existing independent decisions to registry
// guards. The caller supplies immutable subjects and evidence references.
// Eligibility still requires fresh specialist admission before dispatch.
type ImplementationChecks struct {
	Delivery   Delivery
	Completion Check
}

func EvaluateImplementation(f DeliveryFacts, p DeliveryPolicy, prs []CompletionPR, after time.Time, reopened bool) ImplementationChecks {
	d := EvaluateDelivery(f, p)
	completion := PRsSettled(prs, after, reopened)
	if completion.OK() {
		completion = f.Work.Settlement()
	}
	return ImplementationChecks{d, completion}
}

func (c ImplementationChecks) Guard(event, url, head string) Check {
	switch event {
	case "ao.readyForHuman":
		if !c.Delivery.Policy.AutoMerge {
			return c.Delivery.Assignment
		}
	case "ao.allMerged":
		if c.Delivery.Policy.AutoMerge {
			return c.Delivery.Assignment
		}
	case "ao.completionCandidate":
		return c.Completion
	case "ao.mergeEligible":
		for _, t := range c.Delivery.Targets {
			if t.URL == url && t.HeadSHA == head {
				return t.Eligibility
			}
		}
	}
	return Check{State: Blocked, Reason: "unbound_target"}
}
