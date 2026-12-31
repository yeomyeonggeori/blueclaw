import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, test } from "bun:test";
import type { Server } from "bun";
import { matchFilter, type Filter } from "nostr-tools/filter";
import { finalizeEvent, generateSecretKey } from "nostr-tools/pure";
import type { ChatdConfiguration } from "../src/configuration.ts";
import { askTags } from "../src/adapters/buzz/ask-tags.ts";
import type { BuzzEvent } from "../src/adapters/buzz/types.ts";
import { compileCard } from "../src/card.ts";
import { messageSearchScanLimit } from "../src/message-search.ts";
import { replaceRelayClientInThisFile } from "./relay-client-replacement.ts";

const CHANNEL = "6955ae67-a6d5-47c7-83b6-aea4902c20f0";
const BOT_SECRET = "1".repeat(64);
const REQUESTER_SECRET = "2".repeat(64);
const COLLEAGUE = "e".repeat(64);
const ADMIND_BASE_URL = "http://127.0.0.1:18080";

type Relay = { query: (filter: object) => Promise<BuzzEvent[]> };

let shownToTheRequester: BuzzEvent[] = [];
let agentRelay: Relay = { query: async () => [] };

function relayHolding(events: () => BuzzEvent[]): Relay {
	return {
		query: async (filter) => {
			const wanted = filter as Filter;
			return events()
				.filter((event) => matchFilter(wanted, event))
				.sort((first, second) => second.created_at - first.created_at)
				.slice(0, wanted.limit);
		},
	};
}

replaceRelayClientInThisFile((_relayURL: string, secretHex: string) => ({
	pubkeyHex: pubkeyFromSecret(secretHex),
	connect: async () => {},
	connectUnlessRestricted: async () => {},
	disconnect: () => {},
	subscribe: () => {},
	query: relayHolding(() => shownToTheRequester).query,
}));

const { BuzzAdapter } = await import("../src/adapters/buzz/adapter.ts");
const { pubkeyFromSecret } = await import("../src/adapters/buzz/user-session.ts");
const { RelayQueryIncomplete } = await import("../src/adapters/buzz/relay-connection.ts");
const { createOutboundHandler } = await import("../src/outbound.ts");

const AGENT = pubkeyFromSecret(BOT_SECRET);
const REQUESTER = pubkeyFromSecret(REQUESTER_SECRET);
const realFetch = globalThis.fetch;

let relayServer: Server<unknown>;
let windowAnswer: unknown[] = [];
let windowsAsked: unknown[] = [];

beforeAll(() => {
	relayServer = Bun.serve({
		port: 0,
		async fetch(request) {
			windowsAsked.push(...((await request.json()) as unknown[]));
			return Response.json(windowAnswer);
		},
	});
});

afterAll(() => relayServer.stop(true));

beforeEach(() => {
	shownToTheRequester = [];
	agentRelay = relayHolding(() => shownToTheRequester);
	windowAnswer = [];
	windowsAsked = [];
	globalThis.fetch = (async (input: Request | string | URL, init?: RequestInit) => {
		const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
		if (!url.startsWith(ADMIND_BASE_URL)) return await realFetch(input as Request, init);
		return Response.json({ secretHex: REQUESTER_SECRET });
	}) as typeof fetch;
});

afterEach(() => {
	globalThis.fetch = realFetch;
});

type Answer = {
	agentPubkeyHex?: string;
	candidates: (Record<string, unknown> & { messageID: string; text: string })[];
	nextCursor?: string;
	readAt?: string;
	withdrawnMessageIDs?: string[];
};

async function ask(search: object): Promise<Response> {
	const adapter = new BuzzAdapter({ relayURL: "ws://localhost:3000", privateKeyHex: BOT_SECRET, botDisplayName: "internkim" });
	Object.assign(adapter, { relay: { pubkeyHex: AGENT, query: agentRelay.query } });
	const configuration = {
		admindBaseURL: ADMIND_BASE_URL,
		buzz: { relayURL: `ws://127.0.0.1:${relayServer.port}`, privateKeyHex: BOT_SECRET },
	} as ChatdConfiguration;
	return createOutboundHandler({ buzz: adapter }, configuration)(
		new Request("http://chatd/v1/platform/buzz/message.search", {
			method: "POST",
			body: JSON.stringify({ requesterPubkeyHex: REQUESTER, channelID: CHANNEL, ...search }),
		}),
	);
}

