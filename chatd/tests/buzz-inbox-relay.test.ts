import { afterAll, beforeAll, beforeEach, describe, expect, test } from "bun:test";
import type { Server, ServerWebSocket } from "bun";
import { finalizeEvent, generateSecretKey, getPublicKey } from "nostr-tools/pure";
import { bytesToHex } from "nostr-tools/utils";
import { closeEveryPooledRelay } from "../src/adapters/buzz/relay-pool.ts";
import { listInboxAsUser } from "../src/adapters/buzz/user-inbox.ts";
import { createBuzzPersonalGateway } from "../src/personal/buzz.ts";
import type { BuzzEvent } from "../src/adapters/buzz/types.ts";

type Filter = {
	ids?: string[];
	kinds?: number[];
	authors?: string[];
	since?: number;
	until?: number;
	limit?: number;
} & Record<string, unknown>;

const stored: BuzzEvent[] = [];

function matches(event: BuzzEvent, filter: Filter): boolean {
	if (filter.ids && !filter.ids.includes(event.id)) return false;
	if (filter.kinds && !filter.kinds.includes(event.kind)) return false;
	if (filter.authors && !filter.authors.includes(event.pubkey)) return false;
	if (filter.since !== undefined && event.created_at < filter.since) return false;
	if (filter.until !== undefined && event.created_at > filter.until) return false;
	for (const [key, wanted] of Object.entries(filter)) {
		if (!key.startsWith("#") || !Array.isArray(wanted)) continue;
		const tagName = key.slice(1);
		if (!event.tags.some((tag) => tag[0] === tagName && wanted.includes(tag[1] ?? ""))) return false;
	}
	return true;
}


function answer(socket: ServerWebSocket<unknown>, raw: string): void {
	const [frameType, ...rest] = JSON.parse(raw) as [string, ...unknown[]];
	if (frameType === "AUTH" || frameType === "EVENT") {
		const event = rest[0] as BuzzEvent;
		if (frameType === "EVENT") stored.push(event);
		socket.send(JSON.stringify(["OK", event.id, true, ""]));
		return;
	}
	if (frameType !== "REQ") return;
	const [subscriptionID, ...filters] = rest as [string, ...Filter[]];
	for (const filter of filters) {
		const found = stored
			.filter((event) => matches(event, filter))
			.sort((first, second) => second.created_at - first.created_at)
			.slice(0, filter.limit ?? stored.length);
		for (const event of found) socket.send(JSON.stringify(["EVENT", subscriptionID, event]));
	}
	socket.send(JSON.stringify(["EOSE", subscriptionID]));
}

type UnreadRow = { channelID: string; rootID?: string; newestFirst: string[]; hasMore?: boolean };

let unreadRows: UnreadRow[] = [];
let unreadMentions: UnreadRow[] = [];
let activityStatus = 200;

function pageOf(rows: UnreadRow[], kind: "channel" | "mention"): Response {
	if (activityStatus !== 200) return Response.json({ error: { code: "refused" } }, { status: activityStatus });
	return Response.json({
		rows: rows.map(({ channelID, rootID, newestFirst, hasMore = false }) => ({
			kind: rootID && kind === "channel" ? "thread" : kind,
			id: kind === "mention" ? newestFirst[0] : (rootID ?? channelID),
			channel_id: channelID,
			...(rootID && { root_id: rootID }),
			at: now,
			preview: { id: newestFirst[0], pubkey: writerPubkey, created_at: now, text: "hello" },
			unread: true,
			...(kind !== "mention" && { unread_messages: { ids: newestFirst, has_more: hasMore } }),
			state: "default",
		})),
		next: null,
	});
}

let server: Server<unknown>;
let relayURL = "";

beforeAll(() => {
	server = Bun.serve({
		port: 0,
		fetch(request, serving) {
			const url = new URL(request.url);
			if (url.pathname === "/buzz/v1/me/activity") return pageOf(unreadRows, "channel");
			if (url.pathname === "/buzz/v1/me/mentions") return pageOf(unreadMentions, "mention");
			if (serving.upgrade(request, { data: undefined })) return undefined;
			return new Response("a relay speaks websocket", { status: 400 });
		},
		websocket: {
			open(socket) {
				socket.send(JSON.stringify(["AUTH", "challenge"]));
			},
			message(socket, raw) {
				answer(socket, String(raw));
			},
		},
	});
	relayURL = `ws://127.0.0.1:${server.port}`;
});

afterAll(() => {
	closeEveryPooledRelay();
	server.stop(true);
});

beforeEach(() => {
	stored.length = 0;
	unreadRows = [];
	unreadMentions = [];
	activityStatus = 200;
});

