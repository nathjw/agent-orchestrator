import type { AoBridge } from "../../preload";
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
			showPrivacyGuide: async () => undefined,
			updatePrivacyGuide: async () => false,
			closePrivacyGuide: async () => undefined,
			getAppPrivacy: async () => undefined,
			requestAppPrivacy: async () => undefined,
			openChromeExtensions: async () => undefined,
			scanImportFolder: async ({ path }) => ({ path, repos: [] }),
			checkAncestorRepo: async () => undefined,
		getRepositoryBranch: async () => undefined,
		getGitHubLogin: async (_repoPath?: string) => "",
		listGitHubRepos: async () => [],
		getCachedGitHubOwners: async () => [],
		refreshGitHubOwners: async () => [],
		checkGitHubRepositoryAvailability: async () => ({ available: true }),
			getPathForFile: () => "",
			onOpenFolderPath: () => () => undefined,
			onOpenSessionDeepLink: () => () => undefined,
			onNewSessionShortcut: () => () => undefined,
			onKeyboardShortcutsHelp: () => () => undefined,
			onQuitConfirmRequest: () => () => undefined,
			resolveQuitConfirm: () => undefined,
			onNewShellTerminalShortcut: () => () => undefined,
			onCloseShellTerminalShortcut: () => () => undefined,
			setCloseShellTerminalShortcutEnabled: () => undefined,
			setChatDraftRisk: () => undefined,
			onOpenSettingsShortcut: () => () => undefined,
			onPreviousSessionShortcut: () => () => undefined,
			onNextSessionShortcut: () => () => undefined,
			onPreviousTabShortcut: () => () => undefined,
			onNextTabShortcut: () => () => undefined,
			onShortcut: () => () => undefined,
			reportSessionsShown: () => undefined,
			setMenuAvailability: () => undefined,
			onMenuAction: () => () => undefined,
			onScrollPhase: () => () => undefined,
		},
		terminal: {
			saveDroppedFile: async () => "",
			setFocused: () => undefined,
			onFontSizeShortcut: () => () => undefined,
		},
		artifactZoom: {
			setEngaged: () => undefined,
			onShortcut: () => () => undefined,
		},
		window: {
			getZoomFactor: async () => 1,
			onZoomFactor: () => () => undefined,
			isMaximized: async () => false,
			onMaximized: () => () => undefined,
			isFullScreen: async () => false,
			onFullScreen: () => () => undefined,
		},
		theme: {
			set: async () => undefined,
			persistTerminal: async () => undefined,
			setWindowBackground: async () => undefined,
			setWindowTranslucent: async () => undefined,
		},
		menu: {
			action: async () => undefined,
			notifyShellFocus: () => undefined,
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
		// Outside the desktop app a made link is remembered for this page only.
		sessionShareUrls: (() => {
			const urls = new Map<string, string>();
			return {
				remember: async (baseUrl: string, linkId: string, url: string) => {
					urls.set(`${baseUrl} ${linkId}`, url);
				},
				recall: async (baseUrl: string, linkIds: readonly string[]) =>
					Object.fromEntries(linkIds.flatMap((id) => {
						const url = urls.get(`${baseUrl} ${id}`);
						return url ? [[id, url]] : [];
					})),
				forget: async (baseUrl: string, linkIds: readonly string[]) => {
					for (const id of linkIds) urls.delete(`${baseUrl} ${id}`);
				},
			};
		})(),
		// Publishing reads local files in the main process: desktop only.
		cloudShare: {
			available: async () => false,
			inspect: async () => {
				throw new Error("Sharing needs the Orchestrator desktop app.");
			},
			list: async () => {
				throw new Error("Sharing needs the Orchestrator desktop app.");
			},
			publish: async () => {
				throw new Error("Sharing needs the Orchestrator desktop app.");
			},
			cancel: async () => undefined,
			setAccess: async () => {
				throw new Error("Sharing needs the Orchestrator desktop app.");
			},
			grants: async () => {
				throw new Error("Sharing needs the Orchestrator desktop app.");
			},
			invite: async () => {
				throw new Error("Sharing needs the Orchestrator desktop app.");
			},
			removeGrant: async () => {
				throw new Error("Sharing needs the Orchestrator desktop app.");
			},
			unpublish: async () => {
				throw new Error("Sharing needs the Orchestrator desktop app.");
			},
			onProgress: () => () => undefined,
		},
		cloudArtifact: {
			fetch: async (url: string) => {
				const response = await fetch(url);
				if (!response.ok) throw new Error(`Artifact request failed (${response.status})`);
				return new Uint8Array(await response.arrayBuffer());
			},
			openFolder: async () => {
				throw new Error("Opening a folder needs the desktop app");
			},
			onFrameNavigated: () => () => undefined,
		},
		artifactSnapshot: {
			request: async () => false,
		},
		daemon: {
			getStatus: async () => ({
				state: "stopped",
				message: "Electron preload is not available in browser preview.",
			}),
			start: async () => ({ state: "starting" }),
			stop: async () => ({ state: "stopped" }),
			restart: async () => ({ state: "starting" }),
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
			devBounce: async () => undefined,
			onClick: () => () => undefined,
			onPlaySound: () => () => undefined,
			reportSoundFailure: () => undefined,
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
			setRecording: async () => undefined,
		},
		// The daemon-served web build has no Electron bridge and so no access to
		// ~/.ao/remotes.json. Reporting no hosts leaves the UI showing local only,
		// which is the truth there.
		remotes: {
			list: async () => [],
			syncAccountHosts: async () => undefined,
			linkAccountHost: async () => { throw new Error("remote hosts need the desktop app"); },
			add: async () => "offline" as const,
			update: async () => "offline" as const,
			remove: async () => undefined,
			connect: async () => { throw new Error("remote hosts need the desktop app"); },
			disconnect: async () => undefined,
			computerName: async () => { throw new Error("remote hosts need the desktop app"); },
			previewUrl: async (_hostId: string, _sessionId: string, sourceUrl: string) => sourceUrl,
			resolvePreviewUrl: async (_hostId: string, _sessionId: string, viewedUrl: string) => viewedUrl,
			agentBrowserUrl: async () => "",
			externalUrl: async (_hostId: string, url: string) => url,
		},
		cloud: {
			getSession: async () => null,
			signIn: async () => undefined,
			signOut: async () => undefined,
			cancelProviderAuth: async () => undefined,
			connectProviderAuth: async () => {
				throw new Error("Cloud provider sign-in requires the desktop app.");
			},
			localAuthAvailable: async () => false,
			localRegister: async () => {
				throw new Error("Orchestrator Cloud sign-in requires the desktop app.");
			},
			localLogin: async () => {
				throw new Error("Orchestrator Cloud sign-in requires the desktop app.");
			},
			onSessionChanged: () => () => undefined,
			onOpenShareLink: () => () => undefined,
			takePendingShareLink: async () => null,
			pushFolderToRepository: async () => ({ status: "error", code: "invalid_request", message: "Uploading folders requires the desktop app." }),
			previewFolderUpload: async () => ({ status: "error", code: "invalid_request", message: "Uploading folders requires the desktop app." }),
			takePendingSignIn: async () => null,
		},
		cloudCp: {
			request: async () => {
				throw new Error("Orchestrator Cloud requests require the desktop app.");
			},
			requestBinary: async () => {
				throw new Error("Orchestrator Cloud requests require the desktop app.");
			},
			cancelBinary: () => undefined,
			openStream: async () => {
				throw new Error("Orchestrator Cloud event streams require the desktop app.");
			},
			closeStream: () => undefined,
			onStreamEvent: () => () => undefined,
			agentBrowserUrl: async () => "",
		},
	} satisfies AoBridge);

// The thin preload exposes a deliberately smaller capability surface. Use the
// existing browser fallbacks for unavailable desktop operations, never upstream
// IPC handlers. Normal upstream builds retain their original bridge semantics.
export const aoBridge: AoBridge = import.meta.env.VITE_AO_THIN_CLIENT === "1"
	? Object.fromEntries(Object.entries(fallbackBridge).map(([key, fallback]) => [key, {
		...fallback, ...window.ao?.[key as keyof AoBridge],
	}])) as unknown as AoBridge
	: window.ao ?? fallbackBridge;
