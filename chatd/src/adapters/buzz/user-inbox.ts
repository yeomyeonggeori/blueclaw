import type { QueryingRelay } from "./deletions.ts";
import { listActivityAsUser, listUnreadMentionsAsUser, type ActivityRow } from "./personal-read.ts";
import { withRelayAs } from "./relay-pool.ts";
import { STREAM_MESSAGE_KIND, firstTagValue, threadTagsOf, type BuzzEvent } from "./types.ts";
import { mentionsOf } from "./user-mentions.ts";
import type { UserMessageMatch } from "./user-message-search.ts";
import { attachmentsOf, deletionsTo, editsTo, listUserConversations, webhookNameFieldOf } from "./user-session.ts";

export type InboxReason = "mention" | "direct" | "thread_reply" | "channel";

export type UserInboxItem = {
	reason: InboxReason;
	message: UserMessageMatch;
	isUnread: boolean;
};

export type UserInbox = {
	items: UserInboxItem[];
	hasMoreBefore: boolean;
};

type Reasoned = { event: BuzzEvent; reason: InboxReason };

export const MOST_INBOX_ITEMS = 50;
const MOST_CONVERSATION_MESSAGES_SCANNED = 200;
const MOST_OWN_MESSAGES_SCANNED = 500;
const MOST_PARTICIPATED_THREADS = 200;
const MOST_THREAD_REPLIES_SCANNED = 200;

type HeardConversations = { direct: Set<string>; group: Set<string>; all: Set<string> };

type InboxSources = {
	mentions: BuzzEvent[];
	conversationMessages: BuzzEvent[];
	threadReplies: BuzzEvent[];
	participatedRootIDs: Set<string>;
	isWindowCut: boolean;
};

export async function listInboxAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	untilSeconds?: number;
	excludeConversationIDs?: readonly string[];
	isUnreadOnly?: boolean;
	authTagJSON?: string;
}): Promise<UserInbox> {
	const [conversations, activity, unreadMentions] = await Promise.all([
		listUserConversations(request.relayURL, request.userSecretHex, { withProfiles: false }),
		listActivityAsUser(request.relayURL, request.userSecretHex),
		listUnreadMentionsAsUser(request.relayURL, request.userSecretHex),
	]);
	const heard = heardConversationsOf(conversations, new Set(request.excludeConversationIDs ?? []));
	if (heard.all.size === 0) return { items: [], hasMoreBefore: false };

	const unreadMessageIDs = new Set([...activity, ...unreadMentions].flatMap((row) => row.unreadMessages.ids));
	const unreadThreads = activity.filter((row) => row.isUnread && row.threadRootID && heard.all.has(row.channelID));
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, async (relay) => {
		const sources = request.isUnreadOnly
			? await unreadSources(relay, relay.pubkeyHex, unreadMessageIDs, unreadThreads, request.untilSeconds)
			: await scannedSources(relay, relay.pubkeyHex, heard, unreadThreads, request.untilSeconds);
		const entries = await reasonedEntries(relay, relay.pubkeyHex, sources, heard);
		const page = entries.slice(0, MOST_INBOX_ITEMS);
		const edited = await editsTo(relay, page.map(({ event }) => event.id));
		return {
			items: page.map((entry) => ({
				reason: entry.reason,
				isUnread: unreadMessageIDs.has(entry.event.id),
				message: matchOf(entry.event, edited.get(entry.event.id) ?? entry.event.content),
			})),
			hasMoreBefore: entries.length > MOST_INBOX_ITEMS || sources.isWindowCut,
		};
	});
}

function heardConversationsOf(
	conversations: Awaited<ReturnType<typeof listUserConversations>>,
	excluded: ReadonlySet<string>,
): HeardConversations {
	const heard: HeardConversations = { direct: new Set(), group: new Set(), all: new Set() };
	for (const conversation of conversations) {
		if (conversation.isHidden || excluded.has(conversation.channelID)) continue;
		(conversation.isDM ? heard.direct : heard.group).add(conversation.channelID);
		heard.all.add(conversation.channelID);
	}
	return heard;
}

