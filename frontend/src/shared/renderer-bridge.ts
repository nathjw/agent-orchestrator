// Renderer capability contract. Electron IPC is implemented only by the thin preload.
import { type AppMenuActionId, type AppMenuAvailability, type ArtifactZoomAction, type AppShortcutEvent, type KeybindingOverrides } from "./shortcuts";
import { type ScrollPhase } from "./scroll-phase";
import { type SideCloseRequest, type SideCloseState } from "./side-close";
import { type ChatDraftBoundaryKind, type ChatDraftDialogCopy } from "./chat-draft-risk";
import type { DaemonStatus } from "./daemon-status";
import type { RemoteHostView } from "../main/remotes-ipc";
import type { ConnectedHostView } from "../main/remote-registry";
import type { RemoteSaveResult } from "../main/remote-request";
import type { EditorHandoffState, EditorHandoffStateOptions, EditorId, EditorPreferenceState, OpenArtifactInBrowserInput, OpenSessionArtifactsInput, ChatPathActionInput, OpenSessionTargetInput, OpenSessionTargetResult } from "./editor-handoff";
import type { UiSettings } from "../main/ui-settings";
export type AoBridge = {
	triage: {
		launch: () => Promise<TriageResult>;
	};
	app: {
		getVersion: () => Promise<string>;
		clientUpdate?: import("./client-update").ClientUpdateBridge;
		openExternal: (url: string) => Promise<void>;
		onCloseShellTerminalShortcut: (listener: () => void) => () => void;
		setCloseShellTerminalShortcutEnabled: (enabled: boolean) => void;
		setChatDraftRisk: (risks: readonly ChatDraftBoundaryKind[], copy?: ChatDraftDialogCopy) => void;
		onPreviousTabShortcut: (listener: () => void) => () => void;
		onNextTabShortcut: (listener: () => void) => () => void;
		onShortcut: (listener: (event: AppShortcutEvent) => void) => () => void;
		setMenuAvailability: (availability: AppMenuAvailability) => void;
		onMenuAction: (listener: (action: AppMenuActionId) => void) => () => void;
		onScrollPhase: (listener: (phase: ScrollPhase) => void) => () => void;
	};
	terminal: {
		setFocused: (focused: boolean, handlesFontSize?: boolean) => void;
		onFontSizeShortcut: (listener: (delta: -1 | 1) => void) => () => void;
	};
	artifactZoom: {
		/** Whether an artifact viewer that can zoom is under the pointer or holds focus; main then claims the zoom chords. */
		setEngaged: (engaged: boolean) => void;
		onShortcut: (listener: (action: ArtifactZoomAction) => void) => () => void;
	};
	window: {
		isMaximized: () => Promise<boolean>;
		isFullScreen: () => Promise<boolean>;
		onFullScreen: (listener: (fullScreen: boolean) => void) => () => void;
	};
	theme: {
		set: (preference: "light" | "dark" | "system") => Promise<void>;
		setWindowTranslucent: (enabled: boolean) => Promise<void>;
	};
	menu: {
		action: (action: string) => Promise<void>;
	};
	clipboard: {
		/** Paste into the focused control without exposing clipboard contents. */
		paste?: () => Promise<void>;
		writeText: (text: string) => Promise<void>;
		readText: () => Promise<string>;
		writeImage: (bytes: Uint8Array) => Promise<void>;
	};
	chatImage: {
		fetch: (url: string) => Promise<{
			bytes: Uint8Array;
			mimeType: string;
		}>;
		save: (input: {
			name: string;
			bytes: Uint8Array;
		}) => Promise<boolean>;
	};
	daemon: {
		getStatus: () => Promise<DaemonStatus>;
		onStatus: (listener: (status: DaemonStatus) => void) => () => void;
	};
	sideChats: {
		protocolVersion: 1;
		mode: "desktop" | "web";
		capture: () => Promise<void>;
		requestClose: (input: SideCloseRequest) => Promise<SideCloseState>;
		getCloseState: (sessionId: string) => Promise<SideCloseState>;
		onCloseStateChanged: (listener: (state: SideCloseState) => void) => () => void;
	};
	editorHandoff: {
		pathAction: (input: ChatPathActionInput) => Promise<void>;
		getState: (sessionId: string, options?: EditorHandoffStateOptions) => Promise<EditorHandoffState>;
		getEditors: () => Promise<EditorPreferenceState>;
		setPreferredEditor: (editorId: EditorId) => Promise<EditorId>;
		open: (input: OpenSessionTargetInput) => Promise<OpenSessionTargetResult>;
		openArtifacts: (input: OpenSessionArtifactsInput) => Promise<OpenSessionTargetResult>;
		openArtifactInBrowser: (input: OpenArtifactInBrowserInput) => Promise<void>;
		copyWorkspacePath: (sessionId: string) => Promise<void>;
	};
	notifications: {
		show: (notification: {
			id: string;
			title: string;
			body?: string;
			type?: string;
			watched?: boolean;
		}) => Promise<void>;
		setBadge: (count: number) => Promise<void>;
		onClick: (listener: (id: string) => void) => () => void;
	};
	uiSettings: {
		get: () => Promise<UiSettings>;
		set: (settings: Partial<UiSettings>) => Promise<UiSettings>;
	};
	keybindings: {
		get: () => Promise<KeybindingOverrides>;
		set: (overrides: KeybindingOverrides) => Promise<KeybindingOverrides>;
	};
	remotes: {
		onSandboxHost: (listener: (result: { hostId: string } | { error: string }) => void) => () => void;
		list: () => Promise<RemoteHostView[]>;
		add: (input: {
			label: string;
			url: string;
			password: string;
		}) => Promise<RemoteSaveResult>;
		update: (url: string, changes: {
			label?: string;
			url?: string;
			password?: string;
		}) => Promise<RemoteSaveResult>;
		remove: (url: string) => Promise<void>;
		connect: (url: string, hostId?: string) => Promise<ConnectedHostView>;
		disconnect: (url: string) => Promise<void>;
		downloadArtifact: (hostId: string, request: { sessionId: string; path: string; version?: number }) => Promise<{ status: "saved" | "cancelled" }>;
		previewUrl: (hostId: string, sessionId: string, sourceUrl: string) => Promise<string>;
		externalUrl: (hostId: string, url: string) => Promise<string>;
	};
};
type TriageResult = {
	ok: true;
} | {
	ok: false;
	error: "terminal-failed" | "desktop-required";
	command?: string;
};
