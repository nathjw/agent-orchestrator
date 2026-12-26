import type { ReactNode } from "react";

export interface UnpairedHostModel {
	title: string;
	description: string;
}

export function UnpairedHostView({ model, children }: {
	model: UnpairedHostModel;
	children: ReactNode;
}) {
	return (
		<>
			<h1 className="text-xl font-semibold">{model.title}</h1>
			<p className="text-sm text-muted-foreground">{model.description}</p>
			{children}
		</>
	);
}