async function scannedSources(
	relay: QueryingRelay,
	readerPubkeyHex: string,
	heard: HeardConversations,
	unreadThreads: ActivityRow[],
	untilSeconds: number | undefined,
): Promise<InboxSources> {
	const unreadThreadReplyIDs = untilSeconds === undefined ? unreadThreads.flatMap((thread) => thread.latestMessage?.id ?? []) : [];
	const [mentions, conversationMessages, ownMessages, unreadReplies] = await Promise.all([
		relay.query({ kinds: [STREAM_MESSAGE_KIND], "#p": [readerPubkeyHex], until: untilSeconds, limit: MOST_INBOX_ITEMS }),
		relay.query({
			kinds: [STREAM_MESSAGE_KIND],
			"#h": [...heard.all],
			until: untilSeconds,
			limit: MOST_CONVERSATION_MESSAGES_SCANNED,
		}),
		relay.query({ kinds: [STREAM_MESSAGE_KIND], authors: [readerPubkeyHex], limit: MOST_OWN_MESSAGES_SCANNED }),
		messagesWithIDs(relay, unreadThreadReplyIDs),
	]);
	const participatedRootIDs = participatedThreadsOf(ownMessages, unreadThreads.flatMap((thread) => thread.threadRootID ?? []), heard.all);
	const scannedReplies =
		participatedRootIDs.size > 0
			? await relay.query({
					kinds: [STREAM_MESSAGE_KIND],
					"#e": [...participatedRootIDs],
					until: untilSeconds,
					limit: MOST_THREAD_REPLIES_SCANNED,
				})
			: [];
	return {
		mentions,
		conversationMessages,
		threadReplies: [...unreadReplies, ...scannedReplies],
		participatedRootIDs,
		isWindowCut:
			mentions.length === MOST_INBOX_ITEMS ||
			conversationMessages.length === MOST_CONVERSATION_MESSAGES_SCANNED ||
			scannedReplies.length === MOST_THREAD_REPLIES_SCANNED,
	};
}

async function unreadSources(
	relay: QueryingRelay,
	readerPubkeyHex: string,
	unreadMessageIDs: ReadonlySet<string>,
	unreadThreads: ActivityRow[],
	untilSeconds: number | undefined,
): Promise<InboxSources> {
	const unread = (await messagesWithIDs(relay, [...unreadMessageIDs])).filter(
		(event) => untilSeconds === undefined || event.created_at <= untilSeconds,
	);
	return {
		mentions: unread.filter((event) => event.tags.some((tag) => tag[0] === "p" && tag[1] === readerPubkeyHex)),
		conversationMessages: unread,
		threadReplies: unread,
		participatedRootIDs: new Set(unreadThreads.flatMap((thread) => thread.threadRootID ?? [])),
		isWindowCut: false,
	};
}

