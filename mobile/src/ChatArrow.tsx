export function ChatArrow({ down = false }: { down?: boolean }) {
	return <svg aria-hidden="true" viewBox="0 0 20 20" fill="none" stroke="currentColor"
		strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
		<path d={down ? "M10 2v16m-7-7 7 7 7-7" : "M10 18V2m-7 7 7-7 7 7"} />
	</svg>;
}
