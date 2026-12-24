import { useEffect, useState } from "react";
import type { components } from "../../api/schema";
import { useAgentReadinessQuery } from "../../renderer/hooks/useAgentReadinessQuery";
import { isLaunchableAgent } from "../../renderer/lib/agent-select-options";
import { KNOWN_REVIEWER_HARNESS_IDS } from "../../renderer/lib/reviewer-harnesses";
import { RequiredAgentField } from "../../renderer/components/CreateProjectAgentSheet";
import { AgentModelField } from "../../renderer/components/settings/ProjectAgentRoleControls";
import { ProjectRolePermissions } from "../../renderer/components/settings/ProjectRolePermissions";
import { ConfigMemoryOptIn } from "../../renderer/components/MemoryOptIn";
import { Button } from "../../renderer/components/ui/button";

type Reviewer = components["schemas"]["WorkQueueSettings"]["reviewer"];
type Update = (current: Reviewer[]) => Reviewer[];

/** The owning host supplies every harness/model choice; this editor starts no agents. */
export function AdditionalReviewersEditor({
	value,
	hostId,
 memoryDirectory,
	onChange,
	onValidityChange,
}: {
	value: Reviewer[];
	hostId?: string;
 memoryDirectory?: string;
	onChange: (update: Update) => void;
	onValidityChange: (valid: boolean) => void;
}) {
	const agents = useAgentReadinessQuery(true, hostId);
	const [validity, setValidity] = useState<Record<number, boolean>>({});
	const valid =
		value.length <= 8 &&
		value.every(
			(reviewer, index) =>
				Boolean(reviewer.harness) && validity[index] !== false,
		);
	useEffect(() => onValidityChange(valid), [valid, onValidityChange]);
	const patch = (index: number, update: (current: Reviewer) => Reviewer) =>
		onChange((current) =>
			current.map((reviewer, i) => (i === index ? update(reviewer) : reviewer)),
		);
	return (
		<section
			aria-label="Additional adversarial reviewers"
			className="additional-reviewers space-y-4 p-4"
		>
			<div>
				<h3 className="text-sm font-medium">
					Additional adversarial reviewers{" "}
					<span className="text-muted-foreground">· {value.length}</span>
				</h3>
				<p className="mt-1 text-xs text-muted-foreground">
					Optional second opinions. Each reviews independently; the main
					reviewer waits for every report, verifies the findings, then publishes
					one final review.
				</p>
			</div>
			{value.map((reviewer, index) => {
				const label = `Additional reviewer ${index + 1}`;
				const config = reviewer.agentConfig ?? {};
				const patchConfig = (
					change: Partial<NonNullable<Reviewer["agentConfig"]>>,
				) =>
					patch(index, (current) => ({
						...current,
						agentConfig: { ...current.agentConfig, ...change },
					}));
				return (
					<fieldset
						key={index}
						aria-label={label}
						className="space-y-3 rounded-lg border border-border/50 p-3"
					>
						<div className="flex items-center justify-between">
							<legend className="text-sm">{label}</legend>
							<Button
								type="button"
								variant="quiet"
								size="sm"
								aria-label={`Remove ${label.toLowerCase()}`}
								onClick={() => {
									setValidity({});
									onChange((current) => current.filter((_, i) => i !== index));
								}}
							>
								Remove
							</Button>
						</div>
						<div className="flex flex-wrap gap-2">
							<RequiredAgentField
								id={`additional-reviewer-${index}`}
								label={`${label} harness`}
								value={reviewer.harness}
								placeholder="Choose harness"
								variant="settings-control"
								agents={agents.data?.agents.filter(
									(agent) =>
										isLaunchableAgent(agent) &&
										KNOWN_REVIEWER_HARNESS_IDS.has(agent.id),
								)}
								hostId={hostId}
								onChange={(harness) =>
									patch(index, current => ({ harness, agentConfig: {useMemories: current.agentConfig?.useMemories} }))
								}
							/>
							<AgentModelField
								role="reviewer"
								reviewerIndex={index + 1}
								roleLabel={label}
								agentId={reviewer.harness}
								hostId={hostId}
								model={config.model ?? ""}
								mode={config.mode ?? ""}
								effort={config.effort ?? ""}
								keepDefaultSelection
								onModelChange={(model) => patchConfig({ model })}
								onModeChange={(mode) => patchConfig({ mode })}
								onEffortChange={(effort) => patchConfig({ effort })}
								onValidityChange={(next) =>
									setValidity((current) =>
										current[index] === next
											? current
											: { ...current, [index]: next },
									)
								}
							/>
						</div>
						<div className="flex items-center justify-between gap-4 text-sm text-muted-foreground">
							<span>Approval</span>
							<ProjectRolePermissions
								role="reviewer"
								label={`${label} approval`}
								agent={reviewer.harness}
								value={config.permissions ?? ""}
								onChange={(permissions) => patchConfig({ permissions })}
							/>
						</div>
						<ConfigMemoryOptIn hostId={hostId} directory={memoryDirectory} harness={reviewer.harness} value={config.useMemories} onChange={useMemories => patchConfig({useMemories})} />
					</fieldset>
				);
			})}
			<Button
				type="button"
				variant="secondary"
				size="sm"
				disabled={value.length >= 8}
				onClick={() =>
					onChange((current) => [...current, { harness: "", agentConfig: {} }])
				}
			>
				Add adversarial reviewer
			</Button>
		</section>
	);
}
