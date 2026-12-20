import { useState } from "react";

const labels = [
	"Generating branch name",
	"Naming branch",
	"Preparing branch",
	"Initializing branch",
	"Resolving branch name",
] as const;

export function BranchNamingLabel() {
	const [label] = useState(() => labels[Math.floor(Math.random() * labels.length)]);
	return <span className="chat-working-shimmer min-w-0 truncate" role="status">{label}</span>;
}
