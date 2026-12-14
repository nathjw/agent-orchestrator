export type ClientUpdate =
	| { phase: "idle" }
	| { phase: "available"; tag: string }
	| { phase: "failed"; tag?: string; reason: "install" | "launch" | "check" | "drafts" | "login" }
	| { phase: "saving" | "downloading" | "verifying" | "restarting"; tag: string; percent?: number };

// Discovery is independent of the confirmation and restart dialog. Only
// sanitized categories cross IPC, never diagnostics from GitHub or gh.
export type ClientCheck = {
	installedTag: string;
	offeredTag?: string;
	mode: "managed" | "unmanaged" | "invalid";
	checking?: boolean;
	checkedAt?: number;
	nextCheckAt?: number;
	error?: "login" | "offline" | "github" | "check";
};

export type ClientUpdateBridge = {
	status(): Promise<ClientCheck>;
	onStatus(listener: (status: ClientCheck) => void): () => void;
	checkNow(): Promise<void>;
	restoreDrafts(): Promise<string | undefined>;
	ready(): Promise<ClientUpdate>;
	onChange(listener: (state: ClientUpdate) => void): () => void;
	later(): Promise<void>;
	apply(offeredTag?: string, drafts?: string): Promise<void>;
};
