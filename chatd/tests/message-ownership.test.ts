import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import type { BuzzEvent } from "../src/adapters/buzz/types.ts";
import type { ChatdConfiguration } from "../src/configuration.ts";
import { replaceRelayClientInThisFile } from "./relay-client-replacement.ts";

const CHANNEL = "6955ae67-a6d5-47c7-83b6-aea4902c20f0";
const BOT_SECRET = "1".repeat(64);
const REQUESTER_SECRET = "2".repeat(64);
const IMPOSTOR_SECRET = "3".repeat(64);
const STRANGER = "e".repeat(64);
const BOT_MESSAGE = "a".repeat(64);
const REQUESTER_MESSAGE = "b".repeat(64);
const STRANGER_MESSAGE = "c".repeat(64);
const ADMIND_BASE_URL = "http://127.0.0.1:18080";
const SIGNING_SECRET_URL = `${ADMIND_BASE_URL}/admin/api/buzz/signing-secret`;

type Published = { kind: number; content: string; tags: string[][] };
type PublishedByKey = Published & { secretHex: string };

const publishedByAnotherKey: PublishedByKey[] = [];
let relayRefusal: string | undefined;
let shownToAnotherKey: (filter: { ids?: string[]; kinds?: number[] }) => BuzzEvent[] = () => [];

replaceRelayClientInThisFile((_relayURL: string, secretHex: string) => ({
	pubkeyHex: publicKeyOf(secretHex),
	connect: async () => {},
	connectUnlessRestricted: async () => {},
	disconnect: () => {},
	subscribe: () => {},
	query: async (filter: { ids?: string[]; kinds?: number[] }) => shownToAnotherKey(filter),
	queryComplete: async (filter: { ids?: string[]; kinds?: number[] }) => ({
		events: shownToAnotherKey(filter),
		complete: true,
	}),
	publish: async (kind: number, content: string, tags: string[][]) => {
		if (relayRefusal) throw new Error(relayRefusal);
		publishedByAnotherKey.push({ secretHex, kind, content, tags });
		return { id: "requester-event", pubkey: publicKeyOf(secretHex), created_at: 300, kind, tags, content, sig: "" };
	},
	publishForAcknowledgement: async () => "",
}));

const { BuzzAdapter } = await import("../src/adapters/buzz/adapter.ts");
const { pubkeyFromSecret } = await import("../src/adapters/buzz/user-session.ts");
const { createOutboundHandler } = await import("../src/outbound.ts");

const REQUESTER = pubkeyFromSecret(REQUESTER_SECRET);

function publicKeyOf(secretHex: string): string {
	return pubkeyFromSecret(secretHex);
}

const realFetch = globalThis.fetch;
const signingSecretAsks: string[] = [];
let admindAnswer: { status: number; secretHex?: string } = { status: 200, secretHex: REQUESTER_SECRET };
let admindIsReachable = true;

function stubAdmind() {
	globalThis.fetch = (async (input: Request | string | URL, init?: RequestInit) => {
		const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
		if (!url.startsWith(SIGNING_SECRET_URL)) return await realFetch(input as Request, init);
		signingSecretAsks.push(String(init?.body ?? ""));
		if (!admindIsReachable) throw new Error("connection refused");
		if (admindAnswer.status !== 200) {
			return new Response("no member of this company signs with that key", { status: admindAnswer.status });
		}
		return Response.json({ secretHex: admindAnswer.secretHex });
	}) as typeof fetch;
}

function messageEvent(id: string, pubkey: string): BuzzEvent {
	return { id, pubkey, created_at: 100, kind: 9, tags: [["h", CHANNEL]], content: "먼저 쓴 글", sig: "" };
}

function adminListEvent(pubkeys: string[]): BuzzEvent {
	return {
		id: "d".repeat(64),
		pubkey: "0".repeat(64),
		created_at: 200,
		kind: 39001,
		tags: [["d", CHANNEL], ...pubkeys.map((pubkey) => ["p", pubkey, "owner"])],
		content: "",
		sig: "",
	};
}