async function found(search: object): Promise<Answer> {
	const response = await ask(search);
	expect(response.status).toBe(200);
	return (await response.json()) as Answer;
}

let numbered = 0;

function event(kind: number, pubkey: string, sentAt: number, content: string, tags: string[][] = []): BuzzEvent {
	numbered += 1;
	return { id: numbered.toString(16).padStart(64, "0"), pubkey, created_at: sentAt, kind, tags: [["h", CHANNEL], ...tags], content, sig: "" };
}

function replyTo(root: BuzzEvent): string[][] {
	return [["e", root.id, "", "root"], ["e", root.id, "", "reply"]];
}

const idsOf = (events: { id: string }[]) => events.map(({ id }) => id);
const answeredIDs = (answer: Answer) => answer.candidates.map(({ messageID }) => messageID);

describe("a message a search answers with", () => {
	test("carries its files, reactions, mentions and when it was edited", async () => {
		const message = event(9, COLLEAGUE, 100, "초안", [
			["p", REQUESTER],
			["imeta", "url http://relay/media/abc.pdf", "m application/pdf", "x abc", "size 120", "filename 견적서.pdf"],
		]);
		shownToTheRequester = [
			message,
			event(40003, COLLEAGUE, 160, "최종본", [["e", message.id], ["p", REQUESTER]]),
			event(7, REQUESTER, 130, "👍", [["e", message.id]]),
		];

		const [candidate] = (await found({})).candidates;

		expect(candidate).toMatchObject({
			text: "최종본",
			editedAt: "1970-01-01T00:02:40.000Z",
			mentions: { externalIDs: [REQUESTER], isEveryone: false },
			reactions: [{ emoji: "👍", byExternalIDs: [REQUESTER] }],
			attachments: [{ id: "http://relay/media/abc.pdf", filename: "견적서.pdf", contentType: "application/pdf", sizeBytes: 120, digest: "abc" }],
		});
	});

	test("carries the files an edit added", async () => {
		const message = event(9, COLLEAGUE, 100, "견적서입니다");
		shownToTheRequester = [
			message,
			event(40003, COLLEAGUE, 160, "견적서입니다", [
				["e", message.id],
				["imeta", "url http://relay/media/def.pdf", "m application/pdf", "x def", "size 80", "filename 견적서.pdf"],
			]),
			event(40003, COLLEAGUE, 170, "견적서 보냅니다", [["e", message.id]]),
		];

		const [candidate] = (await found({})).candidates;

		expect(candidate).toMatchObject({ text: "견적서 보냅니다", attachments: [{ filename: "견적서.pdf", digest: "def" }] });
	});

	test("carries the question the agent asked with it, and the answer once there is one", async () => {
		const question = event(9, AGENT, 100, "보낼까요?", [
			["ask", "interaction-1", "approval", REQUESTER],
			["option", "approve", "보내기", "recommended"],
			["option", "decline", "그만두기"],
		]);
		const forged = event(9, COLLEAGUE, 101, "보낼까요?", question.tags.slice(1));
		shownToTheRequester = [question, forged, event(40003, AGENT, 110, "보낼까요?", [["e", question.id], ["resolved", "interaction-1", "approve"]])];

		const answer = await found({});

		expect(answer.agentPubkeyHex).toBe(AGENT);
		expect(answer.candidates.find(({ messageID }) => messageID === question.id)).toMatchObject({
			ask: {
				interactionID: "interaction-1",
				kind: "approval",
				targetExternalID: REQUESTER,
				options: [{ key: "approve", label: "보내기", isRecommended: true }, { key: "decline", label: "그만두기", isRecommended: false }],
				resolution: { key: "approve" },
			},
		});
		expect(answer.candidates.find(({ messageID }) => messageID === forged.id)?.ask).toBeUndefined();
	});
});

