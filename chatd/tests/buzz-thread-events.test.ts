import { expect, test } from "bun:test";
import { matchFilter, type Filter } from "nostr-tools/filter";
import { BuzzAdapter } from "../src/adapters/buzz/adapter.ts";
import { threadEventsOf } from "../src/adapters/buzz/thread-events.ts";
import type { BuzzEvent } from "../src/adapters/buzz/types.ts";

const channelID = "6955ae67-a6d5-47c7-83b6-aea4902c20f0";
const briefingID = "a".repeat(64);
const replyID = "b".repeat(64);

function messageEvent(id: string, content: string, sentAt: number, rootID?: string): BuzzEvent {
	const thread = rootID ? [["e", rootID, "", "root"], ["e", rootID, "", "reply"]] : [];
	return { id, pubkey: "c".repeat(64), created_at: sentAt, kind: 9, tags: [["h", channelID], ...thread], content, sig: "" };
}

const laterMessages = Array.from({ length: 200 }, (_, index) =>
	messageEvent((index + 1).toString(16).padStart(64, "0"), "다른 세션", 1_790_001_000 + index),
);
const held = [messageEvent(briefingID, "오늘의 브리핑", 1_790_000_000), messageEvent(replyID, "2번 미뤄줘", 1_790_000_060, briefingID), ...laterMessages];

const relay = {
	query: async (filter: object) => {
		const wanted = filter as Filter;
		return held
			.filter((event) => matchFilter(wanted, event))
			.sort((first, second) => second.created_at - first.created_at)
			.slice(0, wanted.limit);
	},
};

test("a thread is read whole however much was said elsewhere since", async () => {
	const { events, hasMoreBefore } = await threadEventsOf(relay, channelID, briefingID, 200);

	expect(events.map((event) => event.id)).toEqual([briefingID, replyID]);
	expect(hasMoreBefore).toBe(false);
});

test("the agent answering an old briefing reads the briefing", async () => {
	const adapter = new BuzzAdapter({ relayURL: "ws://localhost:3000", privateKeyHex: "1".repeat(64), botDisplayName: "internkim" });
	Object.assign(adapter, { relay, fetchProfile: async () => null });

	const { messages } = await adapter.fetchMessages(adapter.encodeThreadId({ channelId: channelID, rootEventId: briefingID }), { limit: 21 });

	expect(messages.map((message) => message.text)).toEqual(["오늘의 브리핑", "2번 미뤄줘"]);
});
