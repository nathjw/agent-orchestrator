import { distinctRouteLabels } from "../../frontend/src/renderer/lib/model-labels";
import { groupBy } from "../../frontend/src/renderer/lib/workflow-activity";

export function modelLabels(values: { value: string; name: string; groupName?: string; group?: string }[]) {
	const routes = distinctRouteLabels(values.map(v => ({ id: v.value, label: v.name })));
	const labels = values.map(v => ({ ...v, name: routes.get(v.value) || v.name || v.value }));
	for (const group of groupBy(labels, v => v.name).values()) {
		if (group.length < 2) continue;
		const source = (v: typeof group[number]) => v.groupName || v.group || v.value.slice(0, Math.max(0, v.value.lastIndexOf("/")));
		for (const [detail, matches] of groupBy(group, source)) {
			for (const v of matches) v.name += " (" + (detail && matches.length === 1 ? detail : v.value) + ")";
		}
	}
	return labels;
}
