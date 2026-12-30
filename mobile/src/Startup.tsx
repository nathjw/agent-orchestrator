import { ConnectionSpinner } from "./Header";
import logo from "../../frontend/assets/ao-logo.svg";
import { useWindow } from "./window";

export function Startup({ stage }: { stage: string }) {
	const size = useWindow();
	return <main className="startup startup-progress" style={size.safe}>
		<div role="status">
			<img alt="" decoding="sync" src={logo} width="76" height="76" />
			<ConnectionSpinner />
			<span className="sr-only">{stage}</span>
		</div>
	</main>;
}
