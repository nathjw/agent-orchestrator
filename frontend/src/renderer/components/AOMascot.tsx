import aoLogo from "../../../assets/ao-logo.svg";

export function AOMascot({ className }: { className: string }) {
	return <img className={`inline-block object-contain ${className}`} src={aoLogo} alt="" aria-hidden="true" draggable={false} />;
}
