import { useQuery, useQueryClient } from "@tanstack/react-query";
import { identityCheckFailed } from "../../../../packages/product-ui/src/automation-control";
import { agentAccountsQueryKeyFor, agentAccountLabel, agentAccountProviderFor, fetchAgentAccounts, withoutSameLogins } from "../../renderer/hooks/useAgentAccounts";
import { agentModelsQueryOptions, isRefreshingCatalog } from "../../renderer/hooks/useAgentModelsQuery";
import { agentReadinessQueryKeyForHost, fetchAgentReadiness } from "../../renderer/hooks/useAgentReadinessQuery";
import { useSettings } from "../../renderer/hooks/useSettings";
import { isConcreteModelID, isModelSelectable, offeredCatalogModels } from "../../renderer/lib/agent-model-choices";
import { buildRankedAgentOptions, DEFAULT_AGENT_PRIORITY_RANK, isLaunchableAgent } from "../../renderer/lib/agent-select-options";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { policies, policyError, type Agent } from "./automation-draft";
import { useAutomationWorkerDefaults, type Capabilities } from "./automation-queries";
import { useSessionDefaults } from "./session-preferences";
import { defaultSwitchPick } from "./switch-defaults";

// The chat picker can display cached suggestions. Only fresh reads for this
// connection and selection can authorize a recurring launch.
export function useAutomationAgent(host: RemoteHost, caps: Capabilities | undefined, agent: Partial<Agent> & { projectId?: string | null } = {}, selecting = false, logins?: Record<string, string>) {
	const { hostId, revision, url } = host;
	const client = useQueryClient();
	const connection = [url, revision];
	const enabled = Array.isArray(caps?.agents) && host.status === "connected";
	const defaults = useSessionDefaults(hostId);
	const settings = useSettings(hostId, enabled, revision);
	const readiness = useQuery({
		queryKey: [...agentReadinessQueryKeyForHost(hostId), ...connection], queryFn: () => fetchAgentReadiness(hostId),
		enabled, retry: false, refetchInterval: 30_000,
	});
	const agents = buildRankedAgentOptions({
		agents: readiness.data?.agents, fallbackAgents: [], priorityRank: DEFAULT_AGENT_PRIORITY_RANK,
		filter: row => isLaunchableAgent(row) && !!caps?.agents?.some(a => a.harness === row.id),
	});
	const eligible = agents.filter(row => caps?.agents?.some(a => a.harness === row.id && !a.unavailable && policies(a).length));
	const first = eligible.find(row => row.id === defaults?.harness) ?? eligible[0] ?? agents[0];
	const harness = agent.harness || first?.id || "";
	const choice = caps?.agents?.find(a => a.harness === harness);
	const provider = agentAccountProviderFor(harness);
	const accounts = useQuery({
		queryKey: [...agentAccountsQueryKeyFor(hostId), ...connection], queryFn: () => fetchAgentAccounts(false, hostId),
		enabled: enabled && !!provider, retry: false, refetchInterval: 30_000,
	});
	const rows = accounts.data?.filter(row => row.provider === provider) ?? [];
	const login = rows.find(row => row.default);
	// A logged-in CLI without a subscription works through the host default
	// only. Explicit IDs always require a signed-in account, even for a device.
	const cliDefault = login?.device && login.loggedIn && !login.signedIn;
	const defaultAccountId = cliDefault ? "" : login?.id ?? "";
	const accountId = selecting ? logins?.[harness] ?? defaultAccountId : agent.accountId ?? "";
	const account = accountId ? rows.find(row => row.id === accountId) : login;
	const loginKey = (row: typeof account) => JSON.stringify([row?.id, row?.email, row?.orgId, row?.orgName, row?.signedIn, row?.loggedIn]);
	const defaultUnavailable = login ? !login.signedIn && !cliDefault : rows.length > 0;
	const accountUnavailable = accountId ? !account?.signedIn : defaultUnavailable;
	const visible = withoutSameLogins(rows, accountId || login?.id);
	const defaultLabel = login ? "Default login · " + agentAccountLabel(login, visible) : "Default login";
	const label = !accountId ? defaultLabel : account ? agentAccountLabel(account, visible) : accountId;
	const organization = account?.device && (account.orgName || account.orgId);
	const accountLabel = organization && !label.split(" · ").includes(organization) ? label + " · " + organization : label;
	const options = visible.filter(row => !cliDefault || row !== login)
		.map(row => ({ id: row.id, label: agentAccountLabel(row, visible), disabled: !row.signedIn }));
	if (provider && accounts.isSuccess && (!defaultAccountId || !accountId)) {
		options.unshift({ id: "", label: defaultLabel, disabled: defaultUnavailable });
	}
	const catalog = useQuery({
		...agentModelsQueryOptions(harness, hostId, true),
		queryKey: ["agent-models", hostId, harness, "automation", url, revision, accountId],
		initialData: undefined, staleTime: 0, retry: false,
		enabled: enabled && !!harness && (!provider || accounts.isSuccess),
		refetchInterval: query => isRefreshingCatalog(query.state.data) ? 3000 : 30_000,
	});
	const catalogData = catalog.data?.agentId === harness && Array.isArray(catalog.data.models) ? catalog.data : undefined;
	const disabled = settings.settings?.harnessDefaults?.[harness]?.disabledModels ?? [];
	const models = offeredCatalogModels(catalogData, disabled).filter(m => isConcreteModelID(m.id) && !disabled.includes(m.id));
	// An explicit model also clears the inherited effort in WorkerConfig.
	const project = enabled && !selecting && !agent.model ? agent.projectId || "" : "";
	const worker = useAutomationWorkerDefaults(host, project, harness);
	const inherited = project ? worker.data : undefined;
	const modelId = agent.model || inherited?.model || "";
	const effort = agent.effort || inherited?.effort || "";
	const model = models.find(m => modelId ? m.id === modelId : m.isDefault);
	// The first discovery can return an empty placeholder before the
	// background lookup completes. A settled empty catalog is valid.
	const discovering = catalogData?.models.length === 0 && isRefreshingCatalog(catalogData);
	const loading = discovering || readiness.isPending || settings.isLoading || (!!provider && accounts.isPending) ||
		(!!harness && catalog.isPending && !accounts.error) || (!!project && !!harness && worker.isPending);
	const checking = loading || worker.isFetching || readiness.isFetching || accounts.isFetching || catalog.isFetching || settings.isFetching;
	const lookupError = readiness.error ? "Could not check available Chat agents."
		: settings.error ? "Could not check host settings."
		: project && worker.error ? "Could not check project worker defaults. Refresh settings or choose a model."
		: provider && accounts.error ? "Could not check accounts. Your login selection has been kept."
		: harness && (catalog.error || (catalog.isSuccess && !catalogData)) ? "Could not check models for this agent." : undefined;
	const available = agents.some(row => row.id === harness);
	const hasModels = catalogData?.models.some(m => isConcreteModelID(m.id));
	const problem = lookupError || (loading ? undefined : (
		!agents.length ? "No Chat agents are ready. Set up an agent in Host settings, then refresh."
		: !available ? "This agent is unavailable. Choose another agent or check its sign-in."
		: accountUnavailable ? "This account is unavailable. Sign in again or choose another account."
		: modelId && (!model || !isModelSelectable(model)) ? "This model is unavailable. Choose another model and review its effort."
		: !modelId && hasModels && !models.some(isModelSelectable) ? "No enabled model is available. Check the agent’s model settings."
		: effort && !model?.efforts?.includes(effort) ? "The saved effort is unavailable. Choose another effort or reset it."
		: policyError(choice, agent)
	));
	let initial: Agent | undefined;
	if (selecting && enabled && !lookupError && !checking && available && choice) {
		const pick = defaultSwitchPick(harness, catalogData, disabled, undefined, undefined, defaults);
		initial = { harness, accountId, useMemories: false, memoryScope: "",
			model: agent.model || pick.model || "", effort: agent.model ? agent.effort ?? "" : pick.effort ?? "",
			approvalMode: policies(choice).includes("auto") ? "auto" : "" };
	}
	const valid = enabled && !!agent.harness && !!agent.approvalMode && !selecting && !problem && !loading;
	return {
		agents, choice, models, model, modelId, effort, accountLabel, accountId, options, defaultAccountId, problem, initial, loading, harness, selecting,
		valid, ready: valid && !checking, loginKey: loginKey(account),
		recheckLogin: async (reviewed = loginKey(account)) => {
			if (!provider) return true;
			// A device slot can change user or organization without changing its ID.
			const fresh = await fetchAgentAccounts(true, hostId).catch(() => undefined);
			if (!fresh) return false;
			client.setQueryData([...agentAccountsQueryKeyFor(hostId), ...connection], fresh);
			const current = fresh.filter(row => row.provider === provider);
			const chosen = current.find(row => accountId ? row.id === accountId : row.default);
			return (!current.length || !!chosen) && !identityCheckFailed(chosen) && loginKey(chosen) === reviewed;
		},
		recheckDefaults: project ? async () => {
			const fresh = await worker.refetch({ throwOnError: true }).catch(() => undefined);
			return !!fresh?.data && fresh.data.model === modelId && (agent.effort || fresh.data.effort) === effort;
		} : undefined,
		refreshCapabilities: () => client.invalidateQueries({ queryKey: ["automations", hostId, ...connection, { capabilities: true }] }),
		refresh: () => {
			void settings.refetch();
			void readiness.refetch();
			if (provider) void accounts.refetch();
			if (harness) void catalog.refetch();
			if (project && harness) void worker.refetch();
		},
	};
}
