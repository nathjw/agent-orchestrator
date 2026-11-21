import type { BrowserViewModel } from "../../renderer/hooks/useBrowserView";
export type {
	BrowserNavState,
	BrowserViewModel,
	ClosedBrowserTab,
	ObservedBrowserAgentActivity,
} from "../../renderer/hooks/useBrowserView";

const idle = async () => undefined;
const model: BrowserViewModel = {
	viewId: "",
	navState: { viewId: "", url: "", title: "", canGoBack: false, canGoForward: false, isLoading: false },
	slotRef: () => undefined,
	navigate: idle,
	goBack: idle,
	goForward: idle,
	reload: idle,
	stop: idle,
	findState: { viewId: "", tabId: "", query: "", activeMatchOrdinal: 0, matches: 0, finalUpdate: true },
	findOpenRequest: 0,
	findInPage: idle,
	stopFindInPage: idle,
	tabs: [],
	activeTabId: "",
	tabNotice: "",
	selectTab: idle,
	closeTab: idle,
	openTab: idle,
	openLink: idle,
	reorderTabs: () => undefined,
	closedTabs: [],
	reopenClosedTab: idle,
	devtoolsState: { viewId: "", open: false, activeTabId: "", placement: "undocked" },
	profileState: { viewId: "", profileId: null, temporary: true },
	openDevTools: idle,
	closeDevTools: idle,
	setDevToolsPlacement: idle,
	agentBrowserActive: false,
	agentBrowserActivity: null,
	destroy: () => undefined,
	annotationMode: false,
	setAnnotationMode: idle,
};
export const useBrowserView = (..._args: unknown[]) => model;
