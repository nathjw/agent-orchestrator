import aoMascot from "../../../assets/icon.png";

export function AOMascot({ className }: { className: string }) {
	return <img className={`inline-block object-contain ${className}`} src={aoMascot} alt="" aria-hidden="true" draggable={false} />;
}