const reader = generateSecretKey();
const readerSecretHex = bytesToHex(reader);
const readerPubkey = getPublicKey(reader);
const writer = generateSecretKey();
const writerPubkey = getPublicKey(writer);
const now = Math.floor(Date.now() / 1000);

function joinChannel(channelID: string, options: { isDM?: boolean; isArchived?: boolean; isHidden?: boolean } = {}): void {
	const metadataTags: string[][] = [["d", channelID]];
	if (options.isDM) metadataTags.push(["t", "dm"]);
	else metadataTags.push(["name", channelID]);
	if (options.isArchived) metadataTags.push(["archived", "true"]);
	stored.push(
		finalizeEvent(
			{ kind: 39002, created_at: now - 50_000, tags: [["d", channelID], ["p", readerPubkey], ["p", writerPubkey]], content: "" },
			writer,
		) as BuzzEvent,
		finalizeEvent({ kind: 39000, created_at: now - 50_000, tags: metadataTags, content: "" }, writer) as BuzzEvent,
	);
	if (options.isHidden) {
		stored.push(
			finalizeEvent(
				{ kind: 30622, created_at: now - 49_000, tags: [["p", readerPubkey], ["h", channelID]], content: "" },
				writer,
			) as BuzzEvent,
		);
	}
}

function seedDefaultConversations(): void {
	joinChannel("channel-1");
	joinChannel("dm-1", { isDM: true });
}

function post(author: Uint8Array, channelID: string, secondsAgo: number, extraTags: string[][] = [], content = "hello"): BuzzEvent {
	const event = finalizeEvent(
		{ kind: 9, created_at: now - secondsAgo, tags: [["h", channelID], ...extraTags], content },
		author,
	) as BuzzEvent;
	stored.push(event);
	return event;
}

function replyTo(root: BuzzEvent): string[][] {
	return [
		["e", root.id, "", "root"],
		["e", root.id, "", "reply"],
	];
}

function inboxUntil(untilSeconds?: number, excludeConversationIDs?: string[]) {
	return listInboxAsUser({ relayURL, userSecretHex: readerSecretHex, untilSeconds, excludeConversationIDs });
}

function unreadInboxUntil(untilSeconds?: number) {
	return listInboxAsUser({ relayURL, userSecretHex: readerSecretHex, untilSeconds, isUnreadOnly: true });
}