function withMessages(admins: BuzzEvent[] = []) {
	const adapter = new BuzzAdapter({
		relayURL: "ws://localhost:3000",
		privateKeyHex: BOT_SECRET,
		botDisplayName: "internkim",
	});
	const botPubkey = pubkeyFromSecret(BOT_SECRET);
	const messages = [
		messageEvent(BOT_MESSAGE, botPubkey),
		messageEvent(REQUESTER_MESSAGE, REQUESTER),
		messageEvent(STRANGER_MESSAGE, STRANGER),
	];
	const publishedAsTheBot: Published[] = [];
	function held(filter: { ids?: string[]; kinds?: number[] }): BuzzEvent[] {
		if (filter.ids) return messages.filter((event) => filter.ids?.includes(event.id));
		if (filter.kinds?.includes(39001)) return admins;
		if (filter.kinds?.includes(9)) return messages;
		return [];
	}
	shownToAnotherKey = held;
	(adapter as unknown as { relay: unknown }).relay = {
		pubkeyHex: botPubkey,
		query: async (filter: { ids?: string[]; kinds?: number[] }) => held(filter),
		queryComplete: async (filter: { ids?: string[]; kinds?: number[] }) => ({
			events: held(filter),
			complete: true,
		}),
		publish: async (kind: number, content: string, tags: string[][]) => {
			publishedAsTheBot.push({ kind, content, tags });
			return { id: "published", pubkey: botPubkey, created_at: 300, kind, tags, content, sig: "" };
		},
	};
	return { adapter, botPubkey, publishedAsTheBot };
}

function configurationNaming(admindBaseURL: string | undefined): ChatdConfiguration {
	return {
		botUserName: "internkim",
		blueclawBaseURL: "http://127.0.0.1:8080",
		blueclawIngressURL: undefined,
		relayInboundURL: undefined,
		admindBaseURL,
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
}

function editRequest(messageID: string, requesterPubkeyHex?: string): Request {
	return new Request("http://chatd/v1/platform/buzz/message.edit", {
		method: "POST",
		body: JSON.stringify({
			replyTargetID: `buzz:${CHANNEL}`,
			messageID,
			message: "고친 글",
			requesterPubkeyHex,
		}),
	});
}

function deleteRequest(messageID: string, requesterPubkeyHex?: string): Request {
	return new Request("http://chatd/v1/platform/buzz/message_delete", {
		method: "POST",
		body: JSON.stringify({
			replyTargetID: `buzz:${CHANNEL}`,
			messageID,
			requesterPubkeyHex,
		}),
	});
}

beforeEach(() => {
	publishedByAnotherKey.length = 0;
	signingSecretAsks.length = 0;
	relayRefusal = undefined;
	shownToAnotherKey = () => [];
	admindAnswer = { status: 200, secretHex: REQUESTER_SECRET };
	admindIsReachable = true;
	stubAdmind();
});

afterEach(() => {
	globalThis.fetch = realFetch;
});

describe("message.edit with a file the messenger already keeps", () => {
	test("links the file in the edit without uploading it again", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));
		const keptPicture = { filename: "지도.png", contentType: "image/png", address: "http://localhost:3000/media/7d1e.png", sizeBytes: 3, digest: "7d1e" };

		const response = await handler(
			new Request("http://chatd/v1/platform/buzz/message.edit", {
				method: "POST",
				body: JSON.stringify({ replyTargetID: `buzz:${CHANNEL}`, messageID: BOT_MESSAGE, message: "지도 붙임", attachments: [keptPicture] }),
			}),
		);

		expect(response.status).toBe(200);
		expect(publishedAsTheBot).toHaveLength(1);
		expect(publishedAsTheBot[0]?.content).toBe("지도 붙임\n![지도.png](http://localhost:3000/media/7d1e.png)");
		expect(publishedAsTheBot[0]?.tags).toContainEqual(["imeta", "url http://localhost:3000/media/7d1e.png", "m image/png", "x 7d1e", "size 3", "filename 지도.png"]);
	});
});

