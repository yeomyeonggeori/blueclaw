import { describe, expect, test } from "bun:test";
import { BuzzAdapter } from "../src/adapters/buzz/adapter.ts";
import { askOf, answerTags, answeredChoiceOf } from "../src/adapters/buzz/ask-tags.ts";
import type { ChatdConfiguration } from "../src/configuration.ts";
import { createOutboundHandler } from "../src/outbound.ts";
import { parsePersonRequest } from "../src/personal/parse.ts";

const PERSON = "c".repeat(64);
const CARD = [
	'root = Card(Column([title, note, actions]))',
	'title = Text("Taxi, 48,000 KRW")',
	'note = TextField("Note", $/note)',
	'actions = Row([approve, reject])',
	'approve = Button(Text("Approve"), variant="primary", action=Event("approve", {note: $/note}))',
	'reject = Button(Text("Reject"), action=Event("reject", {note: $/note}))',
].join("\n");

type Published = { kind: number; content: string; tags: string[][] };

function buzzAdapter(): { adapter: BuzzAdapter; published: Published[] } {
	const adapter = new BuzzAdapter({ relayURL: "ws://localhost:3000", privateKeyHex: "1".repeat(64), botDisplayName: "internkim" });
	const published: Published[] = [];
	const relay = {
		pubkeyHex: adapter.botPubkey,
		publish: async (kind: number, content: string, tags: string[][]) => {
			published.push({ kind, content, tags });
			return { id: "posted-1", kind, content, tags, pubkey: adapter.botPubkey, created_at: 0, sig: "" };
		},
		query: async () => [],
	};
	Object.assign(adapter, { relay });
	return { adapter, published };
}

const configuration: ChatdConfiguration = {
	botUserName: "internkim",
	blueclawBaseURL: "http://blueclaw.test",
	blueclawIngressURL: undefined,
	relayInboundURL: undefined,
	admindBaseURL: undefined,
	listenPort: 18090,
	listenHostname: "127.0.0.1",
	mattermost: undefined,
	buzz: undefined,
};

async function call(adapter: BuzzAdapter, capabilityName: string, body: unknown): Promise<unknown> {
	const response = await createOutboundHandler({ buzz: adapter }, configuration)(
		new Request(`https://chatd.internal/v1/platform/buzz/${capabilityName}`, {
			method: "POST",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify(body),
		}),
	);
	return response.json();
}

describe("a question asked with a card", () => {
	test("is compiled before it is held, so a refusal reaches the model that wrote it", async () => {
		const { adapter } = buzzAdapter();
		expect(await call(adapter, "card.compile", { card: CARD })).toEqual({
			actions: [
				{ key: "approve", label: "Approve" },
				{ key: "reject", label: "Reject" },
			],
		});
		expect(await call(adapter, "card.compile", { card: 'root = Text("nothing to press")' })).toMatchObject({
			refusal: expect.stringContaining("Button"),
		});
	});

	test("carries the compiled surface beside its options, and the messenger reads it back", async () => {
		const { adapter, published } = buzzAdapter();
		await call(adapter, "reply.send", {
			replyTargetID: adapter.encodeThreadId({ channelId: "8f14e45f-ea3c-4c2d-9d4b-1a2b3c4d5e6f" }),
			message: "Approve the taxi expense?",
			interaction: {
				interactionID: "hold-1",
				kind: "input",
				targetPlatformUserID: PERSON,
				options: [
					{ key: "approve", label: "Approve" },
					{ key: "reject", label: "Reject" },
				],
				card: CARD,
			},
		});
		const ask = askOf(published[0]?.tags ?? []);
		expect(ask?.options.map((option) => option.key)).toEqual(["approve", "reject"]);
		expect(ask?.card?.[0]).toMatchObject({ version: "1.0", createSurface: { surfaceId: "main" } });
	});

	test("is answered with the values the pressed button sends", () => {
		const request = parsePersonRequest({
			actor: { kind: "buzz-secret", secret: "d".repeat(64) },
			conversationID: "8f14e45f-ea3c-4c2d-9d4b-1a2b3c4d5e6f",
			body: "Approve",
			answer: { interactionID: "hold-1", key: "approve", values: { note: "client visit" } },
		});
		expect(answeredChoiceOf(answerTags(request.answer))).toEqual({ interactionID: "hold-1", key: "approve", values: { note: "client visit" } });
	});
});
