import type { ReactNode } from "react";
import { AppLink } from "../AppLink";
import { openLinkInSystemBrowser } from "../../lib/external-link-policy";

export function MarkdownExternalLink({ href, children, noHoverPreview }: { href: string; noHoverPreview?: boolean; children?: ReactNode }) {
	return <AppLink href={href} noHoverPreview={noHoverPreview} target="_blank" rel="noreferrer noopener" onClick={(event) => {
		if (href.startsWith("mailto:")) {
			event.preventDefault();
			void openLinkInSystemBrowser(href);
		}
	}}>{children}</AppLink>;
}