describe("a person's inbox against a relay", () => {
	test("holds mentions, direct messages, channel posts, and latest participated thread replies newest first, skipping unparticipated thread replies", async () => {
		seedDefaultConversations();
		const ownRoot = post(reader, "channel-1", 600);
		post(writer, "channel-1", 500, replyTo(ownRoot));
		const latestReply = post(writer, "channel-1", 300, replyTo(ownRoot));
		const mention = post(writer, "dm-1", 400, [["p", readerPubkey]]);
		const directPost = post(writer, "dm-1", 350);
		const everyonePost = post(writer, "channel-1", 280, [["mention", "everyone"]]);
		const otherRoot = post(writer, "channel-1", 550);
		post(writer, "channel-1", 250, replyTo(otherRoot));
		post(writer, "channel-elsewhere", 100, [["p", readerPubkey]]);
		post(reader, "channel-1", 50, [["p", readerPubkey]]);
		const channelPost = post(writer, "channel-1", 40);

		const { items } = await inboxUntil();

		expect(items.map((item) => [item.message.id, item.reason, item.isUnread])).toEqual([
			[channelPost.id, "channel", false],
			[everyonePost.id, "mention", false],
			[latestReply.id, "thread_reply", false],
			[directPost.id, "direct", false],
			[mention.id, "mention", false],
			[otherRoot.id, "channel", false],
		]);
		expect(items[2]?.message.parentID).toBe(ownRoot.id);
	});

	test("excludes hidden direct messages, archived channels, and excluded conversations including their mentions and threads", async () => {
		seedDefaultConversations();
		joinChannel("channel-muted");
		joinChannel("channel-archived", { isArchived: true });
		joinChannel("dm-hidden", { isDM: true, isHidden: true });
		const mutedRoot = post(reader, "channel-muted", 500);
		post(writer, "channel-muted", 200, [["p", readerPubkey]]);
		post(writer, "channel-muted", 180, replyTo(mutedRoot));
		post(writer, "channel-muted", 160);
		post(writer, "channel-archived", 150);
		post(writer, "dm-hidden", 140);
		const heardDirect = post(writer, "dm-1", 100);
		const heardChannel = post(writer, "channel-1", 90);

		const { items } = await inboxUntil(undefined, ["channel-muted"]);

		expect(items.map((item) => [item.message.id, item.reason])).toEqual([
			[heardChannel.id, "channel"],
			[heardDirect.id, "direct"],
		]);
	});

	test("includes replies to threads the reader joined by replying, and a reply is unread when its thread is", async () => {
		seedDefaultConversations();
		const startedByOther = post(writer, "channel-1", 600);
		post(reader, "channel-1", 500, replyTo(startedByOther));
		const unreadReply = post(writer, "channel-1", 300, replyTo(startedByOther));
		const ownRoot = post(reader, "channel-1", 700);
		const readReply = post(writer, "channel-1", 200, replyTo(ownRoot));
		unreadRows = [{ channelID: "channel-1", rootID: startedByOther.id, newestFirst: [unreadReply.id] }];

		const items = (await inboxUntil()).items;

		expect(items.map((item) => [item.message.id, item.reason, item.isUnread])).toEqual([
			[readReply.id, "thread_reply", false],
			[unreadReply.id, "thread_reply", true],
			[startedByOther.id, "channel", false],
		]);
	});

	test("marks every unread message of a conversation and each unread mention, and nothing else", async () => {
		seedDefaultConversations();
		const unreadMention = post(writer, "channel-1", 300, [["p", readerPubkey]]);
		const readDirect = post(writer, "dm-1", 260);
		const earlierUnreadDirect = post(writer, "dm-1", 220);
		const unreadDirect = post(writer, "dm-1", 200);
		const readChannel = post(writer, "channel-1", 100);
		unreadMentions = [{ channelID: "channel-1", newestFirst: [unreadMention.id] }];
		unreadRows = [{ channelID: "dm-1", newestFirst: [unreadDirect.id, earlierUnreadDirect.id] }];

		const unreadOf = new Map((await inboxUntil()).items.map((item) => [item.message.id, item.isUnread]));

		expect(unreadOf).toEqual(
			new Map([
				[readChannel.id, false],
				[unreadDirect.id, true],
				[earlierUnreadDirect.id, true],
				[readDirect.id, false],
				[unreadMention.id, true],
			]),
		);
	});

	test("taken-back entries leave the inbox, deleted latest replies fall back to the previous surviving reply, and edits show latest wording", async () => {
		seedDefaultConversations();
		const taken = post(writer, "channel-1", 20, [["p", readerPubkey]], "oops");
		const edited = post(writer, "channel-1", 10, [["p", readerPubkey]], "first wording");
		const root = post(reader, "channel-1", 100);
		const survivingReply = post(writer, "channel-1", 60, replyTo(root), "earlier reply");
		const withdrawnReply = post(writer, "channel-1", 30, replyTo(root), "deleted reply");
		stored.push(
			finalizeEvent({ kind: 9005, created_at: now - 5, tags: [["h", "channel-1"], ["e", taken.id]], content: "" }, writer) as BuzzEvent,
			finalizeEvent({ kind: 9005, created_at: now - 5, tags: [["h", "channel-1"], ["e", withdrawnReply.id]], content: "" }, writer) as BuzzEvent,
			finalizeEvent({ kind: 40003, created_at: now - 5, tags: [["h", "channel-1"], ["e", edited.id]], content: "second wording" }, writer) as BuzzEvent,
			finalizeEvent({ kind: 40003, created_at: now - 5, tags: [["h", "channel-1"], ["e", survivingReply.id]], content: "updated earlier reply" }, writer) as BuzzEvent,
		);

		const { items } = await inboxUntil();

		expect(items.map((item) => [item.message.id, item.message.body])).toEqual([
			[edited.id, "second wording"],
			[survivingReply.id, "updated earlier reply"],
		]);
	});

	test("asked until a moment, paginates across mentions, direct messages, channel posts, and participated thread replies", async () => {
		seedDefaultConversations();
		const recentRoot = post(reader, "channel-1", 20_000);
		const recentReply = post(writer, "channel-1", 5, replyTo(recentRoot));
		unreadRows = [{ channelID: "channel-1", rootID: recentRoot.id, newestFirst: [recentReply.id] }];
		const olderRoot = post(reader, "channel-1", 30_000);
		const olderReply = post(writer, "channel-1", 10_105, replyTo(olderRoot));
		const older = Array.from({ length: 55 }, (_, index) =>
			index % 3 === 0
				? post(writer, "channel-1", 10_000 + index * 2, [["p", readerPubkey]])
				: index % 3 === 1
					? post(writer, "dm-1", 10_000 + index * 2)
					: post(writer, "channel-1", 10_000 + index * 2),
		);

		const page = await inboxUntil(now - 10_000);

		expect(page.items).toHaveLength(50);
		expect(page.items[0]?.message.id).toBe(older[0]?.id);
		expect(page.hasMoreBefore).toBe(true);

		const last = await inboxUntil(now - 10_100);

		expect(last.items.map((item) => item.message.id)).toEqual([
			older[50]!.id,
			older[51]!.id,
			older[52]!.id,
			olderReply.id,
			older[53]!.id,
			older[54]!.id,
		]);
		expect(last.hasMoreBefore).toBe(false);
	});
});

