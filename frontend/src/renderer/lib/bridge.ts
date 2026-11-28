import type { AoBridge } from "../../shared/renderer-bridge";
import { coerceUiSettings, DEFAULT_UI_SETTINGS } from "../../shared/ui-locale";
import { createWebSideCloseBridge } from "./web-side-close";
import { SIDE_CLOSE_PROTOCOL_VERSION } from "../../shared/side-close";


const fallbackBridge = ({
		triage: {
			launch: async () => ({ ok: false, error: "report.desktopRequired" as const }),
		},
		dictation: {
			start: async () => undefined,
			stop: async () => undefined,
			cancel: async () => undefined,
			onEvent: () => () => undefined,
		},
		app: {
			getVersion: async () => "0.0.0-preview",
			chooseDirectory: async () => null,
			checkGitRepository: async () => true,
			openExternal: async (url: string) => {
				window.open(url, "_blank", "noopener,noreferrer");
			},
			scanImportFolder: async ({ path }) => ({ path, repos: [] }),
			checkAncestorRepo: async () => undefined,
		getRepositoryBranch: async () => undefined,
		listGitHubRepos: async () => [],
		getCachedGitHubOwners: async () => [],
		refreshGitHubOwners: async () => [],
		checkGitHubRepositoryAvailability: async () => ({ available: true }),
			onCloseShellTerminalShortcut: () => () => undefined,
			setCloseShellTerminalShortcutEnabled: () => undefined,
			setChatDraftRisk: () => undefined,
			onPreviousTabShortcut: () => () => undefined,
			onNextTabShortcut: () => () => undefined,
			onShortcut: () => () => undefined,
			setMenuAvailability: () => undefined,
			onMenuAction: () => () => undefined,
			onScrollPhase: () => () => undefined,
		},
		terminal: {
			setFocused: () => undefined,
			onFontSizeShortcut: () => () => undefined,
		},
		artifactZoom: {
			setEngaged: () => undefined,
			onShortcut: () => () => undefined,
		},
		window: {
			isMaximized: async () => false,
			isFullScreen: async () => false,
			onFullScreen: () => () => undefined,
		},
		theme: {
			set: async () => undefined,
			setWindowTranslucent: async () => undefined,
		},
		menu: {
			action: async () => undefined,
		},
		clipboard: {
			writeText: async (text: string) => {
				if (navigator.clipboard?.writeText) {
					await navigator.clipboard.writeText(text);
				}
			},
			readText: async () => (navigator.clipboard?.readText ? navigator.clipboard.readText() : ""),
			writeImage: async (bytes: Uint8Array) => {
				await navigator.clipboard.write([new ClipboardItem({ "image/png": new Blob([new Uint8Array(bytes)], { type: "image/png" }) })]);
			},
		},
		chatImage: {
			fetch: async (url: string) => {
				const response = await fetch(url);
				if (!response.ok) throw new Error(`Image request failed (${response.status})`);
				const blob = await response.blob();
				return { bytes: new Uint8Array(await blob.arrayBuffer()), mimeType: blob.type };
			},
			save: async ({ name, bytes }: { name: string; bytes: Uint8Array }) => {
				const url = URL.createObjectURL(new Blob([new Uint8Array(bytes)]));
				const link = document.createElement("a");
				link.href = url;
				link.download = name;
				link.click();
				setTimeout(() => URL.revokeObjectURL(url), 0);
				return true;
			},
		},
		daemon: {
			getStatus: async () => ({
				state: "stopped",
				message: "Electron preload is not available in browser preview.",
			}),
			onStatus: () => () => undefined,
		},
		agentLogin: { request: async () => null },
		sideChats: import.meta.env.VITE_NO_ELECTRON === "1" ? createWebSideCloseBridge() : {
			protocolVersion: SIDE_CLOSE_PROTOCOL_VERSION,
			mode: "desktop",
			capture: async () => { throw new Error("Desktop side chat bridge is unavailable. Reload the desktop app."); },
			requestClose: async () => { throw new Error("Desktop side chat bridge is unavailable. Reload the desktop app."); },
			getCloseState: async () => { throw new Error("Desktop side chat bridge is unavailable. Reload the desktop app."); },
			onCloseStateChanged: () => () => {},
		},
		editorHandoff: {
			pathAction: async () => { throw new Error("Desktop app is required to open local paths."); },
			getState: async () => ({
				targets: [],
				preferredEditorId: "cursor",
				workspaceAvailable: false,
				unavailableReason: "Desktop app is required to open a workspace.",
			}),
			getEditors: async () => ({ editors: [], preferredEditorId: "cursor" }),
			setPreferredEditor: async () => {
				throw new Error("Desktop app is required to choose an editor.");
			},
			open: async () => {
				throw new Error("Desktop app is required to open a workspace.");
			},
			openArtifacts: async () => {
				throw new Error("Desktop app is required to open artifacts.");
			},
			openArtifactInBrowser: async () => {
				throw new Error("Desktop app is required to open artifacts.");
			},
			copyWorkspacePath: async () => {
				throw new Error("Desktop app is required to copy a workspace path.");
			},
		},
		notifications: {
			show: async () => undefined,
			setBadge: async () => undefined,
			onClick: () => () => undefined,
		},
		tray: {
			setAttentionState: () => undefined,
			onOpenSession: () => () => undefined,
		},
		uiSettings: {
			get: async () => ({ ...DEFAULT_UI_SETTINGS }),
			set: async (settings) => coerceUiSettings({ ...DEFAULT_UI_SETTINGS, ...settings }),
		},
		keybindings: {
			get: async () => ({}),
			set: async (overrides) => overrides,
		},
		// The daemon-served web build has no Electron bridge and so no access to
		// ~/.ao/remotes.json. Reporting no hosts leaves the UI showing local only,
		// which is the truth there.
		remotes: {
			list: async () => [],
			add: async () => "offline" as const,
			update: async () => "offline" as const,
			remove: async () => undefined,
			connect: async () => { throw new Error("remote hosts need the desktop app"); },
			disconnect: async () => undefined,
			previewUrl: async (_hostId: string, _sessionId: string, sourceUrl: string) => sourceUrl,
			resolvePreviewUrl: async (_hostId: string, _sessionId: string, viewedUrl: string) => viewedUrl,
			agentBrowserUrl: async () => "",
			externalUrl: async (_hostId: string, url: string) => url,
		},
	} satisfies AoBridge);

// Shared views use renderer fallbacks for capabilities absent from the thin preload.
export const aoBridge: AoBridge = Object.fromEntries(
	Object.entries(fallbackBridge).map(([key, fallback]) => [key, {
		...fallback, ...window.ao?.[key as keyof AoBridge],
	}]),
) as AoBridge;
