import { LoaderCircle } from "lucide-react";
import logo from "../../frontend/assets/ao-logo.svg";
import { useWindow } from "./window";

export function Startup({ stage }: { stage: string }) {
	const size = useWindow();
	return <main className="startup startup-progress" style={size.safe}>
		<div role="status">
			<img alt="" src={logo} width="76" height="76" />
			<LoaderCircle className="connection-spinner" aria-hidden />
			<span className="sr-only">{stage}</span>
		</div>
	</main>;
}
