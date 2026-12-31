import { afterAll, beforeAll, beforeEach, describe, expect, test } from "bun:test";
import type { Server } from "bun";
import { generateSecretKey, getPublicKey, verifyEvent } from "nostr-tools/pure";
import { bytesToHex } from "nostr-tools/utils";
import { createHash } from "node:crypto";
import {
	listActivityAsUser,
	listUnreadMentionsAsUser,
	markConversationsReadAsUser,
	markReadThroughAsUser,
} from "../src/adapters/buzz/personal-read.ts";
import { RelayRequestRefused } from "../src/adapters/buzz/relay-request.ts";

type Asked = { method: string; url: string; body: string; authorization: { id: string; pubkey: string; tags: string[][]; valid: boolean } };

const reader = generateSecretKey();
const readerSecretHex = bytesToHex(reader);
const readerPubkey = getPublicKey(reader);
const channelID = "11111111-1111-4111-8111-111111111111";
const rootID = "a".repeat(64);
const replyID = "b".repeat(64);

let server: Server<unknown>;
let relayURL = "";
let asked: Asked[] = [];
let answerOf: (request: Asked) => Response = () => Response.json({});

function decodedAuthorization(header: string | null): Asked["authorization"] {
	const event = JSON.parse(Buffer.from((header ?? "").replace(/^Nostr /, ""), "base64").toString("utf8"));
	return { id: event.id, pubkey: event.pubkey, tags: event.tags, valid: verifyEvent(event) && event.kind === 27235 };
}

function tagValue(tags: string[][], name: string): string | undefined {
	return tags.find((tag) => tag[0] === name)?.[1];
}

function page(rows: object[], next: string | null = null): Response {
	return Response.json({ rows, removed: [], totals: null, next, marker: null, reset: false });
}

function channelRow(id: string, isUnread: boolean, latestMessageID?: string) {
	return { kind: "channel", id, channel_id: id, at: 1_763_270_000, unread: isUnread, unread_messages: { ids: isUnread && latestMessageID ? [latestMessageID] : [], has_more: false }, state: "default", preview: previewOf(latestMessageID) };
}

function threadRow(id: string, root: string, isUnread: boolean, latestReplyID: string) {
	return { ...channelRow(id, isUnread, latestReplyID), kind: "thread", id: root, root_id: root };
}

function mentionRow(id: string, messageID: string, root?: string) {
	return { ...channelRow(id, true, messageID), kind: "mention", id: messageID, unread_messages: undefined, ...(root && { root_id: root }) };
}

function previewOf(messageID: string | undefined) {
	return messageID ? { id: messageID, pubkey: readerPubkey, created_at: 1_763_269_000, text: "hello" } : null;
}

beforeAll(() => {
	server = Bun.serve({
		port: 0,
		async fetch(request) {
			const body = await request.text();
			const entry = { method: request.method, url: request.url, body, authorization: decodedAuthorization(request.headers.get("authorization")) };
			asked.push(entry);
			return answerOf(entry);
		},
	});
	relayURL = `ws://127.0.0.1:${server.port}`;
});

afterAll(() => server.stop(true));

beforeEach(() => {
	asked = [];
});

