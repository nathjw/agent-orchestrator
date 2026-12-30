import { ChevronRight, FileCode2, FileSpreadsheet, FileText, Image } from "lucide-react";
import type { ComponentProps, ReactNode } from "react";
import { isHtmlArtifact } from "../../packages/shared/artifacts/deliverables";

export function FileIcon({ path }: { path: string }) {
	const Icon = isHtmlArtifact({ path }) || /\.(json|xml|css|js)$/i.test(path) ? FileCode2 :
		/\.(png|jpe?g|webp|gif|avif|svg)$/i.test(path) ? Image :
		/\.(csv|tsv|xlsx?)$/i.test(path) ? FileSpreadsheet : FileText;
	return <Icon aria-hidden />;
}

export function ActionRow({ icon, children, className, chevron = true, ...props }: ComponentProps<"button"> & { icon: ReactNode; chevron?: boolean }) {
	return <button type="button" className={className ? "action-row " + className : "action-row"} {...props}>
		{icon}<span>{children}</span>{chevron && <ChevronRight aria-hidden />}
	</button>;
}