describe("a question with a card a search answers with", () => {
	test("says which fields each option takes, as reading the one message does", async () => {
		const { messages: card } = compileCard(
			[
				'root = Card(Column([account, actions]))',
				'account = ChoicePicker("Account", "mutuallyExclusive", [{label: "Travel", value: "travel"}, {label: "Meals", value: "meals"}], $/account)',
				'actions = Row([approve, reject])',
				'approve = Button(Text("Approve"), action=Event("approve", {account: $/account}))',
				'reject = Button(Text("Reject"), action=Event("reject"))',
			].join("\n"),
		);
		const options = [{ key: "approve", label: "Approve" }, { key: "reject", label: "Reject" }];
		shownToTheRequester = [
			event(9, AGENT, 100, "Approve the taxi?", askTags({ interactionID: "hold-1", kind: "choice", targetExternalID: REQUESTER, options, card })),
		];

		const [candidate] = (await found({})).candidates;

		expect(candidate?.ask).toMatchObject({
			options: [
				{ key: "approve", press: { fields: [{ name: "account", choices: ["travel", "meals"] }] } },
				{ key: "reject", press: { fields: [] } },
			],
		});
	});
});

describe("a thread asked for by its root", () => {
	test("is read to its root in pages, however much was said elsewhere since", async () => {
		const root = event(9, COLLEAGUE, 100, "주간 보고");
		const replies = Array.from({ length: 3 }, (_, index) => event(9, REQUESTER, 200 + index, `답글 ${index}`, replyTo(root)));
		const elsewhere = Array.from({ length: messageSearchScanLimit }, (_, index) => event(9, COLLEAGUE, 1000 + index, "다른 이야기"));
		shownToTheRequester = [root, ...replies, ...elsewhere];

		const first = await found({ rootMessageID: root.id, limit: 3 });
		const second = await found({ rootMessageID: root.id, limit: 3, cursor: first.nextCursor });

		expect(answeredIDs(first)).toEqual(idsOf([...replies].reverse()));
		expect(answeredIDs(second)).toEqual([root.id]);
		expect(second.nextCursor).toBeUndefined();
	});

	test("longer than one scan loses neither a reply nor its root", async () => {
		const root = event(9, COLLEAGUE, 100, "긴 스레드");
		const replies = Array.from({ length: messageSearchScanLimit + 20 }, (_, index) => event(9, REQUESTER, 200 + Math.floor(index / 3), "답글", replyTo(root)));
		shownToTheRequester = [root, ...replies];

		const answered: string[] = [];
		let cursor: string | undefined;
		do {
			const page = await found({ rootMessageID: root.id, limit: 50, cursor });
			answered.push(...answeredIDs(page));
			cursor = page.nextCursor;
		} while (cursor && answered.length < 1000);

		expect(answered.length).toBe(replies.length + 1);
		expect(new Set(answered)).toEqual(new Set(idsOf([root, ...replies])));
	});
});

