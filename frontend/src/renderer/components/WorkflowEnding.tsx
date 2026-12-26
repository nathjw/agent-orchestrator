// Workflow prose is literal, including markup and anything resembling a link.
function Explanation({ text }: { text: string }) {
	if (text.length <= 240 && text.split("\n").length <= 4) return <p>{text}</p>;
	const sentence = text.trimStart().split(/(?<=[.!?])\s|\n/u, 1)[0];
	const first = sentence.length <= 240 ? sentence : Array.from(sentence).slice(0, 200).join("") + "…";
	return <details className="group/ending">
		<summary className="cursor-pointer"><span className="group-open/ending:hidden">{first} </span>
			<span className="text-muted-foreground group-open/ending:hidden">Show more</span>
			<span className="hidden text-muted-foreground group-open/ending:inline">Show less</span>
		</summary>
		<p>{text}</p>
	</details>;
}

export function WorkflowEnding({ reason, guidance }: { reason?: string; guidance?: string }) {
	return <div className="space-y-1 whitespace-pre-wrap [overflow-wrap:anywhere]">
		<Explanation text={reason || "The reason is unavailable."} />
		{guidance && <div><strong className="text-xs text-muted-foreground">Suggested next step</strong>
			<Explanation text={guidance} />
		</div>}
	</div>;
}
