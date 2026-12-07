import type { ReactNode } from "react";
import { cn } from "../lib/utils";
import { useWindowFullScreen } from "../hooks/useWindowFullScreen";
import { isMacPlatform } from "../lib/platform";
import { PageTopbarSurface } from "./PageTopbar";

/**
 * Shared inset center panel: sidebar-colored outer frame with a bordered inner
 * surface. Used by the shell's app routes (kanban / session), the welcome board,
 * and settings. Chrome lives in `styles.css` (`center-panel-shell` +
 * `center-panel-surface`).
 *
 * `titlebarAlign` (default true) pulls Board/Terminal titles up level with the
 * window chrome on macOS. Other platforms retain their native titlebar.
 */
export function CenterPanelShell({
	className,
	children,
	titlebarAlign = true,
	notifications = false,
	topbar = true,
}: {
	/** Extra classes on the outer frame. */
	className?: string;
	children: ReactNode;
	/** When false, keep the default panel insets (Settings). */
	titlebarAlign?: boolean;
	/** Workspace pages opt in; utility and settings pages keep quiet chrome. */
	notifications?: boolean;
	/** False for a page with no top bar: the panel grows into the band above it. */
	topbar?: boolean;
}) {
	const isFullScreen = useWindowFullScreen();
	const isMac = isMacPlatform();
	const align = titlebarAlign && isMac;
	// On macOS the top bar floats on the window chrome, except in native fullscreen.
	const floatingTopbar = align && !isFullScreen;
	const bare = floatingTopbar && !topbar;

	return (
		<div
			className={cn(
				"center-panel-shell",
				align && "center-panel-shell--mac",
				// The top bar floats on the window chrome; the panel starts below it.
				floatingTopbar && topbar && "center-panel-shell--floating-topbar",
				bare && "center-panel-shell--bare",
				align && isFullScreen && "center-panel-shell--fullscreen",
				className,
			)}
		>
			<PageTopbarSurface notifications={notifications}>{children}</PageTopbarSurface>
		</div>
	);
}