describe("what changed since a time", () => {
	const nowSeconds = Math.floor(Date.now() / 1000);
	const anHourAgo = nowSeconds - 3600;
	const changedSince = new Date((nowSeconds - 600) * 1000).toISOString();

	test("is every message posted, edited or reacted to since, and the ones taken back", async () => {
		const [untouched, edited, reacted, deleted] = ["그대로", "고칠 글", "반응할 글", "지울 글"].map((text, index) => event(9, COLLEAGUE, anHourAgo + index, text));
		const posted = event(9, COLLEAGUE, nowSeconds - 60, "새 글");
		if (!untouched || !edited || !reacted || !deleted) throw new Error("four messages were written");
		shownToTheRequester = [
			untouched, edited, reacted, deleted, posted,
			event(40003, COLLEAGUE, nowSeconds - 50, "고친 글", [["e", edited.id]]),
			event(7, REQUESTER, nowSeconds - 40, "👀", [["e", reacted.id]]),
			event(9005, COLLEAGUE, nowSeconds - 30, "", [["e", deleted.id]]),
		];

		const answer = await found({ changedSince });

		expect(answeredIDs(answer)).toEqual(idsOf([posted, reacted, edited]));
		expect(answer.withdrawnMessageIDs).toEqual([deleted.id]);
		expect(new Date(answer.readAt ?? "").getTime()).toBeGreaterThanOrEqual(nowSeconds * 1000);
	});

	test("is answered in pages that hold each message once", async () => {
		const posted = Array.from({ length: 5 }, (_, index) => event(9, COLLEAGUE, nowSeconds - 100 + index, `글 ${index}`));
		shownToTheRequester = posted;

		const first = await found({ changedSince, limit: 3 });
		const second = await found({ changedSince, limit: 3, cursor: first.nextCursor });

		expect([...answeredIDs(first), ...answeredIDs(second)]).toEqual(idsOf([...posted].reverse()));
		expect(second.nextCursor).toBeUndefined();
		expect(second.readAt).toBeUndefined();
	});

	test("is refused when it is more than one read holds, rather than answered in part", async () => {
		shownToTheRequester = Array.from({ length: messageSearchScanLimit }, () => event(9, COLLEAGUE, nowSeconds - 60, "글"));

		const response = await ask({ changedSince });

		expect(response.status).toBe(400);
		expect(((await response.json()) as { error: string }).error).toContain("name a later time");
	});
});

describe("the messages that open a conversation's threads", () => {
	const relayKey = generateSecretKey();
	const colleagueKey = generateSecretKey();
	const root = finalizeEvent({ kind: 9, created_at: 1_790_000_000, tags: [["h", CHANNEL]], content: "오늘의 브리핑" }, colleagueKey);
	const summary = finalizeEvent(
		{ kind: 39005, created_at: 1_790_000_100, tags: [["e", root.id], ["h", CHANNEL]], content: JSON.stringify({ reply_count: 2, last_reply_at: 1_790_000_060 }) },
		relayKey,
	);
	const next = { created_at: 1_790_000_000, id: root.id };

	function boundsNaming(nextCursor: typeof next | null) {
		return finalizeEvent(
			{ kind: 39006, created_at: 1_790_000_100, tags: [["h", CHANNEL]], content: JSON.stringify({ has_more: nextCursor !== null, next_cursor: nextCursor }) },
			relayKey,
		);
	}

	test("say how many replies each has and when the last came, and page from the relay's own cursor", async () => {
		shownToTheRequester = [root];
		windowAnswer = [root, summary, boundsNaming(next)];
		const first = await found({ threadRootsOnly: true, limit: 1 });
		windowAnswer = [boundsNaming(null)];
		const second = await found({ threadRootsOnly: true, limit: 1, cursor: first.nextCursor });

		expect(first.candidates[0]).toMatchObject({ messageID: root.id, text: "오늘의 브리핑", replyCount: 2, lastReplyAt: "2026-09-21T14:14:20.000Z" });
		expect(windowsAsked[1]).toMatchObject({ top_level: true, until: next.created_at, before_id: next.id });
		expect(second.candidates).toEqual([]);
		expect(second.nextCursor).toBeUndefined();
	});

	test("are refused to a person the relay serves no window", async () => {
		expect((await ask({ threadRootsOnly: true })).status).toBe(403);
	});

	test("asked through the agent are refused in a conversation the agent is not in", async () => {
		shownToTheRequester = [root];
		windowAnswer = [root, summary, boundsNaming(null)];
		agentRelay = { query: async () => Promise.reject(new RelayQueryIncomplete("ws://relay", "restricted: not a channel member")) };

		expect((await ask({ threadRootsOnly: true })).status).toBe(403);
		expect((await ask({ threadRootsOnly: true, readAsRequester: true })).status).toBe(200);
	});

	test("refuse a cursor no answer gave", async () => {
		expect((await ask({ threadRootsOnly: true, cursor: "page-two" })).status).toBe(400);
	});
});