describe("message.edit and the people a message calls on", () => {
	const colleague = "5".repeat(64);
	const file = ["imeta", "url http://localhost:3000/media/7d1e.pdf", "m application/pdf", "x 7d1e", "size 3", "filename 회의록.pdf"];

	function privateMessageOnlyTheRequesterReads() {
		const written = { ...messageEvent(REQUESTER_MESSAGE, REQUESTER), tags: [["h", CHANNEL], ["p", colleague], ["mention", "everyone"], file] };
		const { adapter } = withMessages();
		(adapter as unknown as { relay: { query: () => Promise<BuzzEvent[]> } }).relay.query = async () => [];
		shownToAnotherKey = (filter) => (filter.ids?.includes(REQUESTER_MESSAGE) ? [written] : []);
		return createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));
	}

	function editing(change: object): Request {
		const body = { replyTargetID: `buzz:${CHANNEL}`, messageID: REQUESTER_MESSAGE, message: "고친 글", requesterPubkeyHex: REQUESTER, readAsRequester: true, ...change };
		return new Request("http://chatd/v1/platform/buzz/message.edit", { method: "POST", body: JSON.stringify(body) });
	}

	test("a correction keeps them and the files, in a conversation the agent cannot read too", async () => {
		const response = await privateMessageOnlyTheRequesterReads()(editing({}));

		expect(response.status).toBe(200);
		expect(publishedByAnotherKey[0]?.tags).toEqual([["h", CHANNEL], ["e", REQUESTER_MESSAGE], file, ["p", colleague], ["mention", "everyone"]]);
	});

	test("an edit that names people calls on those alone", async () => {
		await privateMessageOnlyTheRequesterReads()(editing({ mentions: { externalIDs: [STRANGER], isEveryone: false } }));

		expect(publishedByAnotherKey[0]?.tags).toEqual([["h", CHANNEL], ["e", REQUESTER_MESSAGE], file, ["p", STRANGER]]);
	});
});

