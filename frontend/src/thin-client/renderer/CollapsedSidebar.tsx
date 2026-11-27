import { useCanGoBack, useRouter } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { ArrowLeft, ArrowRight, PanelLeft } from "../../renderer/components/app-icons";
import { useCanGoForward } from "../../renderer/components/TitlebarNav";
import { Button } from "../../renderer/components/ui/button";
import { useUiStore } from "../../renderer/stores/ui-store";
import { useBackNavigationAction } from "../../renderer/lib/back-navigation";

/** The sidebar's animated gap reserves this rail plus an 8px content gutter. */
export function CollapsedSidebar({ expanded, notifications }: { expanded: boolean; notifications?: ReactNode }) {
	const router = useRouter();
	const canGoBack = useCanGoBack();
	const temporaryBack = useBackNavigationAction();
	const canGoForward = useCanGoForward();
	const toggleSidebar = useUiStore((state) => state.toggleSidebar);
	// Keep the history subscription mounted while expanded so Forward retains its tip.
	if (expanded) return null;
	return <aside aria-label="Collapsed navigation" data-thin-collapsed-sidebar=""
		className="absolute inset-y-0 left-0 flex w-12 flex-col items-center gap-1 border-r border-sidebar-border bg-sidebar py-2">
		<Button variant="quiet" size="icon-sm" aria-label="Expand sidebar" title="Expand sidebar" onClick={toggleSidebar}><PanelLeft aria-hidden="true" className="size-icon-lg" /></Button>
		{notifications}
		<Button variant="quiet" size="icon-sm" aria-label="Go back" title="Go back" disabled={!canGoBack && !temporaryBack.canDismiss} onClick={() => { if (!temporaryBack.dismiss?.()) router.history.back(); }}><ArrowLeft aria-hidden="true" className="size-icon-lg" /></Button>
		<Button variant="quiet" size="icon-sm" aria-label="Go forward" title="Go forward" disabled={!canGoForward} onClick={() => router.history.forward()}><ArrowRight aria-hidden="true" className="size-icon-lg" /></Button>
	</aside>;
}
