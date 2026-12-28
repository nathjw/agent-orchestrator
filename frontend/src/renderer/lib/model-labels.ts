import { groupBy } from "./workflow-activity";

const UPPERCASE_WORDS = new Set(["gpt", "glm", "ai", "api"]);
const GROUP_NAMES: Record<string, string> = { litellm: "LiteLLM", openai: "OpenAI", xai: "xAI", deepseek: "DeepSeek", "z.ai": "Z.ai", opencode: "OpenCode", zai: "Z.ai" };

/** A readable name for a model listed only by id ("gpt-5.3-codex-spark" is "GPT-5.3 Codex Spark"); written-out labels are kept. */
export function readableModelLabel(label: string): string {
	// A routed id ("openrouter/anthropic/claude-haiku-4.5") is named by its last part.
	label = label.slice(label.lastIndexOf("/") + 1);
	if (!label || /[A-Z\s]/.test(label)) return label;
	const words: string[] = [];
	for (const part of label.split("-")) {
		const previous = words[words.length - 1];
		if (/^\d/.test(part) && previous && UPPERCASE_WORDS.has(previous.toLowerCase())) {
			words[words.length - 1] = `${previous}-${part}`;
		} else if (part === "deepseek") {
			words.push("DeepSeek");
		} else {
			words.push(UPPERCASE_WORDS.has(part) ? part.toUpperCase() : part.charAt(0).toUpperCase() + part.slice(1));
		}
	}
	return words.join(" ");
}

type ModelRoute = { provider: string; model: string };

/** DeepSeek stores a route as JSON. Keep the original value for selection and persistence. */
export function modelRoute(id: string): ModelRoute | undefined {
	if (!id.trimStart().startsWith("[")) return undefined;
	try {
		const pair: unknown = JSON.parse(id);
		if (Array.isArray(pair) && pair.length === 2 && pair.every(part => typeof part === "string" && part.trim())) {
			return { provider: pair[0].trim(), model: pair[1].trim() };
		}
	} catch {
		// An opaque custom ID may also begin with a bracket.
	}
	return undefined;
}

function routeSource(route: ModelRoute): string {
	const provider = readableProviderName(route.provider) || route.provider;
	const slash = route.model.lastIndexOf("/");
	return slash > 0 ? `${provider} · ${route.model.slice(0, slash)}` : provider;
}

/** Use when there is no catalog label. Plain IDs and authored names retain their spelling. */
export function modelIdLabel(id: string): string {
	const route = modelRoute(id);
	if (!route) return id;
	return `${readableModelLabel(route.model) || route.model} (${routeSource(route)})`;
}

/** Only encoded routes are included. Qualify authored names when the picker would show identical rows. */
export function distinctRouteLabels(models: { id: string; label: string }[]): Map<string, string> {
	const labels = new Map<string, string>();
	for (const [label, matches] of groupBy(models, model => modelIdLabel(model.label || model.id))) {
		const routes = matches.flatMap(({ id }) => {
			const route = modelRoute(id);
			return route ? [{ id, route }] : [];
		});
		if (!routes.length) continue;
		if (matches.length === 1) {
			labels.set(matches[0].id, label);
			continue;
		}
		for (const [source, group] of groupBy(routes, model => routeSource(model.route))) {
			for (const { id, route } of group) {
				// If even the namespace matches, show the complete model path.
				const detail = group.length === 1 ? source : `${route.provider} · ${route.model}`;
				labels.set(id, `${label} (${detail})`);
			}
		}
	}
	return labels;
}

/** A running agent's "<provider>/<model>" choice named as its catalog shows it, under its provider. */
export function providerQualifiedChoice<T extends { value: string; name: string; group?: string; groupName?: string }>(choice: T, harness: string): T {
	const slash = choice.value.indexOf("/");
	if (slash <= 0 || choice.group || choice.groupName || modelRoute(choice.value)) return choice;
	const provider = choice.value.slice(0, slash);
	const namedByProvider = choice.name.toLowerCase().startsWith(`${provider.toLowerCase()}/`);
	const isOpenCode = harness === "opencode-v2";
	if (!namedByProvider && !isOpenCode) return choice;
	return {
		...choice,
		name: namedByProvider ? readableModelLabel(choice.name.slice(slash + 1)) : choice.name,
		// OpenCode's provider IDs are distinct routes, even its own opencode and
		// opencode-go. Suppressing either group lets same-name choices collapse.
		group: isOpenCode ? provider : modelGroupLabel(provider, harness),
		...(isOpenCode ? { groupName: readableProviderName(provider) } : {}),
	};
}

/**
 * The heading for models listed under a provider id: "openai-codex" becomes "OpenAI Codex".
 */
export function modelGroupLabel(group: string | undefined, harness: string): string | undefined {
	const raw = (group ?? "").trim();
	if (!raw) return undefined;
	const id = raw.slice(raw.lastIndexOf(":") + 1).toLowerCase();
	if (!id || id.startsWith("[")) return undefined;
	const own = harness.toLowerCase().replace(/[^a-z0-9]/g, "");
	if (own && id.replace(/[^a-z0-9]/g, "").includes(own)) return undefined;
	return readableProviderName(raw);
}

// Provider display names are independent of whether a harness hides its own group.
function readableProviderName(raw: string): string {
	// Vendor names from a variant catalog are already written out.
	if (/[A-Z]/.test(raw)) return raw;
	const id = raw.slice(raw.lastIndexOf(":") + 1).toLowerCase();
	return id.split(/[-_\s]+/).map((word) => Object.hasOwn(GROUP_NAMES, word) ? GROUP_NAMES[word] : word.charAt(0).toUpperCase() + word.slice(1)).join(" ");
}