describe("the relay's read state, asked as the reader", () => {
	test("every request is signed by the reader for its exact address and method, never twice the same", async () => {
		answerOf = () => page([]);
		await listActivityAsUser(relayURL, readerSecretHex);
		await listActivityAsUser(relayURL, readerSecretHex);

		const [first, second] = asked;
		expect(first?.authorization.valid).toBe(true);
		expect(first?.authorization.pubkey).toBe(readerPubkey);
		expect(tagValue(first?.authorization.tags ?? [], "u")).toBe(first?.url);
		expect(tagValue(first?.authorization.tags ?? [], "method")).toBe("GET");
		expect(first?.authorization.id).not.toBe(second?.authorization.id);
	});

	test("a write is signed over the exact body it carries", async () => {
		answerOf = () => Response.json({ outcomes: [{ status: "applied" }], rows: [] });
		await markReadThroughAsUser(relayURL, readerSecretHex, { channelID, threadRootID: rootID }, replyID);

		const [write] = asked;
		expect(JSON.parse(write?.body ?? "")).toEqual({
			intents: [{ type: "mark_through", target: { channel_id: channelID, root_id: rootID }, message_id: replyID }],
		});
		expect(tagValue(write?.authorization.tags ?? [], "payload")).toBe(createHash("sha256").update(write?.body ?? "").digest("hex"));
	});

	test("the list is read page after page, each conversation and thread with its latest message", async () => {
		const emptyChannelID = "22222222-2222-4222-8222-222222222222";
		answerOf = (request) =>
			new URL(request.url).searchParams.get("before") === "older"
				? page([channelRow(emptyChannelID, false)])
				: page([channelRow(channelID, true, rootID), threadRow(channelID, rootID, false, replyID)], "older");

		expect(await listActivityAsUser(relayURL, readerSecretHex)).toEqual([
			{ channelID, threadRootID: undefined, isUnread: true, unreadMessages: { ids: [rootID], hasMore: false }, latestMessage: { id: rootID, arrivedAt: 1_763_270_000 } },
			{ channelID, threadRootID: rootID, isUnread: false, unreadMessages: { ids: [], hasMore: false }, latestMessage: { id: replyID, arrivedAt: 1_763_270_000 } },
			{ channelID: emptyChannelID, threadRootID: undefined, isUnread: false, unreadMessages: { ids: [], hasMore: false }, latestMessage: undefined },
		]);
	});

	test("unread mentions are asked for on every page, even after an empty one", async () => {
		answerOf = (request) => (new URL(request.url).searchParams.get("before") ? page([mentionRow(channelID, replyID)]) : page([], "older"));

		const mentions = await listUnreadMentionsAsUser(relayURL, readerSecretHex);

		expect(mentions.map((mention) => mention.unreadMessages)).toEqual([{ ids: [replyID], hasMore: false }]);
		expect(asked.map((request) => new URL(request.url).searchParams.get("unread"))).toEqual(["true", "true"]);
	});

	test("a list that does not name its unread messages is a broken contract", async () => {
		answerOf = () => page([{ ...channelRow(channelID, true, replyID), unread_messages: undefined }]);

		const refusal = await listActivityAsUser(relayURL, readerSecretHex).catch((error: unknown) => error);

		expect(refusal instanceof RelayRequestRefused && refusal.isUnavailable).toBe(false);
		expect(refusal).toBeInstanceOf(RelayRequestRefused);
	});

	test("a mark the relay could not settle is a failure, a mark at a message that is gone is not", async () => {
		answerOf = () => Response.json({ outcomes: [{ status: "blocked" }] });
		await markReadThroughAsUser(relayURL, readerSecretHex, { channelID }, replyID);

		answerOf = () => Response.json({ outcomes: [{ status: "unknown", retryable: true }] });
		await expect(markReadThroughAsUser(relayURL, readerSecretHex, { channelID }, replyID)).rejects.toBeInstanceOf(RelayRequestRefused);
	});

	test("only a busy relay is unavailable, and a route it does not serve is a broken contract", async () => {
		const isUnavailableAt = async (status: number) => {
			answerOf = () => Response.json({ error: { code: "refused" } }, { status });
			const refusal = await listActivityAsUser(relayURL, readerSecretHex).catch((error: unknown) => error);
			return refusal instanceof RelayRequestRefused && refusal.isUnavailable;
		};

		expect([await isUnavailableAt(429), await isUnavailableAt(503), await isUnavailableAt(404)]).toEqual([true, true, false]);
	});
});

