import { useTranslation } from "react-i18next";

export function ErrorDetails({ details }: { details?: string }) {
	const { t } = useTranslation();
	return details ? <details className="mt-2 min-w-0 text-xs">
		<summary className="cursor-pointer font-medium">{t("common.errorDetails")}</summary>
		<pre className="mt-2 max-h-64 select-text overflow-auto whitespace-pre-wrap break-words rounded-md border border-border bg-background/70 p-2 font-mono text-[11px]">{details}</pre>
	</details> : null;
}
