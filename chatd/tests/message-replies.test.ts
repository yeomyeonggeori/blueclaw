import { describe, expect, test } from "bun:test";
import type { BuzzEvent } from "../src/adapters/buzz/types.ts";
import type { ChatdConfiguration } from "../src/configuration.ts";
import { BuzzAdapter } from "../src/adapters/buzz/adapter.ts";
import { pubkeyFromSecret } from "../src/adapters/buzz/user-session.ts";
import { createOutboundHandler } from "../src/outbound.ts";

const CHANNEL = "6955ae67-a6d5-47c7-83b6-aea4902c20f0";
const BOT_SECRET = "1".repeat(64);
const BOT = pubkeyFromSecret(BOT_SECRET);
const PERSON = "e".repeat(64);
const ROOT = "a".repeat(64);
const OTHER_ROOT = "b".repeat(64);
const ANSWER = "c".repeat(64);
const APPROVAL = "d".repeat(64);
const STREAM_MESSAGE = 9;
const DELETION = 9005;

type Filter = { ids?: string[]; kinds?: number[]; "#e"?: string[] };

const configuration: ChatdConfiguration = {
	botUserName: "internkim",
	blueclawBaseURL: "http://127.0.0.1:8080",
	blueclawIngressURL: undefined,
	relayInboundURL: undefined,
	admindBaseURL: undefined,
	listenPort: 18090,
	listenHostname: "127.0.0.1",
	mattermost: undefined,
	buzz: {
		relayURL: "ws://localhost:3000",
		privateKeyHex: BOT_SECRET,
		accountLinksPath: undefined,
		authTagJSON: undefined,
		fileJournalSocketPath: undefined,
	},
};

function event(id: string, pubkey: string, rootID?: string, kind = STREAM_MESSAGE): BuzzEvent {
	const threadTags = rootID ? [["e", rootID, "", "root"]] : [];
	return { id, pubkey, created_at: 100, kind, tags: [["h", CHANNEL], ...threadTags], content: "글", sig: "" };
}

function isAnswerTo(filter: Filter, held: BuzzEvent): boolean {
	if (filter.ids && !filter.ids.includes(held.id)) return false;
	if (filter.kinds && !filter.kinds.includes(held.kind)) return false;
	const named = filter["#e"];
	return !named || held.tags.some((tag) => tag[0] === "e" && named.includes(tag[1] ?? ""));
}

async function repliesOf(messageIDs: string[], events: BuzzEvent[], complete = true) {
	const adapter = new BuzzAdapter({ relayURL: "ws://localhost:3000", privateKeyHex: BOT_SECRET, botDisplayName: "internkim" });
	const shown = (filter: Filter) => events.filter((held) => isAnswerTo(filter, held));
	(adapter as unknown as { relay: unknown }).relay = {
		pubkeyHex: BOT,
		query: async (filter: Filter) => shown(filter),
		queryComplete: async (filter: Filter) => ({ events: shown(filter), complete }),
	};
	const response = await createOutboundHandler({ buzz: adapter }, configuration)(
		new Request("http://chatd/v1/platform/buzz/message.replies", {
			method: "POST",
			body: JSON.stringify({ replyTargetID: `buzz:${CHANNEL}`, messageIDs }),
		}),
	);
	expect(response.status).toBe(200);
	return (await response.json()) as { replies: { messageID: string }[]; isWhole: boolean };
}

describe("message.replies", () => {
	test("names every reply that goes when the messages asked about are deleted, and who wrote it", async () => {
		const events = [event(ROOT, PERSON), event(ANSWER, BOT, ROOT), event(APPROVAL, PERSON, ROOT), event(OTHER_ROOT, PERSON)];

		expect(await repliesOf([ROOT, OTHER_ROOT], events)).toEqual({
			replies: [
				{ messageID: ANSWER, rootMessageID: ROOT, authorPubkeyHex: BOT, authoredByAssistant: true },
				{ messageID: APPROVAL, rootMessageID: ROOT, authorPubkeyHex: PERSON, authoredByAssistant: false },
			],
			isWhole: true,
		} as never);
	});

	test("names none for a message that only answers in a thread", async () => {
		const events = [event(ROOT, PERSON), event(ANSWER, BOT, ROOT), event(APPROVAL, PERSON, ROOT)];

		expect((await repliesOf([ANSWER], events)).replies).toEqual([]);
	});

	test("leaves out a reply that was already taken back", async () => {
		const events = [event(ROOT, PERSON), event(ANSWER, BOT, ROOT), event("f".repeat(64), BOT, ANSWER, DELETION)];

		expect((await repliesOf([ROOT], events)).replies).toEqual([]);
	});

	test("says so when the relay did not show the whole thread", async () => {
		expect((await repliesOf([ROOT], [event(ROOT, PERSON)], false)).isWhole).toBe(false);
	});
});
