// Renderer capability contract. Electron IPC is implemented only by the thin preload.
import { type AppMenuActionId, type AppMenuAvailability, type ArtifactZoomAction, type AppShortcutEvent, type KeybindingOverrides, type QuitConfirmRequest } from "./shortcuts";
import { type ScrollPhase } from "./scroll-phase";
import { type SideCloseRequest, type SideCloseState } from "./side-close";
import { type ChatDraftBoundaryKind, type ChatDraftDialogCopy } from "./chat-draft-risk";
import { type TrayAttentionState, type TrayOpenSessionTarget } from "./tray";
import type { DaemonStatus } from "./daemon-status";
import type { AgentLoginRequest, AgentLoginResponse } from "../main/agent-login-ipc";
import type { DictationEvent } from "./dictation";
import type { RemoteHostView } from "../main/remotes-ipc";
import type { ConnectedHostView } from "../main/remote-registry";
import type { RemoteHealth } from "../main/remote-request";
import type { EditorHandoffState, EditorHandoffStateOptions, EditorId, EditorPreferenceState, OpenArtifactInBrowserInput, OpenSessionArtifactsInput, ChatPathActionInput, OpenSessionTargetInput, OpenSessionTargetResult } from "./editor-handoff";
import type { PrivacyGuideRequest, PrivacyGuideTarget, PrivacyPane } from "../main/privacy-guide";
import type { UiSettings } from "../main/ui-settings";
export type ImportFolderMode = "project" | "workspace";
export type ImportRepoScan = {
	name: string;
	path: string;
	relativePath: string;
	branch: string;
	remote: string;
	hasRemote: boolean;
	isRepo: boolean;
	hasCommit: boolean;
	status?: "ok" | "error";
	reason?: string;
	needsGitInit?: boolean;
};
export type ImportFolderScan = {
	path: string;
	repos: ImportRepoScan[];
	setupWarning?: string;
};
export type AoBridge = {
	triage: {
		launch: () => Promise<TriageResult>;
	};
	dictation: {
		start: () => Promise<void>;
		stop: () => Promise<void>;
		cancel: () => Promise<void>;
		onEvent: (listener: (event: DictationEvent) => void) => () => void;
	};
	app: {
		getVersion: () => Promise<string>;
		chooseDirectory: (input?: string | {
			title?: string;
			defaultPath?: string;
		}) => Promise<string | null>;
		checkGitRepository: (remoteUrl: string) => Promise<boolean>;
		openExternal: (url: string) => Promise<void>;
		showPrivacyGuide: (request: PrivacyGuideRequest) => Promise<void>;
		updatePrivacyGuide: (target: PrivacyGuideTarget, granted: Record<PrivacyPane, boolean>) => Promise<boolean>;
		closePrivacyGuide: () => Promise<void>;
		getAppPrivacy: () => Promise<Record<PrivacyPane, boolean> | undefined>;
		requestAppPrivacy: () => Promise<Record<PrivacyPane, boolean> | undefined>;
		openChromeExtensions: () => Promise<void>;
		scanImportFolder: (input: {
			path: string;
			mode: ImportFolderMode;
		}) => Promise<ImportFolderScan>;
		checkAncestorRepo: (path: string) => Promise<string | undefined>;
		getRepositoryBranch: (path: string) => Promise<string | undefined>;
		getGitHubLogin: (repoPath?: string) => Promise<string>;
		listGitHubRepos: (query: string) => Promise<Array<{
			fullName: string;
			description: string;
			isPrivate: boolean;
			url: string;
			avatarUrl: string;
		}>>;
		getCachedGitHubOwners: () => Promise<Array<{
			login: string;
			avatarUrl: string;
		}>>;
		refreshGitHubOwners: () => Promise<Array<{
			login: string;
			avatarUrl: string;
		}>>;
		checkGitHubRepositoryAvailability: (input: {
			owner: string;
			name: string;
		}) => Promise<{
			available: boolean;
			message?: string;
		}>;
		getPathForFile: (file: File) => string;
		onOpenFolderPath: (listener: (path: string) => void) => () => void;
		onOpenSessionDeepLink: (listener: (rawUrl: string) => void) => () => void;
		onNewSessionShortcut: (listener: () => void) => () => void;
		onKeyboardShortcutsHelp: (listener: () => void) => () => void;
		onQuitConfirmRequest: (listener: (request: QuitConfirmRequest) => void) => () => void;
		resolveQuitConfirm: (confirmed: boolean) => void;
		onNewShellTerminalShortcut: (listener: () => void) => () => void;
		onCloseShellTerminalShortcut: (listener: () => void) => () => void;
		setCloseShellTerminalShortcutEnabled: (enabled: boolean) => void;
		setChatDraftRisk: (risks: readonly ChatDraftBoundaryKind[], copy?: ChatDraftDialogCopy) => void;
		onOpenSettingsShortcut: (listener: (section?: string) => void) => () => void;
		onPreviousSessionShortcut: (listener: () => void) => () => void;
		onNextSessionShortcut: (listener: () => void) => () => void;
		onPreviousTabShortcut: (listener: () => void) => () => void;
		onNextTabShortcut: (listener: () => void) => () => void;
		onShortcut: (listener: (event: AppShortcutEvent) => void) => () => void;
		reportSessionsShown: () => void;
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
		getZoomFactor: () => Promise<number>;
		onZoomFactor: (listener: (zoomFactor: number) => void) => () => void;
		isMaximized: () => Promise<boolean>;
		onMaximized: (listener: (maximized: boolean) => void) => () => void;
		isFullScreen: () => Promise<boolean>;
		onFullScreen: (listener: (fullScreen: boolean) => void) => () => void;
	};
	theme: {
		set: (preference: "light" | "dark" | "system") => Promise<void>;
		persistTerminal: (scheme: "light" | "dark") => Promise<void>;
		setWindowBackground: (color: string) => Promise<void>;
		setWindowTranslucent: (enabled: boolean) => Promise<void>;
	};
	menu: {
		action: (action: string) => Promise<void>;
		notifyShellFocus: () => void;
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
	agentLogin: {
		request: (input: AgentLoginRequest) => Promise<AgentLoginResponse | null>;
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
		devBounce: () => Promise<void>;
		onClick: (listener: (id: string) => void) => () => void;
		onPlaySound: (listener: () => void) => () => void;
		reportSoundFailure: () => void;
	};
	tray: {
		setAttentionState: (state: TrayAttentionState) => void;
		onOpenSession: (listener: (target: TrayOpenSessionTarget) => void) => () => void;
	};
	uiSettings: {
		get: () => Promise<UiSettings>;
		set: (settings: Partial<UiSettings>) => Promise<UiSettings>;
	};
	keybindings: {
		get: () => Promise<KeybindingOverrides>;
		set: (overrides: KeybindingOverrides) => Promise<KeybindingOverrides>;
		setRecording: (active: boolean) => Promise<void>;
	};
	remotes: {
		list: () => Promise<RemoteHostView[]>;
		add: (input: {
			label: string;
			url: string;
			password: string;
		}) => Promise<RemoteHealth>;
		update: (url: string, changes: {
			label?: string;
			url?: string;
			password?: string;
		}) => Promise<RemoteHealth>;
		remove: (url: string) => Promise<void>;
		connect: (url: string, hostId?: string) => Promise<ConnectedHostView>;
		disconnect: (url: string) => Promise<void>;
		computerName: () => Promise<string>;
		previewUrl: (hostId: string, sessionId: string, sourceUrl: string) => Promise<string>;
		resolvePreviewUrl: (hostId: string, sessionId: string, viewedUrl: string) => Promise<string>;
		agentBrowserUrl: (hostId: string, sessionId: string) => Promise<string>;
		externalUrl: (hostId: string, url: string) => Promise<string>;
	};
};
type TriageResult = {
	ok: true;
} | {
	ok: false;
	error: "report.terminalFailed" | "report.desktopRequired";
	command?: string;
};
