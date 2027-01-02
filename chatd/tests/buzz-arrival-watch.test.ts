import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { BuzzArrivalWatch, type Arrival, type AttachmentNaming, type Change, type Typing, type Withdrawal } from "../src/personal/buzz-arrival-watch.ts";
import { EDIT_MESSAGE_KIND } from "../src/adapters/buzz/types.ts";
import {
	MalformedRequest,
	optionalLoopbackAttachmentsURL,
	optionalLoopbackTypingURL,
	optionalLoopbackWithdrawalsURL,
	parsePersonRequest,
	requireLoopbackArrivalsURL,
} from "../src/personal/parse.ts";
import type { BuzzRelayClient } from "../src/adapters/buzz/relay-client.ts";
import { RelayLoginRefused } from "../src/adapters/buzz/relay-connection.ts";
import type { BuzzEvent } from "../src/adapters/buzz/types.ts";
import { channelMessagePageOf, pubkeyFromSecret, type UserConversation } from "../src/adapters/buzz/user-session.ts";
import { personalMessageOf } from "../src/personal/personal-message.ts";
import type { HostKeys } from "../src/event-tags.ts";
import { publisherClockAllowanceSeconds } from "../src/adapters/buzz/publisher-clock.ts";

const aliceSecret = "1".repeat(64);
const bobSecret = "2".repeat(64);
const arrivalsURL = "http://127.0.0.1:18091/arrived";
const typingURL = "http://127.0.0.1:18091/typing";
const withdrawalsURL = "http://127.0.0.1:18091/withdrawn";
const attachmentsURL = "http://127.0.0.1:18091/attachments";
const changesURL = "http://127.0.0.1:18091/changed";
const startedAt = 1_800_000_000_000;

type FakeRelay = BuzzRelayClient & {
	subscriptions: { filters: object[]; onEvent: (event: BuzzEvent) => void }[];
	connections: number;
	disconnected: boolean;
};

function fakeRelay(): FakeRelay {
	const relay: FakeRelay = {
		pubkeyHex: "",
		subscriptions: [],
		connections: 0,
		disconnected: false,
		connect: async () => {
			relay.connections += 1;
		},
		connectUnlessRestricted: async () => {
			relay.connections += 1;
		},
		disconnect: () => {
			relay.disconnected = true;
		},
		subscribe: (filters, onEvent) => {
			relay.subscriptions.push({ filters, onEvent });
		},
		query: async () => [],
		queryComplete: async () => ({ events: [], complete: true }),
		publish: async () => {
			throw new Error("a watcher never publishes");
		},
		publishForAcknowledgement: async () => {
			throw new Error("a watcher never publishes");
		},
	};
	return relay;
}

function conversation(channelID: string, participants: string[]): UserConversation {
	return { channelID, name: "", isDM: true, isPrivate: true, participantPubkeyHexes: participants };
}

function group(channelID: string, participants: string[]): UserConversation {
	return { ...conversation(channelID, participants), isDM: false };
}

function message(id: string, channelID: string, author: string, createdAtMilliseconds: number): BuzzEvent {
	return {
		id,
		pubkey: author,
		created_at: Math.floor(createdAtMilliseconds / 1000),
		kind: 9,
		tags: [["h", channelID]],
		content: `hello from ${author}`,
		sig: "",
	};
}

function typing(id: string, channelID: string, author: string, createdAtMilliseconds: number): BuzzEvent {
	return { ...message(id, channelID, author, createdAtMilliseconds), kind: 20002, content: "" };
}

function deletion(id: string, channelID: string, author: string, messageID: string, createdAtMilliseconds: number): BuzzEvent {
	return { ...message(id, channelID, author, createdAtMilliseconds), kind: 9005, content: "", tags: [["h", channelID], ["e", messageID]] };
}

function openedRelay(relays: Map<string, FakeRelay>, secret: string): FakeRelay {
	const relay = relays.get(secret);
	if (!relay) throw new Error("the watch opens a relay for the person it watches");
	return relay;
}

function deliverTo(relay: FakeRelay, channelID: string, event: BuzzEvent): void {
	for (const subscription of relay.subscriptions) {
		const [filter] = subscription.filters as { "#h"?: string[] }[];
		if (filter?.["#h"]?.includes(channelID)) subscription.onEvent(event);
	}
}

function harness(
	conversationsBySecret: Map<string, UserConversation[]>,
	listing: () => Promise<void> = async () => {},
	hostKeys?: HostKeys,
) {
	const relays = new Map<string, FakeRelay>();
	const told: Arrival[] = [];
	const typed: Typing[] = [];
	const withdrawn: Withdrawal[] = [];
	const named: AttachmentNaming[] = [];
	const changed: Change[] = [];
	let now = startedAt;
	const watch = new BuzzArrivalWatch({
		openRelay: (secret) => {
			const relay = fakeRelay();
			relays.set(secret, relay);
			return relay;
		},
		listConversations: async (secret) => {
			await listing();
			return conversationsBySecret.get(secret) ?? [];
		},
		tell: async (_url, arrival) => {
			told.push(arrival);
		},
		tellTyping: async (_url, typing) => {
			typed.push(typing);
		},
		tellWithdrawal: async (_url, withdrawal) => {
			withdrawn.push(withdrawal);
		},
		tellAttachments: async (_url, naming) => {
			named.push(naming);
		},
		tellChange: async (_url, change) => {
			changed.push(change);
		},
		now: () => now,
		hostKeys,
	});
	return {
		watch,
		relays,
		told,
		typed,
		withdrawn,
		named,
		changed,
		advance: (milliseconds: number) => {
			now += milliseconds;
		},
		now: () => now,
	};
}

