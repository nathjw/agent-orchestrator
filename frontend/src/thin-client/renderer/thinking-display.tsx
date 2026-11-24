import { create } from "zustand";
import { useChatRenderSource } from "../../renderer/components/chat/chat-image-source";

// Reader preference only: no persistence, inference setting or daemon request.
export const useThinkingDisplay = create<{
	collapsed: Record<string, boolean>;
	setKeepCollapsed: (scope: string, value: boolean) => void;
}>((set) => ({
	collapsed: {},
	setKeepCollapsed: (scope, value) => set((state) => ({ collapsed: { ...state.collapsed, [scope]: value } })),
}));

export function useKeepThinkingCollapsed() {
	const source = useChatRenderSource();
	const scope = JSON.stringify([source?.baseUrl ?? "", source?.sessionId ?? "new"]);
	const keepCollapsed = useThinkingDisplay((state) => Boolean(state.collapsed[scope]));
	const update = useThinkingDisplay((state) => state.setKeepCollapsed);
	return [keepCollapsed, (value: boolean) => update(scope, value)] as const;
}

export function ThinkingDisplayToggle() {
	const [keepCollapsed, setKeepCollapsed] = useKeepThinkingCollapsed();
	return (
		<label
			className="mx-2 inline-flex cursor-pointer items-center gap-1.5 whitespace-nowrap text-caption text-muted-foreground"
			title="Keep streamed thinking collapsed in this chat. You can still expand any thought yourself. This does not change model effort."
		>
			<input
				type="checkbox"
				checked={keepCollapsed}
				onChange={(event) => setKeepCollapsed(event.target.checked)}
				className="size-3 accent-primary"
			/>
			Keep thinking collapsed
		</label>
	);
}
