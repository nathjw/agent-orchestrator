package pricing

import "github.com/aoagents/agent-orchestrator/backend/internal/domain"

// Speed tiers a report groups usage by.
const (
	SpeedStandard = "standard"
	SpeedUnknown  = "unknown"
)

// SpeedTier names the tier an event was billed at for reports: "standard", a catalog tier (priority, flex, ultrafast, fast), or "unknown".
func SpeedTier(providerID domain.UsageProviderID, reported string) string {
	tier, known := catalogServiceTier(providerID, reported)
	switch {
	case !known:
		return SpeedUnknown
	case tier == "":
		return SpeedStandard
	default:
		return tier
	}
}

func catalogServiceTier(providerID domain.UsageProviderID, reported string) (tier string, known bool) {
	if reported == "" {
		return "", true
	}
	switch providerID {
	case domain.UsageProviderOpenAI:
		switch reported {
		case "default", "standard":
			return "", true
		case "priority", "fast":
			return ServiceTierPriority, true
		case "flex":
			return ServiceTierFlex, true
		case "ultrafast":
			return ServiceTierUltrafast, true
		}
	case domain.UsageProviderAnthropic:
		switch reported {
		case "standard":
			return "", true
		case "fast":
			return ServiceTierFast, true
		}
	}
	return "", false
}
