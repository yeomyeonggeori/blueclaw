import {
	A2uiError,
	A2uiGenerator,
	type A2uiRequestProcessor,
	CatalogConfig,
	ComponentPruningTransformer,
	ExpressFormatFactory,
	FunctionPruningTransformer,
	type AgentToRendererMessage,
} from "@a2ui/agent";
import { basicCatalog } from "@a2ui/web_core/catalogs/basic/v1";

export const CARD_COMPONENTS = [
	"Card",
	"Column",
	"Row",
	"Text",
	"Button",
	"TextField",
	"ChoicePicker",
	"DateTimeInput",
	"Divider",
];

const CARD_LIMIT_BYTES = 16_000;

export type CardAction = { key: string; label: string };

export type CompiledCard = { messages: AgentToRendererMessage[]; actions: CardAction[] };

export class CardRefused extends Error {
	readonly reason = "card_refused";
}

type CardComponent = { id: string; component: string; [property: string]: unknown };

const CARD_INSTRUCTIONS = [
	"A card is one surface shown inside a chat message, under the message's own text.",
	"Write the message text so it still makes sense without the card: notifications and other apps show only the text.",
	"Every Button needs an Event action. Its name is the answer you get back when the person presses it, and its context carries the values of the inputs it should send, bound with $ paths.",
	"Text variant 'caption' is for secondary lines. Put the buttons last, in a Row.",
].join("\n");

const EXAMPLE_CARD = [
	'root = Card(Column([title, detail, note, actions]))',
	'title = Text("Taxi, 48,000 KRW")',
	'detail = Text("Submitted by 박예시 for the client visit on 12 March", variant="caption")',
	'note = TextField("Note", $/note)',
	'actions = Row([approve, reject])',
	'approve = Button(Text("Approve"), variant="primary", action=Event("approve_expense", {note: $/note}))',
	'reject = Button(Text("Reject"), action=Event("reject_expense", {note: $/note}))',
].join("\n");

const cardCatalog = basicCatalog.copyWith({ instructions: CARD_INSTRUCTIONS });

const cardProcessor = processorWithExamples({ [cardCatalog.id]: messagesOf(processorWithExamples(undefined), EXAMPLE_CARD) });

function processorWithExamples(examples: Record<string, AgentToRendererMessage[]> | undefined): A2uiRequestProcessor {
	const pruned = new CatalogConfig(cardCatalog, [new ComponentPruningTransformer(CARD_COMPONENTS), new FunctionPruningTransformer([])]);
	return new A2uiGenerator([pruned], examples, new ExpressFormatFactory()).createProcessor({
		"1.0": { supportedCatalogIds: [cardCatalog.id] },
	});
}

function messagesOf(processor: A2uiRequestProcessor, card: string): AgentToRendererMessage[] {
	return processor.parseResponse(blockOf(card)).flatMap((part) => (part.type === "a2ui" ? part.a2ui : []));
}

export function cardContract(): string {
	return cardProcessor.promptSnippet;
}

export function compileCard(card: string): CompiledCard {
	const messages = parsedMessages(card);
	if (JSON.stringify(messages).length > CARD_LIMIT_BYTES) {
		throw new CardRefused(`the card compiles to more than ${CARD_LIMIT_BYTES} bytes; show less in it`);
	}
	const actions = actionsOf(componentsOf(messages));
	if (actions.length === 0) {
		throw new CardRefused("a card asks the person something, so it needs at least one Button whose action is an Event");
	}
	return { messages, actions };
}

function parsedMessages(card: string): AgentToRendererMessage[] {
	try {
		return messagesOf(cardProcessor, card);
	} catch (error) {
		if (error instanceof A2uiError) throw new CardRefused(error.message);
		throw error;
	}
}

function blockOf(card: string): string {
	const written = card.trim();
	if (written.startsWith("<a2ui>")) return written;
	return `<a2ui>\n${written}\n</a2ui>`;
}

function componentsOf(messages: AgentToRendererMessage[]): CardComponent[] {
	return messages.flatMap((message) => {
		if ("createSurface" in message) return (message.createSurface.components ?? []) as CardComponent[];
		if ("updateComponents" in message) return message.updateComponents.components as CardComponent[];
		return [];
	});
}

function actionsOf(components: CardComponent[]): CardAction[] {
	const actions: CardAction[] = [];
	for (const component of components) {
		const key = eventNameOf(component);
		if (!key) continue;
		if (actions.some((action) => action.key === key)) throw new CardRefused(`more than one Button sends the event "${key}", so the answer could not say which was pressed; give each Button its own event name`);
		actions.push({ key, label: buttonLabelOf(component, components) ?? key });
	}
	return actions;
}

function eventNameOf(component: CardComponent): string | undefined {
	if (component.component !== "Button") return undefined;
	const action = component.action as { event?: { name?: unknown } } | undefined;
	const name = action?.event?.name;
	return typeof name === "string" && name.trim() !== "" ? name : undefined;
}

function buttonLabelOf(button: CardComponent, components: CardComponent[]): string | undefined {
	const child = components.find((component) => component.id === button.child);
	if (child?.component !== "Text") return undefined;
	return typeof child.text === "string" && child.text.trim() !== "" ? child.text.trim() : undefined;
}
