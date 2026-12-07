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
import { MENU_GHOST_TRIGGER_CHROME, MENU_TRIGGER_CHROME, OptionMenuItem } from "../ui/option-menu";
import { cn } from "../../lib/utils";

export function AgentModelField({
	role,
	variant = "settings",
	triggerVariant,
	agentId,
	hostId,
	model,
	mode,
	effort,
	onModelChange,
	onModeChange,
	onEffortChange,
	onValidityChange,
	warningClassName,
	keepDefaultSelection = false,
	roleLabel,
}: {
	role: "worker" | "orchestrator" | "reviewer";
	variant?: "settings" | "task";
	triggerVariant?: "secondary" | "ghost";
	agentId: string;
	hostId?: string;
	model: string;
	mode: string;
	effort: string;
	onModelChange: (value: string) => void;
	onModeChange: (value: string) => void;
	onEffortChange: (value: string) => void;
	onValidityChange: (valid: boolean) => void;
	/** Where the warning sits in the caller's layout (a row gives it its own line). */
	warningClassName?: string;
	/** Named presets keep an explicit native mode instead of inheriting a role. */
	keepDefaultSelection?: boolean;
	roleLabel?: string;
}) {
	const { t } = useTranslation();
	const queryClient = useQueryClient();
	const query = useQuery(agentModelsQueryOptions(agentId, hostId));
	const catalog: AgentModelCatalog | undefined = query.data;
	const catalogFetching = query.isFetching && !catalog;
	const { models: offeredModels } = useOfferedModels(agentId, catalog?.models, { hostId, keep: [model, mode] });
	const revalidationQuery = useQuery({
		queryKey: ["agent-model-revalidation", hostId ?? LOCAL_HOST, agentId, catalog?.validatedAt ?? ""],
		queryFn: () => revalidateAgentModels(agentId, hostId),
		enabled: agentId !== "" && catalog?.refreshRecommended === true,
		staleTime: Number.POSITIVE_INFINITY,
		retry: false,
	});
	useEffect(() => {
		if (revalidationQuery.data) {
			queryClient.setQueryData(agentModelsQueryKey(agentId, hostId), revalidationQuery.data);
		}
	}, [agentId, hostId, queryClient, revalidationQuery.data]);
	const isMode = catalog?.selectionMode === "mode";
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
			<TaskModelSelection id="automation-model" fetching={query.isFetching} agentId={agentId} agentLabel={agentId}
				catalog={catalog ? { ...catalog, models: offeredModels } : undefined}
				value={model} mode={mode} effort={effort}
				disabled={agentId === "" || (query.isFetching && !catalog)}
				onModelChange={onModelChange} onModeChange={onModeChange} onEffortChange={onEffortChange}
				onValidityChange={onValidityChange}
				onRefresh={async () => { const refreshed = await refreshAgentModels(agentId, hostId); queryClient.setQueryData(agentModelsQueryKey(agentId, hostId), refreshed); }}
			/>
			{warning ? <FieldWarning className={cn("text-xs", warningClassName)} warning={warning} /> : null}
		</>;
	}

	if (isMode) {
		const defaultMode = offeredModels.find((item) => item.isDefault && isConcreteModelID(item.id))?.id;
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
						<EffortPicker label={label} value={shownMode} choices={options} triggerClassName="w-fit" triggerVariant={triggerVariant} onChange={selectMode}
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
							triggerClassName="w-fit" triggerVariant={triggerVariant}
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
	}));
	const customModelEntry = catalog?.customModelEntry ?? (catalog?.allowCustom ? "direct" : "none");
	const refreshCatalog = async () => {
		const refreshed = await refreshAgentModels(agentId, hostId);
		queryClient.setQueryData(agentModelsQueryKey(agentId, hostId), refreshed);
	};
	const selectCatalogModel = (value: string) => {
		onModelChange(value);
		onModeChange("");
	};
	const selectCustomModel = (value: string) => {
		onModelChange(value);
		onModeChange("");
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
				triggerClassName={cn(triggerVariant === "ghost" ? MENU_GHOST_TRIGGER_CHROME : MENU_TRIGGER_CHROME, "w-fit")}
				effortTriggerVariant={triggerVariant}
				compact
				recentScope={agentId}
				menuAlign="start"
				effortPlacement="chip"
				warningClassName={warningClassName}
				tuning={{
					effort,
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
