import { afterAll, beforeAll, expect, test } from "bun:test";
import type { Server } from "bun";
import { finalizeEvent, generateSecretKey } from "nostr-tools/pure";
import { bytesToHex } from "nostr-tools/utils";
import { readChannelWindowAsUser } from "../src/adapters/buzz/channel-window.ts";

const channelID = "11111111-1111-4111-8111-111111111111";
const relayKey = generateSecretKey();
const agentKey = generateSecretKey();
const reader = bytesToHex(generateSecretKey());

const briefing = finalizeEvent({ kind: 9, created_at: 1_790_000_000, tags: [["h", channelID]], content: "오늘의 브리핑" }, agentKey);
const summary = finalizeEvent(
	{ kind: 39005, created_at: 1_790_000_100, tags: [["e", briefing.id], ["h", channelID]], content: JSON.stringify({ reply_count: 2, last_reply_at: 1_790_000_060 }) },
	relayKey,
);
const bounds = finalizeEvent({ kind: 39006, created_at: 1_790_000_100, tags: [["h", channelID]], content: JSON.stringify({ has_more: true }) }, relayKey);

let server: Server<unknown>;
let answer: unknown[] = [];
let asked: { path: string; filters: unknown }[] = [];

beforeAll(() => {
	server = Bun.serve({
		port: 0,
		async fetch(request) {
			asked.push({ path: new URL(request.url).pathname, filters: await request.json() });
			return Response.json(answer);
		},
	});
});

afterAll(() => server.stop(true));

test("the threads of a conversation are its top-level messages, each with when it was last answered", async () => {
	asked = [];
	answer = [briefing, summary, bounds];

	const window = await readChannelWindowAsUser(`ws://127.0.0.1:${server.port}`, reader, channelID, 100);

	expect(asked).toEqual([
		{ path: "/query", filters: [{ kinds: [9], "#h": [channelID], limit: 100, top_level: true, include_summaries: true }] },
	]);
	expect(window.roots.map((root) => root.content)).toEqual(["오늘의 브리핑"]);
	expect(window.lastReplyAtByRoot.get(briefing.id)).toBe("2026-09-21T14:14:20.000Z");
	expect(window.replyCountByRoot.get(briefing.id)).toBe(2);
	expect(window.hasMoreBefore).toBe(true);
});

test("an event nobody signed is refused", async () => {
	answer = [{ ...briefing, content: "바꿔 쓴 글" }, bounds];

	await expect(readChannelWindowAsUser(`ws://127.0.0.1:${server.port}`, reader, channelID, 100)).rejects.toThrow("malformed channel window event");
});