describe("message.edit signs as the person it acts for", () => {
	test("the assistant's own message is still edited by the assistant", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));

		const response = await handler(editRequest(BOT_MESSAGE, REQUESTER));

		expect(response.status).toBe(200);
		expect(publishedAsTheBot.map((event) => event.kind)).toEqual([40003]);
		expect(publishedByAnotherKey).toEqual([]);
		expect(signingSecretAsks).toEqual([]);
	});

	test("somebody else's message is edited under the key admind names for the requester", async () => {
		const { adapter, botPubkey, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));

		const response = await handler(editRequest(REQUESTER_MESSAGE, REQUESTER));

		expect(response.status).toBe(200);
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey.map((event) => event.kind)).toEqual([40003]);
		const signedBy = publishedByAnotherKey[0]?.secretHex ?? "";
		expect(pubkeyFromSecret(signedBy)).toBe(REQUESTER);
		expect(pubkeyFromSecret(signedBy)).not.toBe(botPubkey);
		expect(signingSecretAsks).toEqual([JSON.stringify({ pubkeyHex: REQUESTER })]);
	});

	test("a key that does not belong to the requester is refused instead of signed with", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));
		admindAnswer = { status: 200, secretHex: IMPOSTOR_SECRET };

		const response = await handler(editRequest(REQUESTER_MESSAGE, REQUESTER));

		expect(response.status).toBe(403);
		expect(((await response.json()) as { error: string }).error).toContain("is not the key");
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey).toEqual([]);
	});

	test("a refusal never carries the key it refused", async () => {
		const { adapter } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));
		admindAnswer = { status: 200, secretHex: IMPOSTOR_SECRET };

		const response = await handler(editRequest(REQUESTER_MESSAGE, REQUESTER));

		const message = ((await response.json()) as { error: string }).error;
		expect(message).not.toContain(IMPOSTOR_SECRET);
		expect(message).not.toContain(REQUESTER_SECRET);
	});

	test("a third person's message is signed as the requester and left to the relay", async () => {
		const { adapter } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));

		const response = await handler(editRequest(STRANGER_MESSAGE, REQUESTER));

		expect(response.status).toBe(200);
		expect(pubkeyFromSecret(publishedByAnotherKey[0]?.secretHex ?? "")).toBe(REQUESTER);
	});

	test("a refusal from the relay reaches the caller as it was written", async () => {
		const { adapter } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));
		relayRefusal = "relay rejected event: invalid: must be event author to edit";

		const response = await handler(editRequest(STRANGER_MESSAGE, REQUESTER));

		expect(response.status).toBe(502);
		expect(((await response.json()) as { error: string }).error).toContain("must be event author to edit");
	});

	test("a request naming no requester may still change the assistant's message", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));

		expect((await handler(editRequest(BOT_MESSAGE))).status).toBe(200);
		expect(publishedAsTheBot.map((event) => event.kind)).toEqual([40003]);
	});

	test("a request naming no requester may change nothing else", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));

		const response = await handler(editRequest(REQUESTER_MESSAGE));

		expect(response.status).toBe(403);
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey).toEqual([]);
		expect(signingSecretAsks).toEqual([]);
	});

	test("a key admind does not know leaves the assistant's own messages the only ones changed", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));
		admindAnswer = { status: 404 };

		const response = await handler(editRequest(REQUESTER_MESSAGE, REQUESTER));

		expect(response.status).toBe(403);
		expect(((await response.json()) as { error: string }).error).toContain("404");
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey).toEqual([]);
		expect((await handler(editRequest(BOT_MESSAGE, REQUESTER))).status).toBe(200);
		expect(publishedAsTheBot.map((event) => event.kind)).toEqual([40003]);
	});

	test("an unreachable admind is said out loud rather than passed over", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));
		admindIsReachable = false;

		const response = await handler(editRequest(REQUESTER_MESSAGE, REQUESTER));

		expect(response.status).toBe(403);
		expect(((await response.json()) as { error: string }).error).toContain("cannot reach");
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey).toEqual([]);
	});

	test("a device naming no admind may change nothing but the assistant's own", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(undefined));

		const response = await handler(editRequest(REQUESTER_MESSAGE, REQUESTER));

		expect(response.status).toBe(403);
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey).toEqual([]);
		expect(signingSecretAsks).toEqual([]);
	});
});

describe("message_delete signs as the person it acts for", () => {
	test("the requester's own message is deleted under the requester's key", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));

		const response = await handler(deleteRequest(REQUESTER_MESSAGE, REQUESTER));

		expect(response.status).toBe(200);
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey.map((event) => event.kind)).toEqual([9005]);
		expect(pubkeyFromSecret(publishedByAnotherKey[0]?.secretHex ?? "")).toBe(REQUESTER);
	});

	test("the assistant's own message is deleted by the assistant", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));

		const response = await handler(deleteRequest(BOT_MESSAGE, REQUESTER));

		expect(response.status).toBe(200);
		expect(publishedAsTheBot.map((event) => event.kind)).toEqual([9005]);
		expect(publishedByAnotherKey).toEqual([]);
	});

	test("a key that does not belong to the requester deletes nothing", async () => {
		const { adapter, publishedAsTheBot } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));
		admindAnswer = { status: 200, secretHex: IMPOSTOR_SECRET };

		const response = await handler(deleteRequest(REQUESTER_MESSAGE, REQUESTER));

		expect(response.status).toBe(403);
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey).toEqual([]);
	});
});

