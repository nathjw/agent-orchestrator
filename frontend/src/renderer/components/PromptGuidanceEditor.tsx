import { useTranslation } from "react-i18next";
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
 const { t } = useTranslation();
 return <section className="space-y-4 px-(--settings-row-inset)" aria-label={t("guidance.title")}>
  <div>
   <h2 className="font-medium">{t("guidance.title")}</h2>
   <p className="mt-1 text-sm text-muted-foreground">{t(scope === "host" ? "guidance.hostHelp" : "guidance.projectHelp")} {t("guidance.taskHelp")}</p>
   <p className="mt-1 text-sm text-muted-foreground">{t("guidance.timing")}</p>
  </div>
  {categories.map(({ key }) => {
   const label = t(`guidance.${key}`);
   const custom = Boolean(value[key]?.trim());
   return <div className="space-y-2" key={key}>
    <div className="flex items-center justify-between gap-3">
     <label className="text-sm font-medium" htmlFor={`${id}-${key}`}>{label}</label>
     <Button type="button" variant="quiet" size="sm" disabled={!value[key]} aria-label={t("guidance.resetLabel", { label })} onClick={() => { const next = { ...value }; delete next[key]; onChange(next); }}>{t("guidance.reset")}</Button>
    </div>
    <p className="text-xs text-muted-foreground" id={`${id}-${key}-source`}>{t(custom ? scope === "host" ? "guidance.customHost" : "guidance.customProject" : scope === "host" ? "guidance.inheritedHost" : "guidance.inheritedProject")}</p>
    <textarea id={`${id}-${key}`} aria-describedby={`${id}-${key}-source`} className="min-h-28 w-full rounded-md border border-input bg-background p-3 text-sm" value={value[key] ?? ""} placeholder={inherited[key]} onChange={event => onChange({ ...value, [key]: event.target.value })} />
    <details className="text-sm text-muted-foreground"><summary className="cursor-pointer">{t("guidance.inherited")}</summary><p className="mt-2 whitespace-pre-wrap">{inherited[key]}</p></details>
   </div>;
  })}
 </section>;
}