async function reasonedEntries(
	relay: QueryingRelay,
	readerPubkeyHex: string,
	sources: InboxSources,
	heard: HeardConversations,
): Promise<Reasoned[]> {
	const isFromOtherInHeard = (event: BuzzEvent) => event.pubkey !== readerPubkeyHex && heard.all.has(channelOf(event));
	const conversationFromOthers = sources.conversationMessages.filter(isFromOtherInHeard);
	const directRepliesFromScan = conversationFromOthers.filter(
		(event) => heard.direct.has(channelOf(event)) && threadTagsOf(event).rootEventId !== undefined,
	);
	const candidateReplies = uniqueEvents([...sources.threadReplies, ...directRepliesFromScan]).filter((event) => {
		if (!isFromOtherInHeard(event)) return false;
		const rootID = threadTagsOf(event).rootEventId;
		return rootID !== undefined && (sources.participatedRootIDs.has(rootID) || heard.direct.has(channelOf(event)));
	});
	const everyoneMentions = uniqueEvents([...conversationFromOthers, ...candidateReplies]).filter(
		(event) => mentionsOf(event).isEveryone,
	);
	const mentioning = uniqueEvents([...sources.mentions.filter(isFromOtherInHeard), ...everyoneMentions]);
	const directMessages = conversationFromOthers.filter(
		(event) => heard.direct.has(channelOf(event)) && threadTagsOf(event).rootEventId === undefined,
	);
	const channelMessages = conversationFromOthers.filter(
		(event) => heard.group.has(channelOf(event)) && threadTagsOf(event).rootEventId === undefined,
	);
	const candidateIDs = [
		...new Set([
			...mentioning.map((event) => event.id),
			...directMessages.map((event) => event.id),
			...candidateReplies.map((event) => event.id),
			...channelMessages.map((event) => event.id),
		]),
	];
	const deleted = await deletionsTo(relay, candidateIDs);
	const isSurviving = (event: BuzzEvent) => !deleted.has(event.id);
	return withoutRepeats([
		...mentioning.filter(isSurviving).map((event): Reasoned => ({ event, reason: "mention" })),
		...directMessages.filter(isSurviving).map((event): Reasoned => ({ event, reason: "direct" })),
		...latestReplyPerThread(candidateReplies.filter(isSurviving)).map((event): Reasoned => ({ event, reason: "thread_reply" })),
		...channelMessages.filter(isSurviving).map((event): Reasoned => ({ event, reason: "channel" })),
	]).sort((first, second) => compareNewestFirst(first.event, second.event));
}

function participatedThreadsOf(
	ownMessages: BuzzEvent[],
	unreadRootIDs: string[],
	joinedChannelIDs: Set<string>,
): Set<string> {
	const roots = new Set<string>(unreadRootIDs);
	const newestFirst = [...ownMessages].sort(compareNewestFirst);
	for (const event of newestFirst) {
		if (roots.size >= MOST_PARTICIPATED_THREADS) break;
		if (!joinedChannelIDs.has(channelOf(event))) continue;
		roots.add(threadTagsOf(event).rootEventId ?? event.id);
	}
	return roots;
}

function uniqueEvents(events: BuzzEvent[]): BuzzEvent[] {
	const seen = new Set<string>();
	return events.filter((event) => !seen.has(event.id) && seen.add(event.id));
}

function latestReplyPerThread(replies: BuzzEvent[]): BuzzEvent[] {
	const byRoot = new Map<string, BuzzEvent>();
	for (const reply of replies) {
		const rootID = threadTagsOf(reply).rootEventId;
		if (!rootID) continue;
		const existing = byRoot.get(rootID);
		if (!existing || compareNewestFirst(reply, existing) < 0) byRoot.set(rootID, reply);
	}
	return [...byRoot.values()];
}

function compareNewestFirst(first: BuzzEvent, second: BuzzEvent): number {
	if (second.created_at !== first.created_at) return second.created_at - first.created_at;
	return first.id.localeCompare(second.id);
}

function withoutRepeats(entries: Reasoned[]): Reasoned[] {
	const seen = new Set<string>();
	return entries.filter(({ event }) => !seen.has(event.id) && seen.add(event.id));
}

function matchOf(event: BuzzEvent, body: string): UserMessageMatch {
	return {
		id: event.id,
		conversationID: channelOf(event),
		parentID: threadTagsOf(event).rootEventId,
		authorPubkeyHex: event.pubkey,
		body,
		postedAt: new Date(event.created_at * 1000).toISOString(),
		attachments: attachmentsOf(event),
		...webhookNameFieldOf(event),
	};
}

function channelOf(event: BuzzEvent): string {
	return firstTagValue(event, "h") ?? "";
}

function messagesWithIDs(relay: QueryingRelay, messageIDs: string[]): Promise<BuzzEvent[]> {
	if (messageIDs.length === 0) return Promise.resolve([]);
	return relay.query({ kinds: [STREAM_MESSAGE_KIND], ids: messageIDs, limit: messageIDs.length });
}
