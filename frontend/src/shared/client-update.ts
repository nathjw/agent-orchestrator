export type ClientUpdate =
	| { phase: "idle" }
	| { phase: "available"; tag: string }
	| { phase: "failed"; tag?: string; reason: "install" | "launch" | "check" | "drafts" | "login" }
	| { phase: "saving" | "downloading" | "verifying" | "restarting"; tag: string; percent?: number };

export type ClientUpdateBridge = {
	restoreDrafts(): Promise<string | undefined>;
	ready(): Promise<ClientUpdate>;
	onChange(listener: (state: ClientUpdate) => void): () => void;
	later(): Promise<void>;
	apply(offeredTag?: string, drafts?: string): Promise<void>;
};
