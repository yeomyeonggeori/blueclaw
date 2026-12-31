import type { PersonalAsk } from "./choice.ts";

export type CardField = { name: string; choices?: string[] };
export type CardPress = { values: Record<string, unknown>; fields: CardField[] };

const choosingComponentName = "ChoicePicker";
const inputComponentNames = new Set(["TextField", choosingComponentName, "DateTimeInput"]);

export function withWhatEachOptionSends(ask: PersonalAsk): PersonalAsk {
	const { card } = ask;
	if (!card) return ask;
	return { ...ask, options: ask.options.map((option) => ({ ...option, press: cardPressOf(card, option.key) })) };
}

function cardPressOf(card: unknown[], key: string): CardPress {
	const surface = card.map((message) => recordIn(message, "createSurface")).find((found) => found !== undefined);
	const components = (Array.isArray(surface?.components) ? surface.components : []).filter(isRecord);
	const pressed = components
		.map((component) => recordIn(recordIn(component, "action"), "event"))
		.find((event) => event?.name === key);
	const context = Object.entries(recordIn(pressed, "context") ?? {});
	return {
		values: Object.fromEntries(context.map(([name, value]) => [name, valueShown(value, surface?.dataModel)])),
		fields: context.flatMap(([name, value]) => fieldFilledIn(name, pathBoundBy(value), components)),
	};
}

function fieldFilledIn(name: string, path: string | undefined, components: Record<string, unknown>[]): CardField[] {
	const input = components.find((component) => isAnInput(component) && pathBoundBy(component.value) === path);
	if (path === undefined || !input) return [];
	return [input.component === choosingComponentName ? { name, choices: choicesOf(input) } : { name }];
}

function choicesOf(picker: Record<string, unknown>): string[] {
	const options = Array.isArray(picker.options) ? picker.options : [];
	return options.flatMap((option) => (isRecord(option) && typeof option.value === "string" ? [option.value] : []));
}

function isAnInput(component: Record<string, unknown>): boolean {
	return typeof component.component === "string" && inputComponentNames.has(component.component);
}

function valueShown(value: unknown, dataModel: unknown): unknown {
	const path = pathBoundBy(value);
	return path === undefined ? value : (valueAt(dataModel, path) ?? null);
}

function pathBoundBy(value: unknown): string | undefined {
	const path = isRecord(value) ? value["@path"] : undefined;
	return typeof path === "string" ? path : undefined;
}

function valueAt(dataModel: unknown, path: string): unknown {
	return path
		.split("/")
		.filter((segment) => segment !== "")
		.reduce<unknown>((value, segment) => (isRecord(value) ? value[segment] : undefined), dataModel);
}

function recordIn(value: unknown, field: string): Record<string, unknown> | undefined {
	const held = isRecord(value) ? value[field] : undefined;
	return isRecord(held) ? held : undefined;
}

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}