describe("message.search flags", () => {
	test("names what the requester wrote and what the assistant wrote", async () => {
		const { adapter, botPubkey } = withMessages();
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));

		const response = await handler(
			new Request("http://chatd/v1/platform/buzz/message.search", {
				method: "POST",
				body: JSON.stringify({ channelID: CHANNEL, queries: [], requesterPubkeyHex: REQUESTER }),
			}),
		);

		expect(response.status).toBe(200);
		const body = (await response.json()) as {
			candidates: { authorPubkeyHex: string; editable: boolean; deletable: boolean }[];
		};
		const editableByAuthor = new Map(
			body.candidates.map((candidate) => [candidate.authorPubkeyHex, candidate.editable]),
		);
		expect(editableByAuthor.get(botPubkey)).toBe(true);
		expect(editableByAuthor.get(REQUESTER)).toBe(true);
		expect(editableByAuthor.get(STRANGER)).toBe(false);
	});

	test("a channel administrator may delete a third person's message but not edit it", async () => {
		const { adapter } = withMessages([adminListEvent([REQUESTER])]);
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));

		const response = await handler(
			new Request("http://chatd/v1/platform/buzz/message.search", {
				method: "POST",
				body: JSON.stringify({ channelID: CHANNEL, queries: [], requesterPubkeyHex: REQUESTER }),
			}),
		);

		const body = (await response.json()) as {
			candidates: { authorPubkeyHex: string; editable: boolean; deletable: boolean }[];
		};
		const stranger = body.candidates.find((candidate) => candidate.authorPubkeyHex === STRANGER);
		expect(stranger?.editable).toBe(false);
		expect(stranger?.deletable).toBe(true);
	});
});

describe("a change to a message only the person who asked can read", () => {
	const PRIVATE_CONVERSATION = "0b6f4b1e-52a1-4f0e-9d53-3f3c1f6f2a10";
	const PRIVATE_MESSAGE = "9".repeat(64);

	function inAConversationTheAgentIsNotIn() {
		const { adapter, publishedAsTheBot } = withMessages();
		const privateMessage: BuzzEvent = {
			...messageEvent(PRIVATE_MESSAGE, REQUESTER),
			tags: [["h", PRIVATE_CONVERSATION]],
		};
		shownToAnotherKey = (filter) => (filter.ids?.includes(PRIVATE_MESSAGE) ? [privateMessage] : []);
		const handler = createOutboundHandler({ buzz: adapter }, configurationNaming(ADMIND_BASE_URL));
		return { handler, publishedAsTheBot };
	}

	function changeRequest(route: string, change: object): Request {
		return new Request(`http://chatd/v1/platform/buzz/${route}`, {
			method: "POST",
			body: JSON.stringify({ messageID: PRIVATE_MESSAGE, requesterPubkeyHex: REQUESTER, ...change }),
		});
	}

	test("their own call edits it, in the conversation that holds it", async () => {
		const { handler, publishedAsTheBot } = inAConversationTheAgentIsNotIn();

		const response = await handler(changeRequest("message.edit", { message: "고친 글", readAsRequester: true }));

		expect(response.status).toBe(200);
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey.map((event) => [event.kind, event.tags])).toEqual([
			[40003, [["h", PRIVATE_CONVERSATION], ["e", PRIVATE_MESSAGE]]],
		]);
		expect(pubkeyFromSecret(publishedByAnotherKey[0]?.secretHex ?? "")).toBe(REQUESTER);
	});

	test("their own call deletes it", async () => {
		const { handler, publishedAsTheBot } = inAConversationTheAgentIsNotIn();

		const response = await handler(changeRequest("message_delete", { readAsRequester: true }));

		expect(response.status).toBe(200);
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey.map((event) => event.tags)).toEqual([
			[["h", PRIVATE_CONVERSATION], ["e", PRIVATE_MESSAGE]],
		]);
	});

	test("the agent, asked on their behalf, changes nothing it cannot read", async () => {
		const { handler, publishedAsTheBot } = inAConversationTheAgentIsNotIn();

		const edited = await handler(changeRequest("message.edit", { message: "고친 글", replyTargetID: `buzz:${CHANNEL}` }));
		const deleted = await handler(changeRequest("message_delete", { replyTargetID: `buzz:${CHANNEL}` }));

		expect(edited.status).toBe(403);
		expect(deleted.status).toBe(403);
		expect(publishedAsTheBot).toEqual([]);
		expect(publishedByAnotherKey).toEqual([]);
	});
});
