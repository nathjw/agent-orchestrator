import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { Switch } from "../ui/switch";
import { useTranslation } from "react-i18next";
import { agentModelsQueryKey, agentModelsQueryOptions, refreshAgentModels, revalidateAgentModels, type AgentModelCatalog } from "../../hooks/useAgentModelsQuery";
import { useOfferedModels } from "../../hooks/useOfferedModels";
import { agentModelDisplayLabel, isConcreteModelID, modelChoiceLabel } from "../../lib/agent-model-choices";
import { LOCAL_HOST } from "../../lib/hosts";
import { TaskModelSelection } from "../TaskModelControls";
import { AgentModelCombobox } from "./AgentModelCombobox";
import { EffortPicker } from "./EffortPicker";
import { SettingsOptionMenu } from "./SettingsOptionMenu";
import { SettingsRow } from "./SettingsRow";
import { MENU_TRIGGER_CHROME, OptionMenuItem } from "../ui/option-menu";
import { cn } from "../../lib/utils";

export function AgentModelField({
	role,
	variant = "settings",
	agentId,
	projectId,
	hostId,
	model,
	mode,
	effort,
	onModelChange,
	onModeChange,
	onEffortChange,
	onValidityChange,
	allowCustomFallback = false,
	supportedEfforts,
	followCatalogDefaults = true,
	emptyLabel,
	independentMode = false,
	warningClassName,
	keepDefaultSelection = false,
	roleLabel,
}: {
	role: "worker" | "orchestrator" | "reviewer";
	variant?: "settings" | "task";
	agentId: string;
	projectId: string;
	hostId?: string;
	model: string;
	mode: string;
	effort: string;
	onModelChange: (value: string) => void;
	onModeChange: (value: string) => void;
	onEffortChange: (value: string) => void;
	onValidityChange: (valid: boolean) => void;
	allowCustomFallback?: boolean;
	/** Restrict effort choices to those accepted by the caller. */
	supportedEfforts?: readonly string[];
	/** Whether catalog defaults and availability limits apply. */
	followCatalogDefaults?: boolean;
	emptyLabel?: string;
	/** Allow selecting a model and launch mode independently. */
	independentMode?: boolean;
	/** Where the warning sits in the caller's layout (a row gives it its own line). */
	warningClassName?: string;
	/** Named presets keep an explicit native mode instead of inheriting a role. */
	keepDefaultSelection?: boolean;
	roleLabel?: string;
}) {
	const { t } = useTranslation();
	const queryClient = useQueryClient();
	const query = useQuery(agentModelsQueryOptions(agentId, projectId, hostId));
	const catalog: AgentModelCatalog | undefined = query.data;
	const catalogFetching = query.isFetching && !catalog;
	const { models: offeredModels } = useOfferedModels(agentId, catalog?.models, { hostId, keep: [model, mode], skip: !followCatalogDefaults });
	const revalidationQuery = useQuery({
		queryKey: ["agent-model-revalidation", hostId ?? LOCAL_HOST, agentId, projectId, catalog?.validatedAt ?? ""],
		queryFn: () => revalidateAgentModels(agentId, projectId, hostId),
		enabled: agentId !== "" && catalog?.refreshRecommended === true,
		staleTime: Number.POSITIVE_INFINITY,
		retry: false,
	});
	useEffect(() => {
		if (revalidationQuery.data) {
			queryClient.setQueryData(agentModelsQueryKey(agentId, projectId, hostId), revalidationQuery.data);
		}
	}, [agentId, hostId, projectId, queryClient, revalidationQuery.data]);
	const isMode = !independentMode && catalog?.selectionMode === "mode";
	// A preset must persist the same concrete default the picker already displays.
	// Otherwise an untouched default looks selected but still submits an empty id.
	const presetDefault = keepDefaultSelection && !model && !mode && !catalogFetching
		? offeredModels.find((item) => item.isDefault && isConcreteModelID(item.id)) : undefined;
	useEffect(() => {
		if (!presetDefault) return;
		if (isMode) onModeChange(presetDefault.id);
		else onModelChange(presetDefault.id);
	}, [presetDefault?.id, isMode, onModeChange, onModelChange]);

	const label = roleLabel ? `${roleLabel} ${isMode ? "mode" : "model"}` : t(`settings.models.${role}${isMode ? "Mode" : "Model"}`);
	const warning =
		(revalidationQuery.isError ? (revalidationQuery.error instanceof Error ? revalidationQuery.error.message : t("settings.models.validateFailed")) : undefined) ??
		catalog?.warning ??
		(query.isError ? (query.error instanceof Error ? query.error.message : t("settings.models.loadFailed")) : undefined);

	if (variant === "task") {
		return <>
			<TaskModelSelection id="automation-model" fetching={query.isFetching} agentId={agentId} agentLabel={agentId} projectId={projectId}
				catalog={catalog ? { ...catalog, models: offeredModels } : undefined}
				value={model} mode={mode} effort={effort}
				disabled={agentId === "" || (query.isFetching && !catalog)}
				onModelChange={onModelChange} onModeChange={onModeChange} onEffortChange={onEffortChange}
				onValidityChange={onValidityChange}
				onRefresh={async () => { const refreshed = await refreshAgentModels(agentId, projectId, hostId); queryClient.setQueryData(agentModelsQueryKey(agentId, projectId, hostId), refreshed); }}
			/>
			{warning ? <FieldWarning className={cn("text-xs", warningClassName)} warning={warning} /> : null}
		</>;
	}

	if (isMode) {
		const defaultMode = followCatalogDefaults ? offeredModels.find((item) => item.isDefault && isConcreteModelID(item.id))?.id : "agent";
		const selectedMode = isConcreteModelID(mode) ? mode : "";
		const options = offeredModels.filter((item) => isConcreteModelID(item.id)).map((item) => ({
			value: item.id,
			label: agentModelDisplayLabel(agentId, modelChoiceLabel(item)),
		}));
		// A catalog with no marked mode has no listed default: unset
		// means the agent's own default, which the picker names and can return to.
		const defaultListed = options.some((option) => option.value === defaultMode);
		const shownMode = selectedMode || (defaultListed ? defaultMode : "") || "";
		const selectMode = (value: string) => {
			onModeChange(!keepDefaultSelection && value === defaultMode ? "" : value);
			onModelChange("");
		};
		// The agent picks its own model for each mode, so its modes are the row's
		// effort levels and the model column reads "Auto".
		if (options.length > 0) {
			return (
				<>
					<div className="flex min-w-0 flex-wrap items-center gap-2">
						<span className="text-settings-muted">{t("settings.models.autoRouteLabel")}</span>
						<EffortPicker label={label} value={shownMode} choices={options} triggerClassName="w-fit" onChange={selectMode}
							followLabel={defaultListed ? undefined : t("settings.models.agentDefaultMode")}
							footer={!defaultListed && selectedMode ? <OptionMenuItem onSelect={() => { onModeChange(""); onModelChange(""); }}>{t("settings.models.useAgentMode")}</OptionMenuItem> : undefined} />
					</div>
					{warning && <FieldWarning className={cn("px-1 text-xs leading-row", warningClassName)} warning={warning} />}
				</>
			);
		}
		return (
			<>
				<div className="min-w-0">
					<div className="flex min-w-0 items-center gap-2">
						<SettingsOptionMenu
							aria-label={label}
							value={selectedMode || defaultMode || ""}
							options={options}
							placeholder={t("settings.models.modeNotReported")}
							action={selectedMode && !defaultMode ? { label: t("settings.models.useAgentMode"), onSelect: () => onModeChange("") } : undefined}
							triggerClassName="w-fit"
							disabled={options.length === 0 && !(selectedMode && !defaultMode)}
							onChange={(value) => {
								onModeChange(!keepDefaultSelection && value === defaultMode ? "" : value);
								onModelChange("");
							}}
						/>
					</div>
				</div>
				{warning && <FieldWarning className={cn("px-1 text-xs leading-row", warningClassName)} warning={warning} />}
			</>
		);
	}

	const models = offeredModels.map((item) => ({
		...item,
		label: item.id === "auto" ? t("settings.models.autoRouteLabel") : agentModelDisplayLabel(agentId, item.label),
		...(supportedEfforts ? { efforts: item.efforts ? item.efforts.filter((value) => supportedEfforts.includes(value)) : [...supportedEfforts] } : {}),
		// Explicit choices can opt out of catalog defaults and version limits.
		...(!followCatalogDefaults ? { isDefault: false, defaultEffort: undefined, requiresVersion: undefined, unavailableReason: undefined } : {}),
	}));
	if (supportedEfforts && isConcreteModelID(model) && !models.some((item) => item.id === model)) {
		models.push({ id: model, label: model, efforts: [...supportedEfforts] });
	}
	// When saving explicit picks, an unset model still names the one the
	// agent uses by default rather than a generic placeholder.
	const catalogDefault = followCatalogDefaults ? undefined : catalog?.models?.find((item) => item.isDefault && isConcreteModelID(item.id));
	const unsetLabel = emptyLabel ?? (catalogDefault ? agentModelDisplayLabel(agentId, catalogDefault.label) : undefined);
	const customModelEntry = catalog?.customModelEntry ?? (catalog?.allowCustom || allowCustomFallback ? "direct" : "none");
	const refreshCatalog = async () => {
		const refreshed = await refreshAgentModels(agentId, projectId, hostId);
		queryClient.setQueryData(agentModelsQueryKey(agentId, projectId, hostId), refreshed);
	};
	const selectCatalogModel = (value: string) => {
		onModelChange(value);
		if (!independentMode) onModeChange("");
	};
	const selectCustomModel = (value: string) => {
		onModelChange(value);
		if (!independentMode) onModeChange("");
	};
	// No wrapper: the pickers and the effort warning join the caller's row, so the
	// warning takes its own line there instead of widening the model's column.
	return (
		<>
			<AgentModelCombobox
				hostId={hostId}
				aria-label={label}
				value={model}
				models={models}
				emptyLabel={unsetLabel}
				allowCustom={catalog?.allowCustom}
				customModelEntry={customModelEntry}
				agentLabel={agentId}
				agentId={agentId}
				onRefresh={refreshCatalog}
				refreshing={catalog?.refreshState === "queued" || catalog?.refreshState === "refreshing"}
				refreshError={catalog?.refreshError}
				retryAt={catalog?.retryAt}
				disabled={catalogFetching || agentId === ""}
				onChange={selectCatalogModel}
				onCustom={selectCustomModel}
				triggerClassName={cn(MENU_TRIGGER_CHROME, "w-fit")}
				compact
				recentScope={agentId}
				menuAlign="start"
				effortPlacement="chip"
				warningClassName={warningClassName}
				tuning={{
					effort,
					effortsWithoutModel: supportedEfforts,
					onEffortChange,
					onValidityChange,
					roleLabel: roleLabel ?? t(`settings.models.${role}Role`),
				}}
			/>
			{warning && <FieldWarning className={cn("px-1 text-xs leading-row", warningClassName)} warning={warning} />}
		</>
	);
}