describe("a person's unread inbox against a relay", () => {
	test("holds every unread message however far back the scanned window reaches, and nothing read", async () => {
		seedDefaultConversations();
		const oldUnreadDirect = post(writer, "dm-1", 9_000);
		const ownRoot = post(reader, "channel-1", 8_000);
		const unreadReply = post(writer, "channel-1", 7_000, replyTo(ownRoot));
		const unreadMention = post(writer, "channel-1", 6_000, [["p", readerPubkey]]);
		Array.from({ length: 210 }, (_, index) => post(writer, "channel-1", 10 + index));
		unreadRows = [
			{ channelID: "dm-1", newestFirst: [oldUnreadDirect.id] },
			{ channelID: "channel-1", rootID: ownRoot.id, newestFirst: [unreadReply.id] },
		];
		unreadMentions = [{ channelID: "channel-1", newestFirst: [unreadMention.id] }];

		const everything = await inboxUntil();
		const unread = await unreadInboxUntil();

		expect(everything.items.some((item) => item.message.id === oldUnreadDirect.id)).toBe(false);
		expect(unread.items.map((item) => [item.message.id, item.reason, item.isUnread])).toEqual([
			[unreadMention.id, "mention", true],
			[unreadReply.id, "thread_reply", true],
			[oldUnreadDirect.id, "direct", true],
		]);
		expect(unread.hasMoreBefore).toBe(false);
	});

	test("asked until a moment, pages through unread messages older than it", async () => {
		seedDefaultConversations();
		const unread = Array.from({ length: 55 }, (_, index) => post(writer, "dm-1", 100 + index));
		unreadRows = [{ channelID: "dm-1", newestFirst: unread.map((event) => event.id) }];

		const first = await unreadInboxUntil();
		const rest = await unreadInboxUntil(now - 150);

		expect(first.items).toHaveLength(50);
		expect(first.hasMoreBefore).toBe(true);
		expect(rest.items.map((item) => item.message.id)).toEqual(unread.slice(50).map((event) => event.id));
		expect(rest.hasMoreBefore).toBe(false);
	});
});

describe("an inbox message that carries a file", () => {
	test("names the file beside the body, so a preview can say a picture arrived instead of quoting its link", async () => {
		seedDefaultConversations();
		const pictureURL = "https://blossom.example.com/picture-digest.png";
		const picture = post(
			writer,
			"dm-1",
			100,
			[["imeta", `url ${pictureURL}`, "m image/png", "size 2048", "x picture-digest", "filename receipt.png"]],
			`![receipt.png](${pictureURL})`,
		);

		const { items } = await inboxUntil();

		expect(items.map((item) => [item.message.id, item.message.attachments])).toEqual([
			[
				picture.id,
				[{ url: pictureURL, contentType: "image/png", sizeBytes: 2048, filename: "receipt.png", digest: "picture-digest" }],
			],
		]);
	});
});

describe("a person's conversations against a relay", () => {
	function unreadOfConversations() {
		const gateway = createBuzzPersonalGateway({} as never, { relayURL });
		return gateway
			.listConversations({ kind: "buzz-secret", secret: readerSecretHex })
			.then((conversations) => Object.fromEntries(conversations.map((conversation) => [conversation.id, conversation.unread])));
	}

	test("count what each holds unread, and a thread's reply only in the inbox", async () => {
		seedDefaultConversations();
		const root = post(reader, "channel-1", 100);
		const reply = post(writer, "channel-1", 50, replyTo(root));
		const earlier = post(writer, "dm-1", 45);
		const direct = post(writer, "dm-1", 40);
		const inDirect = { channelID: "dm-1", newestFirst: [direct.id, earlier.id] };
		unreadRows = [{ channelID: "channel-1", rootID: root.id, newestFirst: [reply.id] }, inDirect];

		expect(await unreadOfConversations()).toEqual({ "channel-1": undefined, "dm-1": { status: "exact", value: 2 } });

		unreadRows = [{ ...inDirect, hasMore: true }];
		expect(await unreadOfConversations()).toEqual({ "channel-1": undefined, "dm-1": { status: "at_least", value: 2 } });

		unreadRows = [{ ...inDirect, newestFirst: [] }];
		expect(await unreadOfConversations()).toEqual({ "channel-1": undefined, "dm-1": { status: "exact", value: 1 } });
	});

	test("are listed without a count while the relay is busy, and fail when it does not serve the list", async () => {
		seedDefaultConversations();

		activityStatus = 503;
		expect(await unreadOfConversations()).toEqual({ "channel-1": undefined, "dm-1": undefined });

		activityStatus = 404;
		await expect(unreadOfConversations()).rejects.toThrow("the relay's read state answered 404 refused");
	});
});
