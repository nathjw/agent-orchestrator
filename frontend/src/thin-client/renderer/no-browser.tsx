import { memo, type ComponentProps } from "react";
import type * as Upstream from "../../renderer/components/BrowserPanel";
export type { BrowserAnnotationQueueModel } from "../../renderer/components/BrowserPanel";

const unavailable = () => undefined;
export const useBrowserAnnotationQueue: typeof Upstream.useBrowserAnnotationQueue = () => ({
	status: "idle",
	error: "",
	queuedCount: 0,
	beginPicking: unavailable,
	cancelPicking: unavailable,
	enqueue: unavailable,
	failPicking: unavailable,
	retryQueued: unavailable,
});
export const BrowserPanelView = memo(function NoEmbeddedBrowser(
	_props: ComponentProps<typeof Upstream.BrowserPanelView>,
) {
	return (
		<p className="p-6 text-sm text-muted-foreground">
			Embedded browser previews and browser automation are disabled in AO Remote.
		</p>
	);
});
export const BrowserPanel: typeof Upstream.BrowserPanel = () => (
	<BrowserPanelView {...({} as ComponentProps<typeof Upstream.BrowserPanelView>)} />
);