export function ProjectAutoReviewToggle({ checked, onCheckedChange, description }: { checked: boolean; onCheckedChange: (checked: boolean) => void; description?: string }) {
	const { t } = useTranslation();
	return <ProjectToggleRow id="project-auto-review" label={t("settings.project.autoReviewToggle")} description={description ?? t("settings.project.autoReviewDescription")} checked={checked} onCheckedChange={onCheckedChange} />;
}

export function ProjectWorkersRequestReviewToggle({ checked, onCheckedChange }: { checked: boolean; onCheckedChange: (checked: boolean) => void }) {
	const { t } = useTranslation();
	return <ProjectToggleRow id="project-workers-request-review" label={t("settings.project.workersRequestReviewToggle")} description={t("settings.project.workersRequestReviewDescription")} checked={checked} onCheckedChange={onCheckedChange} />;
}

export function ProjectCoAuthorCommitsToggle({ checked, onCheckedChange }: { checked: boolean; onCheckedChange: (checked: boolean) => void }) {
	const { t } = useTranslation();
	return <ProjectToggleRow id="project-co-author-commits" label={t("settings.project.coAuthorCommitsToggle")} description={t("settings.project.coAuthorCommitsDescription")} checked={checked} onCheckedChange={onCheckedChange} />;
}

function ProjectToggleRow({ id, label, description, checked, onCheckedChange }: { id: string; label: string; description: string; checked: boolean; onCheckedChange: (checked: boolean) => void }) {
	return (
		<SettingsRow label={label} description={description}>
			<Switch
				aria-label={label}
				checked={checked}
				id={id}
				onCheckedChange={onCheckedChange}
			/>
		</SettingsRow>
	);
}

function FieldWarning({ warning, className }: { warning: string; className?: string }) {
	return <p className={cn("text-warning", className)}>{warning}</p>;
}
