import { LatticeLoader } from "../../frontend/src/renderer/components/chat/LatticeLoader";
import "../../frontend/src/renderer/components/chat/lattice.css";

// Keep the original dots at native size inside each status icon's existing slot.
export function BusyIcon({ className = "", "aria-label": label }: { className?: string; "aria-label"?: string }) {
	return <span className={"busy-icon " + className} aria-hidden={!label} role={label ? "img" : undefined} aria-label={label}>
		<LatticeLoader />
	</span>;
}