describe("watching a person's conversations for arriving messages", () => {
	test("tells a message once even when every participant's watcher sees it", async () => {
		const dm = conversation("dm-1", ["alice", "bob"]);
		const { watch, relays, told, now } = harness(
			new Map([
				[aliceSecret, [dm]],
				[bobSecret, [dm]],
			]),
		);
		await watch.watch(aliceSecret, arrivalsURL);
		await watch.watch(bobSecret, arrivalsURL);

		const sent = message("m-1", "dm-1", "alice", now());
		deliverTo(relays.get(aliceSecret)!, "dm-1", sent);
		deliverTo(relays.get(bobSecret)!, "dm-1", sent);
		deliverTo(relays.get(bobSecret)!, "dm-1", sent);

		expect(told).toEqual([
			{
				conversationID: "dm-1",
				conversationKind: "dm",
				messageID: "m-1",
				authorExternalID: "alice",
				recipientExternalIDs: ["alice", "bob"],
				preview: "hello from alice",
				attachmentKinds: [],
				pictureDigest: "",
				pictureContentType: "",
				message: {
					id: "m-1",
					conversationID: "dm-1",
					authorExternalID: "alice",
					body: "hello from alice",
					postedAt: new Date(sent.created_at * 1000).toISOString(),
					mentions: { externalIDs: [], isEveryone: false },
					reactions: [],
					attachments: [],
				},
			},
		]);
	});

	test("an arriving message carries itself as the conversation's list reads it", async () => {
		const { watch, relays, told, now } = harness(new Map([[aliceSecret, [conversation("channel-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL);
		const photoURL = "https://relay.example.com/media/aaaa.jpg";
		const sent: BuzzEvent = {
			...message("m-2", "channel-1", "alice", now()),
			content: `@bob see this\n![IMG_0001.jpg](${photoURL})`,
			tags: [
				["h", "channel-1"],
				["p", "bob"],
				["e", "root-1", "", "root"],
				["imeta", `url ${photoURL}`, "m image/jpeg", "size 2048", "x digest-1"],
			],
		};
		deliverTo(openedRelay(relays, aliceSecret), "channel-1", sent);

		const listed = await channelMessagePageOf({ query: async (filter: { kinds?: number[] }) => (filter.kinds?.includes(9) ? [sent] : []) }, "channel-1", 50);
		expect(told.map((arrival) => arrival.message)).toEqual(listed.messages.map((one) => personalMessageOf(one)));
		expect(told[0]?.message?.attachments).toHaveLength(1);
		expect(told[0]?.message?.parentID).toBe("root-1");
	});

	test("an arriving message carries itself as the browser's copy in fixtures/carried-arrival-message.json reads it", async () => {
		const { watch, relays, told, now } = harness(
			new Map([[aliceSecret, [conversation("channel-1", ["author-sample", "mentioned-sample"])]]]),
		);
		await watch.watch(aliceSecret, arrivalsURL);
		const minutesURL = "https://relay.example.com/media/cccc.pdf";
		const sent: BuzzEvent = {
			...message("m-carried", "channel-1", "author-sample", now()),
			content: `@박예시 회의록 확인 부탁드립니다\n[minutes.pdf](${minutesURL})`,
			tags: [
				["h", "channel-1"],
				["p", "mentioned-sample"],
				["e", "root-1", "", "root"],
				["imeta", `url ${minutesURL}`, "m application/pdf", "size 4096", "x digest-minutes", "filename minutes.pdf"],
			],
		};
		deliverTo(openedRelay(relays, aliceSecret), "channel-1", sent);

		const carried: unknown = JSON.parse(readFileSync(`${import.meta.dir}/fixtures/carried-arrival-message.json`, "utf8"));
		expect(told.map((arrival): unknown => arrival.message)).toEqual([carried]);
	});

	test("a message carrying files is previewed by its words and the kinds of file, never their addresses", async () => {
		const { watch, relays, told, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL);
		const photoURL = "https://relay.example.com/media/aaaa.jpg";
		const clipURL = "https://relay.example.com/media/bbbb.mp4";
		const reportURL = "https://relay.example.com/media/cccc.pdf";
		const sent: BuzzEvent = {
			...message("m-1", "dm-1", "alice", now()),
			content: `the minutes, see https://example.com/agenda\n![IMG_0001.jpg](${photoURL})\n![clip.mp4](${clipURL})\n[minutes.pdf](${reportURL})`,
			tags: [
				["h", "dm-1"],
				["imeta", `url ${photoURL}`, "m image/jpeg"],
				["imeta", `url ${clipURL}`, "m video/mp4"],
				["imeta", `url ${reportURL}`, "m application/pdf"],
			],
		};
		deliverTo(relays.get(aliceSecret)!, "dm-1", sent);

		expect(told.map(({ preview, attachmentKinds }) => ({ preview, attachmentKinds }))).toEqual([
			{ preview: "the minutes, see https://example.com/agenda", attachmentKinds: ["image", "video", "file"] },
		]);
	});

	test("an arriving message says whether its conversation is a direct message or a group", async () => {
		const { watch, relays, told, now } = harness(
			new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"]), group("group-1", ["alice", "bob", "carol"])]]]),
		);
		await watch.watch(aliceSecret, arrivalsURL);
		const relay = openedRelay(relays, aliceSecret);

		deliverTo(relay, "dm-1", message("m-dm", "dm-1", "bob", now()));
		deliverTo(relay, "group-1", message("m-group", "group-1", "bob", now()));

		expect(told.map((arrival) => [arrival.messageID, arrival.conversationKind])).toEqual([
			["m-dm", "dm"],
			["m-group", "group"],
		]);
	});

	test("an arriving message says when the company's agent wrote it, by the agent's own key", async () => {
		const { watch, relays, told, now } = harness(
			new Map([[aliceSecret, [conversation("dm-agent", ["alice", "agent-key"]), conversation("dm-1", ["alice", "bob"])]]]),
			async () => {},
			{ agentPubkeyHex: "agent-key" },
		);
		await watch.watch(aliceSecret, arrivalsURL);
		const relay = openedRelay(relays, aliceSecret);

		deliverTo(relay, "dm-agent", message("m-agent", "dm-agent", "agent-key", now()));
		deliverTo(relay, "dm-1", message("m-person", "dm-1", "bob", now()));

		expect(told.map((arrival) => [arrival.messageID, arrival.authorIsTheAgent])).toEqual([
			["m-agent", true],
			["m-person", undefined],
		]);
		expect(told[1]).not.toHaveProperty("authorIsTheAgent");
	});

	test("a message a webhook wrote arrives under the webhook's name", async () => {
		const { watch, relays, told, now } = harness(new Map([[aliceSecret, [group("channel-1", ["alice", "agent"])]]]), undefined, { agentPubkeyHex: "agent", webhookPubkeyHex: "webhooks" });
		await watch.watch(aliceSecret, arrivalsURL);
		const posted = (id: string, author: string): BuzzEvent => {
			const event = message(id, "channel-1", author, now());
			return { ...event, tags: [...event.tags, ["webhook", "배포 알림"]] };
		};

		deliverTo(openedRelay(relays, aliceSecret), "channel-1", posted("m-webhook", "webhooks"));
		deliverTo(openedRelay(relays, aliceSecret), "channel-1", posted("m-forged", "bob"));

		expect(told[0]).toMatchObject({ messageID: "m-webhook", authorName: "배포 알림", message: { webhook: { name: "배포 알림" } } });
		expect(told[0]).not.toHaveProperty("authorIsTheAgent");
		expect(told[1]).not.toHaveProperty("authorName");
		expect(told[1]?.message).not.toHaveProperty("webhook");
	});

	test("an edit tells the people it calls on again, under the message it changed", async () => {
		const room = group("channel-1", ["alice", "bob", "carol"]);
		const { watch, relays, told, now } = harness(new Map([[aliceSecret, [room]]]));
		await watch.watch(aliceSecret, arrivalsURL);
		const edit: BuzzEvent = {
			...message("edit-1", "channel-1", "alice", now()),
			kind: 40003,
			content: "@bob 확인 부탁드립니다",
			tags: [["h", "channel-1"], ["e", "m-1"], ["p", "bob"]],
		};
		deliverTo(relays.get(aliceSecret)!, "channel-1", edit);
		deliverTo(relays.get(aliceSecret)!, "channel-1", edit);

		expect(told).toEqual([
			{
				conversationID: "channel-1",
				conversationKind: "group",
				messageID: "m-1",
				authorExternalID: "alice",
				recipientExternalIDs: ["bob"],
				preview: "@bob 확인 부탁드립니다",
				attachmentKinds: [],
				pictureDigest: "",
				pictureContentType: "",
			},
		]);
	});

	test("an edit calling on everyone tells everyone in the conversation, and an edit calling on nobody tells no one", async () => {
		const room = conversation("channel-1", ["alice", "bob", "carol"]);
		const { watch, relays, told, now } = harness(new Map([[aliceSecret, [room]]]));
		await watch.watch(aliceSecret, arrivalsURL);
		const edit = (id: string, tags: string[][]): BuzzEvent => ({
			...message(id, "channel-1", "alice", now()),
			kind: 40003,
			tags: [["h", "channel-1"], ["e", "m-1"], ...tags],
		});
		deliverTo(relays.get(aliceSecret)!, "channel-1", edit("edit-1", []));
		deliverTo(relays.get(aliceSecret)!, "channel-1", edit("edit-2", [["mention", "everyone"]]));

		expect(told.map((arrival) => arrival.recipientExternalIDs)).toEqual([["alice", "bob", "carol"]]);
	});

	test("renewing a watch keeps one connection and does not subscribe a channel twice", async () => {
		const { watch, relays } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL);
		await watch.watch(aliceSecret, arrivalsURL);

		const relay = relays.get(aliceSecret)!;
		expect(relay.connections).toBe(1);
		const channelSubscriptions = relay.subscriptions.filter((one) =>
			(one.filters as { "#h"?: string[] }[])[0]?.["#h"],
		);
		expect(channelSubscriptions).toHaveLength(1);
	});

	test("every conversation a person is in shares one subscription", async () => {
		const { watch, relays } = harness(
			new Map([
				[
					aliceSecret,
					[conversation("dm-1", ["alice", "bob"]), conversation("dm-2", ["alice", "carol"]), conversation("group-1", ["alice", "bob", "carol"])],
				],
			]),
		);
		await watch.watch(aliceSecret, arrivalsURL);

		const channelFilters = relays
			.get(aliceSecret)!
			.subscriptions.map((one) => (one.filters as { "#h"?: string[] }[])[0]?.["#h"])
			.filter((channelIDs) => channelIDs !== undefined);
		expect(channelFilters).toEqual([["dm-1", "dm-2", "group-1"]]);
	});

	test("a conversation joined later is followed from the previous listing less the publishers' clock allowance, so its first message is not missed", async () => {
		const conversations = new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]);
		const { watch, relays, told, advance, now } = harness(conversations);
		await watch.watch(aliceSecret, arrivalsURL);
		const firstListing = Math.floor(now() / 1000);

		advance(60_000);
		const openedBetweenListings = message("m-2", "dm-2", "carol", now());
		advance(60_000);
		conversations.set(aliceSecret, [conversation("dm-1", ["alice", "bob"]), conversation("dm-2", ["alice", "carol"])]);
		await watch.watch(aliceSecret, arrivalsURL);

		const relay = relays.get(aliceSecret)!;
		const joined = relay.subscriptions.find((one) => (one.filters as { "#h"?: string[] }[])[0]?.["#h"]?.includes("dm-2"));
		expect((joined?.filters[0] as { since: number }).since).toBe(firstListing - publisherClockAllowanceSeconds);
		deliverTo(relay, "dm-2", openedBetweenListings);
		expect(told.map((arrival) => arrival.messageID)).toEqual(["m-2"]);
	});

	test("a conversation the person has left is not told, and rejoining it does not subscribe again", async () => {
		const conversations = new Map([[aliceSecret, [conversation("group-1", ["alice", "bob"])]]]);
		const { watch, relays, told, now } = harness(conversations);
		await watch.watch(aliceSecret, arrivalsURL);
		const relay = relays.get(aliceSecret)!;

		conversations.set(aliceSecret, []);
		await watch.watch(aliceSecret, arrivalsURL);
		deliverTo(relay, "group-1", message("m-after-leaving", "group-1", "bob", now()));
		expect(told).toHaveLength(0);

		conversations.set(aliceSecret, [conversation("group-1", ["alice", "bob", "carol"])]);
		await watch.watch(aliceSecret, arrivalsURL);
		deliverTo(relay, "group-1", message("m-after-rejoining", "group-1", "bob", now()));

		const channelSubscriptions = relay.subscriptions.filter((one) => (one.filters as { "#h"?: string[] }[])[0]?.["#h"]);
		expect(channelSubscriptions).toHaveLength(1);
		expect(told.map((arrival) => [arrival.messageID, arrival.recipientExternalIDs])).toEqual([
			["m-after-rejoining", ["alice", "bob", "carol"]],
		]);
	});

	test("a message replayed long after it was posted is not told", async () => {
		const { watch, relays, told, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL);

		deliverTo(relays.get(aliceSecret)!, "dm-1", message("m-old", "dm-1", "bob", now() - 60 * 60_000));

		expect(told).toHaveLength(0);
	});

	test("a watch nobody renews is closed when another is renewed", async () => {
		const { watch, relays, advance } = harness(
			new Map([
				[aliceSecret, [conversation("dm-1", ["alice", "bob"])]],
				[bobSecret, [conversation("dm-1", ["alice", "bob"])]],
			]),
		);
		await watch.watch(aliceSecret, arrivalsURL);
		advance(11 * 60_000);
		await watch.watch(bobSecret, arrivalsURL);

		expect(relays.get(aliceSecret)!.disconnected).toBe(true);
		expect(watch.watchedCount()).toBe(1);
	});

	test("a key the relay refuses is answered as refused and its watch is closed, so a fresh key gets a fresh one", async () => {
		const refusing = fakeRelay();
		refusing.connectUnlessRestricted = async () => {
			throw new RelayLoginRefused("ws://relay", "restricted: not a relay member");
		};
		const watch = new BuzzArrivalWatch({
			openRelay: () => refusing,
			listConversations: async () => [],
			tell: async () => {},
			tellTyping: async () => {},
			tellWithdrawal: async () => {},
			tellAttachments: async () => {},
			tellChange: async () => {},
			now: () => startedAt,
		});

		await expect(watch.watch(aliceSecret, arrivalsURL)).rejects.toBeInstanceOf(RelayLoginRefused);

		expect(refusing.disconnected).toBe(true);
		expect(watch.watchedCount()).toBe(0);
	});
});

describe("where arrivals are told", () => {
	const actor = { kind: "buzz-secret", secret: aliceSecret };

	test("is the relay on this machine", () => {
		expect(requireLoopbackArrivalsURL(parsePersonRequest({ actor, arrivalsURL }))).toBe(arrivalsURL);
	});

	test("is never an address off this machine", () => {
		for (const offered of ["http://relay.example.com/arrived", "https://127.0.0.1/arrived", "not a url"]) {
			expect(() => requireLoopbackArrivalsURL(parsePersonRequest({ actor, arrivalsURL: offered }))).toThrow(MalformedRequest);
		}
	});
});

describe("watching a person's conversations for someone typing", () => {
	test("tells typing once, to everyone in the conversation, and never as a message", async () => {
		const dm = conversation("dm-1", ["alice", "bob"]);
		const { watch, relays, told, typed, now } = harness(
			new Map([
				[aliceSecret, [dm]],
				[bobSecret, [dm]],
			]),
		);
		await watch.watch(aliceSecret, arrivalsURL, typingURL);
		await watch.watch(bobSecret, arrivalsURL, typingURL);

		const heard = typing("t-1", "dm-1", "alice", now());
		deliverTo(relays.get(aliceSecret)!, "dm-1", heard);
		deliverTo(relays.get(bobSecret)!, "dm-1", heard);

		expect(typed).toEqual([
			{ conversationID: "dm-1", authorExternalID: "alice", recipientExternalIDs: ["alice", "bob"] },
		]);
		expect(told).toEqual([]);
	});

	test("a conversation opened after the watch started is followed when the relay says the person was added, so its first typing is told", async () => {
		const conversations = new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]);
		const { watch, relays, typed, now } = harness(conversations);
		await watch.watch(aliceSecret, arrivalsURL, typingURL);
		const relay = relays.get(aliceSecret)!;

		conversations.set(aliceSecret, [conversation("dm-1", ["alice", "bob"]), conversation("dm-2", ["alice", "agent"])]);
		const [membership] = relay.subscriptions.filter(({ filters }) =>
			(filters as { kinds?: number[] }[])[0]?.kinds?.includes(44100),
		);
		membership!.onEvent({ ...message("added-1", "dm-2", "relay", now()), kind: 44100, tags: [["p", "alice"], ["h", "dm-2"]] });
		await Bun.sleep(0);
		deliverTo(relay, "dm-2", typing("t-1", "dm-2", "agent", now()));

		expect(typed).toEqual([{ conversationID: "dm-2", authorExternalID: "agent", recipientExternalIDs: ["alice", "agent"] }]);
	});

	test("a person removed from a conversation is not told of the message sent after the relay says so", async () => {
		const conversations = new Map([[aliceSecret, [conversation("ch-1", ["alice", "bob", "carol"])]]]);
		const { watch, relays, told, now } = harness(conversations);
		await watch.watch(aliceSecret, arrivalsURL, typingURL);
		const relay = relays.get(aliceSecret);
		if (!relay) throw new Error("the watch opens a relay");

		conversations.set(aliceSecret, [conversation("ch-1", ["alice", "bob"])]);
		deliverTo(relay, "ch-1", { ...message("removed-1", "ch-1", "relay", now()), kind: 40099, content: "" });
		await Bun.sleep(0);
		deliverTo(relay, "ch-1", message("m-1", "ch-1", "bob", now()));

		expect(told.map((arrival) => arrival.recipientExternalIDs)).toEqual([["alice", "bob"]]);
	});

	test("every watch that follows a conversation forgets a removed person, whichever of them hears the message after", async () => {
		const conversations = new Map([
			[aliceSecret, [conversation("ch-1", ["alice", "bob", "carol"])]],
			[bobSecret, [conversation("ch-1", ["alice", "bob", "carol"])]],
		]);
		const { watch, relays, told, now } = harness(conversations);
		await watch.watch(aliceSecret, arrivalsURL, typingURL);
		await watch.watch(bobSecret, arrivalsURL, typingURL);
		const aliceRelay = relays.get(aliceSecret);
		const bobRelay = relays.get(bobSecret);
		if (!aliceRelay || !bobRelay) throw new Error("both watches open a relay");

		conversations.set(aliceSecret, [conversation("ch-1", ["alice", "bob"])]);
		conversations.set(bobSecret, [conversation("ch-1", ["alice", "bob"])]);
		const removal = { ...message("removed-1", "ch-1", "relay", now()), kind: 40099, content: "" };
		deliverTo(aliceRelay, "ch-1", removal);
		deliverTo(bobRelay, "ch-1", removal);
		await Bun.sleep(0);
		deliverTo(bobRelay, "ch-1", message("m-1", "ch-1", "alice", now()));

		expect(told.map((arrival) => arrival.recipientExternalIDs)).toEqual([["alice", "bob"]]);
	});

	test("a message sent while the conversations are read again is told without its body, so no removed person sees it", async () => {
		const conversations = new Map([[aliceSecret, [conversation("ch-1", ["alice", "bob", "carol"])]]]);
		let finishListing = () => {};
		let isListingHeld = false;
		const { watch, relays, told, now } = harness(conversations, () =>
			isListingHeld
				? new Promise<void>((resolve) => {
						finishListing = resolve;
					})
				: Promise.resolve(),
		);
		await watch.watch(aliceSecret, arrivalsURL, typingURL);
		const relay = openedRelay(relays, aliceSecret);

		isListingHeld = true;
		conversations.set(aliceSecret, [conversation("ch-1", ["alice", "bob"])]);
		deliverTo(relay, "ch-1", { ...message("removed-1", "ch-1", "relay", now()), kind: 40099, content: "" });
		deliverTo(relay, "ch-1", message("m-during", "ch-1", "bob", now()));
		finishListing();
		await Bun.sleep(0);
		deliverTo(relay, "ch-1", message("m-after", "ch-1", "bob", now()));

		expect(told.map((arrival) => [arrival.messageID, arrival.message === undefined])).toEqual([
			["m-during", true],
			["m-after", false],
		]);
	});

	test("a reading of the conversations that started before a removal and finishes last does not bring the removed person back", async () => {
		const conversations = new Map([[aliceSecret, [conversation("ch-1", ["alice", "bob", "carol"])]]]);
		const heldListings: { finish: () => void; conversations: UserConversation[] }[] = [];
		let isListingHeld = false;
		const { watch, relays, told, now } = harness(
			conversations,
			() =>
				isListingHeld
					? new Promise<void>((resolve) => {
							heldListings.push({ finish: resolve, conversations: conversations.get(aliceSecret) ?? [] });
						})
					: Promise.resolve(),
		);
		await watch.watch(aliceSecret, arrivalsURL, typingURL);
		const relay = openedRelay(relays, aliceSecret);

		isListingHeld = true;
		const renewal = watch.watch(aliceSecret, arrivalsURL, typingURL);
		await Bun.sleep(0);
		conversations.set(aliceSecret, [conversation("ch-1", ["alice", "bob"])]);
		deliverTo(relay, "ch-1", { ...message("removed-1", "ch-1", "relay", now()), kind: 40099, content: "" });
		const [before, after] = heldListings;
		if (!before || !after) throw new Error("the renewal and the removal each read the conversations");
		conversations.set(aliceSecret, after.conversations);
		after.finish();
		await Bun.sleep(0);
		conversations.set(aliceSecret, before.conversations);
		before.finish();
		await renewal;
		deliverTo(relay, "ch-1", message("m-after", "ch-1", "bob", now()));

		expect(told.map((arrival) => arrival.recipientExternalIDs)).toEqual([["alice", "bob"]]);
	});

	test("a system message older than an arrival is told does not read the conversations again", async () => {
		const conversations = new Map([[aliceSecret, [conversation("ch-1", ["alice", "bob", "carol"])]]]);
		const { watch, relays, told, now } = harness(conversations);
		await watch.watch(aliceSecret, arrivalsURL, typingURL);
		const relay = openedRelay(relays, aliceSecret);

		conversations.set(aliceSecret, [conversation("ch-1", ["alice", "bob"])]);
		deliverTo(relay, "ch-1", { ...message("old-1", "ch-1", "relay", now() - 11 * 60_000), kind: 40099, content: "" });
		await Bun.sleep(0);
		deliverTo(relay, "ch-1", message("m-1", "ch-1", "bob", now()));

		expect(told.map((arrival) => arrival.recipientExternalIDs)).toEqual([["alice", "bob", "carol"]]);
	});

	test("typing older than the indicator lasts is not told", async () => {
		const { watch, relays, typed, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL, typingURL);

		deliverTo(relays.get(aliceSecret)!, "dm-1", typing("t-1", "dm-1", "bob", now() - 9_000));

		expect(typed).toEqual([]);
	});

	test("typing inside a thread is told with the thread it is in", async () => {
		const { watch, relays, typed, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL, typingURL);

		const inThread = typing("t-1", "dm-1", "bob", now());
		deliverTo(relays.get(aliceSecret)!, "dm-1", {
			...inThread,
			tags: [...inThread.tags, ["e", "root-1", "", "root"], ["e", "root-1", "", "reply"]],
		});

		expect(typed).toEqual([
			{ conversationID: "dm-1", threadRootID: "root-1", authorExternalID: "bob", recipientExternalIDs: ["alice", "bob"] },
		]);
	});

	test("a relay that names nowhere to tell typing is not asked to watch for it", async () => {
		const { watch, relays, typed, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL);

		const [subscription] = relays.get(aliceSecret)!.subscriptions.filter(({ filters }) =>
			(filters as { "#h"?: string[] }[])[0]?.["#h"]?.includes("dm-1"),
		);
		expect((subscription!.filters as { kinds: number[] }[])[0]!.kinds).toEqual([9, 40003, 40099]);
		deliverTo(relays.get(aliceSecret)!, "dm-1", typing("t-1", "dm-1", "bob", now()));
		expect(typed).toEqual([]);
	});
});

describe("where typing is told", () => {
	const actor = { kind: "buzz-secret", secret: aliceSecret };

	test("is the relay on this machine, when the relay names a place", () => {
		expect(optionalLoopbackTypingURL(parsePersonRequest({ actor, typingURL }))).toBe(typingURL);
		expect(optionalLoopbackTypingURL(parsePersonRequest({ actor }))).toBeUndefined();
	});

	test("is never an address off this machine", () => {
		expect(() =>
			optionalLoopbackTypingURL(parsePersonRequest({ actor, typingURL: "http://relay.example.com/typing" })),
		).toThrow(MalformedRequest);
	});
});

describe("watching a person's conversations for a message taken back", () => {
	test("tells a deleted message once, to everyone in the conversation", async () => {
		const dm = conversation("dm-1", ["alice", "bob"]);
		const { watch, relays, withdrawn, told, now } = harness(
			new Map([
				[aliceSecret, [dm]],
				[bobSecret, [dm]],
			]),
		);
		await watch.watch(aliceSecret, arrivalsURL, typingURL, withdrawalsURL);
		await watch.watch(bobSecret, arrivalsURL, typingURL, withdrawalsURL);

		const heard = deletion("d-1", "dm-1", "alice", "m-1", now());
		deliverTo(relays.get(aliceSecret)!, "dm-1", heard);
		deliverTo(relays.get(bobSecret)!, "dm-1", heard);

		expect(withdrawn).toEqual([
			{ conversationID: "dm-1", messageID: "m-1", authorExternalID: "alice", recipientExternalIDs: ["alice", "bob"] },
		]);
		expect(told).toEqual([]);
	});

	test("a reaction taken back is not told as a message taken back", async () => {
		const { watch, relays, withdrawn, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL, typingURL, withdrawalsURL);

		const removal = deletion("d-1", "dm-1", "bob", "reaction-1", now());
		deliverTo(relays.get(aliceSecret)!, "dm-1", { ...removal, tags: [...removal.tags, ["k", "7"]] });

		expect(withdrawn).toEqual([]);
	});

	test("a deletion older than the watch keeps is not told", async () => {
		const { watch, relays, withdrawn, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL, typingURL, withdrawalsURL);

		deliverTo(relays.get(aliceSecret)!, "dm-1", deletion("d-1", "dm-1", "bob", "m-1", now() - 11 * 60_000));

		expect(withdrawn).toEqual([]);
	});

	test("a relay that names nowhere to tell deletions is not asked to watch for them", async () => {
		const { watch, relays, withdrawn, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL, typingURL);

		const [subscription] = relays.get(aliceSecret)!.subscriptions.filter(({ filters }) =>
			(filters as { "#h"?: string[] }[])[0]?.["#h"]?.includes("dm-1"),
		);
		expect((subscription!.filters as { kinds: number[] }[])[0]!.kinds).toEqual([9, 40003, 40099, 20002]);
		deliverTo(relays.get(aliceSecret)!, "dm-1", deletion("d-1", "dm-1", "bob", "m-1", now()));
		expect(withdrawn).toEqual([]);
	});
});

describe("where a deletion is told", () => {
	const actor = { kind: "buzz-secret", secret: aliceSecret };

	test("is the relay on this machine, when the relay names a place", () => {
		expect(optionalLoopbackWithdrawalsURL(parsePersonRequest({ actor, withdrawalsURL }))).toBe(withdrawalsURL);
		expect(optionalLoopbackWithdrawalsURL(parsePersonRequest({ actor }))).toBeUndefined();
	});

	test("is never an address off this machine", () => {
		expect(() =>
			optionalLoopbackWithdrawalsURL(parsePersonRequest({ actor, withdrawalsURL: "http://relay.example.com/withdrawn" })),
		).toThrow(MalformedRequest);
	});
});

const firstFile = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
const secondFile = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

function carrying(event: BuzzEvent, digests: string[]): BuzzEvent {
	const files = digests.map((digest) => ["imeta", `url https://relay.example.test/media/${digest}.png`, "m image/png", "x not-the-blob-digest"]);
	return { ...event, tags: [...event.tags, ...files] };
}

function edit(id: string, channelID: string, author: string, messageID: string, digests: string[], createdAtMilliseconds: number): BuzzEvent {
	const edited = { ...message(id, channelID, author, createdAtMilliseconds), kind: EDIT_MESSAGE_KIND, tags: [["h", channelID], ["e", messageID]] };
	return carrying(edited, digests);
}

describe("telling the relay which files a message names", () => {
	function watchingOneDM() {
		const watched = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		return watched;
	}

	test("a posted message names the blobs its files are stored as, once whoever's watcher hears it", async () => {
		const dm = conversation("dm-1", ["alice", "bob"]);
		const { watch, relays, named, now } = harness(new Map([[aliceSecret, [dm]], [bobSecret, [dm]]]));
		await watch.watch(aliceSecret, arrivalsURL, typingURL, withdrawalsURL, attachmentsURL);
		await watch.watch(bobSecret, arrivalsURL, typingURL, withdrawalsURL, attachmentsURL);
		const sent = carrying(message("m-1", "dm-1", "alice", now()), [firstFile, secondFile]);
		deliverTo(relays.get(aliceSecret)!, "dm-1", sent);
		deliverTo(relays.get(bobSecret)!, "dm-1", sent);
		expect(named).toEqual([{ conversationID: "dm-1", messageID: "m-1", digests: [firstFile, secondFile] }]);
	});

	test("a message without files names nothing", async () => {
		const { watch, relays, named, now } = watchingOneDM();
		await watch.watch(aliceSecret, arrivalsURL, typingURL, withdrawalsURL, attachmentsURL);
		deliverTo(relays.get(aliceSecret)!, "dm-1", message("m-1", "dm-1", "alice", now()));
		expect(named).toEqual([]);
	});

	test("an edit that drops a file names what is left, though it mentions nobody and notifies nobody", async () => {
		const { watch, relays, named, told, now } = watchingOneDM();
		await watch.watch(aliceSecret, arrivalsURL, typingURL, withdrawalsURL, attachmentsURL);
		deliverTo(relays.get(aliceSecret)!, "dm-1", edit("e-1", "dm-1", "alice", "m-1", [secondFile], now()));
		deliverTo(relays.get(aliceSecret)!, "dm-1", edit("e-2", "dm-1", "alice", "m-1", [], now()));
		await Bun.sleep(0);
		expect(told).toEqual([]);
		expect(named).toEqual([
			{ conversationID: "dm-1", messageID: "m-1", digests: [secondFile] },
			{ conversationID: "dm-1", messageID: "m-1", digests: [] }
		]);
	});

	test("an older message heard after its edit does not take back the file the edit added", async () => {
		const { watch, relays, named, now } = watchingOneDM();
		await watch.watch(aliceSecret, arrivalsURL, typingURL, withdrawalsURL, attachmentsURL);
		const relay = openedRelay(relays, aliceSecret);
		const posted = carrying(message("m-1", "dm-1", "alice", now() - 2_000), [firstFile]);
		deliverTo(relay, "dm-1", edit("e-1", "dm-1", "alice", "m-1", [firstFile, secondFile], now()));
		deliverTo(relay, "dm-1", posted);
		await Bun.sleep(0);
		expect(named).toEqual([{ conversationID: "dm-1", messageID: "m-1", digests: [firstFile, secondFile] }]);
	});

	test("what one message names reaches the relay in the order it was heard, however slowly the relay answers", async () => {
		const relay = fakeRelay();
		const relayAnswered: AttachmentNaming[] = [];
		const firstAnswer = Promise.withResolvers<void>();
		const answers = [firstAnswer.promise, Promise.resolve()];
		const watch = new BuzzArrivalWatch({
			openRelay: () => relay,
			listConversations: async () => [conversation("dm-1", ["alice", "bob"])],
			tell: async () => {},
			tellTyping: async () => {},
			tellWithdrawal: async () => {},
			tellChange: async () => {},
			tellAttachments: async (_url, naming) => {
				await answers.shift();
				relayAnswered.push(naming);
			},
			now: () => startedAt,
		});
		await watch.watch(aliceSecret, arrivalsURL, typingURL, withdrawalsURL, attachmentsURL);
		deliverTo(relay, "dm-1", carrying(message("m-1", "dm-1", "alice", startedAt), [firstFile]));
		deliverTo(relay, "dm-1", deletion("d-1", "dm-1", "alice", "m-1", startedAt));
		await Bun.sleep(0);
		expect(relayAnswered).toEqual([]);
		firstAnswer.resolve();
		await Bun.sleep(0);
		expect(relayAnswered.map((naming) => naming.digests)).toEqual([[firstFile], []]);
	});

	test("a deleted message names nothing, and a taken-back reaction is no message", async () => {
		const { watch, relays, named, now } = watchingOneDM();
		await watch.watch(aliceSecret, arrivalsURL, typingURL, withdrawalsURL, attachmentsURL);
		deliverTo(relays.get(aliceSecret)!, "dm-1", deletion("d-1", "dm-1", "alice", "m-1", now()));
		const reactionTakenBack = { ...deletion("d-2", "dm-1", "alice", "r-1", now()), tags: [["h", "dm-1"], ["e", "r-1"], ["k", "7"]] };
		deliverTo(relays.get(aliceSecret)!, "dm-1", reactionTakenBack);
		expect(named).toEqual([{ conversationID: "dm-1", messageID: "m-1", digests: [] }]);
	});

	test("a relay that names no place to tell is told nothing, and sees no deletion it did not ask for", async () => {
		const { watch, relays, named, now } = watchingOneDM();
		await watch.watch(aliceSecret, arrivalsURL);
		const subscriptions = relays.get(aliceSecret)!.subscriptions;
		expect(JSON.stringify(subscriptions.at(-1)?.filters)).not.toContain("9005");
		deliverTo(relays.get(aliceSecret)!, "dm-1", carrying(message("m-1", "dm-1", "alice", now()), [firstFile]));
		expect(named).toEqual([]);
	});

	test("takes only a loopback address to tell", () => {
		const actor = { kind: "nostr", secret: aliceSecret };
		expect(optionalLoopbackAttachmentsURL(parsePersonRequest({ actor, attachmentsURL }))).toBe(attachmentsURL);
		expect(() => optionalLoopbackAttachmentsURL(parsePersonRequest({ actor, attachmentsURL: "http://relay.example.com/attachments" }))).toThrow(MalformedRequest);
	});
});

describe("watching a person's conversations for changes to what is already there", () => {
	function reaction(id: string, channelID: string, author: string, createdAtMilliseconds: number): BuzzEvent {
		return { ...message(id, channelID, author, createdAtMilliseconds), kind: 7, content: "+", tags: [["h", channelID], ["e", "m-1"]] };
	}

	test("a reaction tells everyone in the conversation once that its messages changed, however many watchers hear it", async () => {
		const dm = conversation("dm-1", ["alice", "bob"]);
		const { watch, relays, changed, now } = harness(new Map([[aliceSecret, [dm]], [bobSecret, [dm]]]));
		await watch.watch(aliceSecret, arrivalsURL, "", "", "", changesURL);
		await watch.watch(bobSecret, arrivalsURL, "", "", "", changesURL);
		const liked = reaction("r-1", "dm-1", "bob", now());
		deliverTo(openedRelay(relays, aliceSecret), "dm-1", liked);
		deliverTo(openedRelay(relays, bobSecret), "dm-1", liked);

		expect(changed).toEqual([{ subject: "message", conversationID: "dm-1", authorExternalID: "bob", recipientExternalIDs: ["alice", "bob"] }]);
	});

	test("an edit, a deletion and a withdrawn reaction are changes to messages, and a renamed channel a change to the channel", async () => {
		const { watch, relays, changed, now } = harness(new Map([[aliceSecret, [group("group-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL, "", "", "", changesURL);
		const relay = openedRelay(relays, aliceSecret);
		deliverTo(relay, "group-1", { ...message("e-1", "group-1", "bob", now()), kind: 40003, tags: [["h", "group-1"], ["e", "m-1"]] });
		deliverTo(relay, "group-1", deletion("d-1", "group-1", "bob", "m-1", now()));
		deliverTo(relay, "group-1", { ...message("u-1", "group-1", "bob", now()), kind: 5, tags: [["h", "group-1"], ["e", "r-1"], ["k", "7"]] });
		deliverTo(relay, "group-1", { ...message("t-1", "group-1", "bob", now()), kind: 9002, tags: [["h", "group-1"], ["name", "회의실"]] });

		expect(changed.map(({ subject }) => subject)).toEqual(["message", "message", "message", "channel"]);
	});

	test("someone added to a channel hears that their channels changed, and nobody else is told", async () => {
		const { watch, relays, changed, now } = harness(new Map([[aliceSecret, []]]));
		await watch.watch(aliceSecret, arrivalsURL, "", "", "", changesURL);
		const membership = openedRelay(relays, aliceSecret).subscriptions.find(({ filters }) =>
			(filters as { kinds?: number[] }[])[0]?.kinds?.includes(44100),
		);
		const alice = pubkeyFromSecret(aliceSecret);
		membership?.onEvent({ ...message("added-1", "group-9", "relay", now()), kind: 44100, tags: [["h", "group-9"], ["p", alice]] });

		expect(changed).toEqual([{ subject: "channel", conversationID: "group-9", authorExternalID: "relay", recipientExternalIDs: [alice] }]);
	});

	test("watches for no reaction and tells no change when the relay gave no address for changes", async () => {
		const { watch, relays, changed, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL);
		const relay = openedRelay(relays, aliceSecret);
		const watchedKinds = relay.subscriptions.flatMap(({ filters }) => (filters as { kinds?: number[] }[]).flatMap((filter) => filter.kinds ?? []));
		deliverTo(relay, "dm-1", reaction("r-1", "dm-1", "bob", now()));

		expect(watchedKinds).not.toContain(7);
		expect(changed).toEqual([]);
	});

	test("an old change heard again on subscribing is not told", async () => {
		const { watch, relays, changed, now } = harness(new Map([[aliceSecret, [conversation("dm-1", ["alice", "bob"])]]]));
		await watch.watch(aliceSecret, arrivalsURL, "", "", "", changesURL);
		deliverTo(openedRelay(relays, aliceSecret), "dm-1", reaction("r-old", "dm-1", "bob", now() - 60 * 60_000));

		expect(changed).toEqual([]);
	});
});