describe("marking every conversation read", () => {
	function answerReads(activity: object[], mentions: object[] = []): void {
		answerOf = (request) => {
			if (request.method === "POST") return Response.json({ outcomes: JSON.parse(request.body).intents.map(() => ({ status: "applied" })) });
			return page(new URL(request.url).pathname.endsWith("/mentions") ? mentions : activity);
		};
	}

	function writesOf(requests: Asked[]): unknown[][] {
		return requests.filter((request) => request.method === "POST").map((request) => JSON.parse(request.body).intents);
	}

	test("reads each unread conversation and thread through its latest message, and leaves read ones alone", async () => {
		const readChannelID = "22222222-2222-4222-8222-222222222222";
		const threadOnlyChannelID = "33333333-3333-4333-8333-333333333333";
		answerReads([
			channelRow(channelID, true, "1".repeat(64)),
			channelRow(readChannelID, false, "2".repeat(64)),
			channelRow(threadOnlyChannelID, false, "3".repeat(64)),
			threadRow(threadOnlyChannelID, rootID, true, replyID),
		]);

		const marked = await markConversationsReadAsUser(relayURL, readerSecretHex);

		expect(marked).toEqual([channelID, threadOnlyChannelID]);
		expect(writesOf(asked)).toEqual([
			[
				{ type: "mark_through", target: { channel_id: channelID }, message_id: "1".repeat(64) },
				{ type: "mark_through", target: { channel_id: threadOnlyChannelID, root_id: rootID }, message_id: replyID },
			],
		]);
	});

	test("reads a mention whose conversation is not unread itself, and only once where it is", async () => {
		const mutedChannelID = "22222222-2222-4222-8222-222222222222";
		const [latest, mention, earlierMention] = ["1".repeat(64), "2".repeat(64), "3".repeat(64)];
		answerReads(
			[channelRow(channelID, true, latest), channelRow(mutedChannelID, false, mention)],
			[mentionRow(mutedChannelID, mention), mentionRow(mutedChannelID, earlierMention), mentionRow(channelID, earlierMention)],
		);

		await markConversationsReadAsUser(relayURL, readerSecretHex);

		expect(writesOf(asked)).toEqual([
			[
				{ type: "mark_through", target: { channel_id: channelID }, message_id: latest },
				{ type: "mark_through", target: { channel_id: mutedChannelID }, message_id: mention },
			],
		]);
	});

	test("reads only the conversations named, their threads and mentions included", async () => {
		const otherChannelID = "22222222-2222-4222-8222-222222222222";
		answerReads(
			[channelRow(channelID, true, "1".repeat(64)), threadRow(channelID, rootID, true, replyID), channelRow(otherChannelID, true, "2".repeat(64))],
			[mentionRow(otherChannelID, "3".repeat(64))],
		);

		expect(await markConversationsReadAsUser(relayURL, readerSecretHex, [channelID])).toEqual([channelID]);
		expect(writesOf(asked)).toEqual([
			[
				{ type: "mark_through", target: { channel_id: channelID }, message_id: "1".repeat(64) },
				{ type: "mark_through", target: { channel_id: channelID, root_id: rootID }, message_id: replyID },
			],
		]);
	});

	test("asks nothing of the relay's writes when nothing is unread", async () => {
		answerReads([channelRow(channelID, false, rootID)]);

		expect(await markConversationsReadAsUser(relayURL, readerSecretHex)).toEqual([]);
		expect(writesOf(asked)).toEqual([]);
	});

	test("splits more unread rows than one write holds across several writes", async () => {
		answerReads(
			Array.from({ length: 101 }, (_, index) => channelRow(`00000000-0000-4000-8000-${String(index).padStart(12, "0")}`, true, rootID)),
		);

		await markConversationsReadAsUser(relayURL, readerSecretHex);

		expect(writesOf(asked).map((intents) => intents.length)).toEqual([100, 1]);
	});

	test("fails when the relay could not say whether a row was read", async () => {
		answerOf = (request) =>
			request.method === "POST"
				? Response.json({ outcomes: [{ status: "unknown", retryable: true }] })
				: page([channelRow(channelID, true, rootID)]);

		const refusal = await markConversationsReadAsUser(relayURL, readerSecretHex).catch((failure: unknown) => failure);

		expect(refusal instanceof RelayRequestRefused && refusal.isUnavailable).toBe(true);
	});
});
