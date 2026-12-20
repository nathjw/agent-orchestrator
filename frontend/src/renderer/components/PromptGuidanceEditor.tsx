import { useId } from "react";
import type { components } from "../../api/schema";
import { Button } from "./ui/button";

export type PromptGuidance = components["schemas"]["PromptGuidance"];
const categories = [
 { key: "implementation" },
 { key: "review" },
 { key: "planning" },
] as const;

export function resolvePromptGuidance(defaults: PromptGuidance, overrides?: PromptGuidance): PromptGuidance {
 return Object.fromEntries(categories.map(({ key }) => [key, overrides?.[key]?.trim() ? overrides[key] : defaults[key]]));
}

export function promptGuidanceError(value?: PromptGuidance): keyof PromptGuidance | undefined {
 for (const { key } of categories) {
  const text = value?.[key] ?? "";
  if (new TextEncoder().encode(text).length > 16 * 1024 || text.includes("\0")) return key;
 }
 return undefined;
}

export function PromptGuidanceEditor({ value = {}, inherited, scope, onChange }: {
 value?: PromptGuidance;
 inherited: PromptGuidance;
 scope: "host" | "project";
 onChange: (value: PromptGuidance) => void;
}) {
 const id = useId();
 return <section className="space-y-4 px-(--settings-row-inset)" aria-label="Prompt guidance">
  <div>
   <h2 className="font-medium">Prompt guidance</h2>
   <p className="mt-1 text-sm text-muted-foreground">{scope === "host" ? "Defaults for every project and session on this host. Projects can override each category." : "Override this host’s guidance for this project."} Leave a field blank to inherit. Task and review briefs add specific instructions.</p>
   <p className="mt-1 text-sm text-muted-foreground">Changes apply when session instructions are rebuilt and to subsequent review tasks. Running turns keep their current instructions. Permissions and workflow approvals are unchanged.</p>
  </div>
  {categories.map(({ key }) => {
   const label = guidanceLabels[key];
   const custom = Boolean(value[key]?.trim());
   return <div className="space-y-2" key={key}>
    <div className="flex items-center justify-between gap-3">
     <label className="text-sm font-medium" htmlFor={`${id}-${key}`}>{label}</label>
     <Button type="button" variant="quiet" size="sm" disabled={!value[key]} aria-label={`Reset ${label} to inherited guidance`} onClick={() => { const next = { ...value }; delete next[key]; onChange(next); }}>Reset</Button>
    </div>
    <p className="text-xs text-muted-foreground" id={`${id}-${key}-source`}>{custom ? (scope === "host" ? "Custom host guidance" : "Custom project guidance") : scope === "host" ? "Using built-in guidance" : "Using inherited guidance"}</p>
    <textarea id={`${id}-${key}`} aria-describedby={`${id}-${key}-source`} className="min-h-28 w-full rounded-md border border-input bg-background p-3 text-sm" value={value[key] ?? ""} placeholder={inherited[key]} onChange={event => onChange({ ...value, [key]: event.target.value })} />
    <details className="text-sm text-muted-foreground"><summary className="cursor-pointer">Inherited guidance</summary><p className="mt-2 whitespace-pre-wrap">{inherited[key]}</p></details>
   </div>;
  })}
 </section>;
}

export const guidanceLabels = {
	implementation: "Implementation and verification",
	review: "Code review",
	planning: "Planning and outputs",
};
