const paths = {
	back: "M20 12H4m7-7-7 7 7 7",
	expand: "M15 3h6v6m0-6-7 7M9 21H3v-6m0 6 7-7",
	fit: "M8 3H5q-2 0-2 2v3m13-5h3q2 0 2 2v3m0 8v3q0 2-2 2h-3m-8 0H5q-2 0-2-2v-3",
	info: "M22 12A10 10 0 1 1 2 12a10 10 0 1 1 20 0M12 11v5m0-9v.2",
	history: "M3 4v5h5m-5 0a9 9 0 1 1 0 6m9-8v5l3 2",
	server: "M3 4h18v6H3zM3 14h18v6H3zM7 7h1M7 17h1",
	shield: "M12 2 3 6v6c0 5 5 8 9 10 4-2 9-5 9-10V6zM8 12l3 3 5-6",
	usage: "M4 20V11m8 9V4m8 16v-6",
	folder: "M3 5h7l2 3h9v11H3z",
	display: "M2 12q10-16 20 0-10 16-20 0M15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0",
	settings: "M3 7h4m4 0h10M3 17h10m4 0h4M11 7a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 17a2 2 0 1 1-4 0 2 2 0 1 1 4 0",
};

export function WorkspaceIcon({ name }: { name: keyof typeof paths }) {
	return <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"
		strokeLinecap="round" strokeLinejoin="round"><path d={paths[name]} /></svg>;
}
