import type { QueryingRelay } from "./deletions.ts";
import { messageReadStatusesAsUser, readSummariesAsUser } from "./personal-read.ts";
import { withRelayAs } from "./relay-pool.ts";
import { STREAM_MESSAGE_KIND, firstTagValue, threadTagsOf, type BuzzEvent } from "./types.ts";
import { mentionsOf } from "./user-mentions.ts";
import type { UserMessageMatch } from "./user-message-search.ts";
import { attachmentsOf, deletionsTo, editsTo, listUserConversations } from "./user-session.ts";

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

export async function listInboxAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	untilSeconds?: number;
	excludeConversationIDs?: readonly string[];
	authTagJSON?: string;
}): Promise<UserInbox> {
	const [conversations, summaries] = await Promise.all([
		listUserConversations(request.relayURL, request.userSecretHex, { withProfiles: false }),
		readSummariesAsUser(request.relayURL, request.userSecretHex),
	]);
	const excluded = new Set(request.excludeConversationIDs ?? []);
	const directChannelIDs = new Set<string>();
	const groupChannelIDs = new Set<string>();
	for (const conversation of conversations) {
		if (conversation.isHidden || excluded.has(conversation.channelID)) continue;
		if (conversation.isDM) directChannelIDs.add(conversation.channelID);
		else groupChannelIDs.add(conversation.channelID);
	}
	const heardChannelIDs = new Set([...directChannelIDs, ...groupChannelIDs]);
	if (heardChannelIDs.size === 0) return { items: [], hasMoreBefore: false };

	const isFirstPage = request.untilSeconds === undefined;
	const unreadThreads = summaries
		.filter((summary) => heardChannelIDs.has(summary.channelID))
		.flatMap((summary) => summary.unreadThreads);
	const unreadThreadReplyIDs = isFirstPage ? unreadThreads.map((thread) => thread.latestReplyID) : [];
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, async (relay) => {
		const [mentions, conversationMessages, ownMessages, unreadReplies] = await Promise.all([
			relay.query({ kinds: [STREAM_MESSAGE_KIND], "#p": [relay.pubkeyHex], until: request.untilSeconds, limit: MOST_INBOX_ITEMS }),
			relay.query({
				kinds: [STREAM_MESSAGE_KIND],
				"#h": [...heardChannelIDs],
				until: request.untilSeconds,
				limit: MOST_CONVERSATION_MESSAGES_SCANNED,
			}),
			relay.query({ kinds: [STREAM_MESSAGE_KIND], authors: [relay.pubkeyHex], limit: MOST_OWN_MESSAGES_SCANNED }),
			messagesWithIDs(relay, unreadThreadReplyIDs),
		]);
		const participatedRootIDs = participatedThreadsOf(ownMessages, unreadThreads.map((thread) => thread.rootID), heardChannelIDs);
		const scannedReplies =
			participatedRootIDs.size > 0
				? await relay.query({
						kinds: [STREAM_MESSAGE_KIND],
						"#e": [...participatedRootIDs],
						until: request.untilSeconds,
						limit: MOST_THREAD_REPLIES_SCANNED,
					})
				: [];
		const isFromOtherInHeard = (event: BuzzEvent) =>
			event.pubkey !== relay.pubkeyHex && heardChannelIDs.has(channelOf(event));
		const conversationFromOthers = conversationMessages.filter(isFromOtherInHeard);
		const directRepliesFromScan = conversationFromOthers.filter(
			(event) => directChannelIDs.has(channelOf(event)) && threadTagsOf(event).rootEventId !== undefined,
		);
		const candidateReplies = uniqueEvents([...unreadReplies, ...scannedReplies, ...directRepliesFromScan]).filter((event) => {
			if (!isFromOtherInHeard(event)) return false;
			const rootID = threadTagsOf(event).rootEventId;
			return rootID !== undefined && (participatedRootIDs.has(rootID) || directChannelIDs.has(channelOf(event)));
		});
		const everyoneMentions = uniqueEvents([...conversationFromOthers, ...candidateReplies]).filter(
			(event) => mentionsOf(event).isEveryone,
		);
		const mentioning = uniqueEvents([...mentions.filter(isFromOtherInHeard), ...everyoneMentions]);
		const directMessages = conversationFromOthers.filter(
			(event) => directChannelIDs.has(channelOf(event)) && threadTagsOf(event).rootEventId === undefined,
		);
		const channelMessages = conversationFromOthers.filter(
			(event) => groupChannelIDs.has(channelOf(event)) && threadTagsOf(event).rootEventId === undefined,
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
		const survivingMentions = mentioning.filter((event) => !deleted.has(event.id));
		const survivingDirect = directMessages.filter((event) => !deleted.has(event.id));
		const latestReplies = latestReplyPerThread(candidateReplies.filter((event) => !deleted.has(event.id)));
		const survivingChannel = channelMessages.filter((event) => !deleted.has(event.id));
		const merged = withoutRepeats([
			...survivingMentions.map((event): Reasoned => ({ event, reason: "mention" })),
			...survivingDirect.map((event): Reasoned => ({ event, reason: "direct" })),
			...latestReplies.map((event): Reasoned => ({ event, reason: "thread_reply" })),
			...survivingChannel.map((event): Reasoned => ({ event, reason: "channel" })),
		]).sort((first, second) => compareNewestFirst(first.event, second.event));
		const page = merged.slice(0, MOST_INBOX_ITEMS);
		const pageIDs = page.map(({ event }) => event.id);
		const [edited, statuses] = await Promise.all([
			editsTo(relay, pageIDs),
			messageReadStatusesAsUser(request.relayURL, request.userSecretHex, page.map(({ event }) => readSelectorOf(event))),
		]);
		return {
			items: page.map((entry) => ({
				reason: entry.reason,
				isUnread: statuses.get(entry.event.id) === "unread",
				message: matchOf(entry.event, edited.get(entry.event.id) ?? entry.event.content),
			})),
			hasMoreBefore:
				merged.length > MOST_INBOX_ITEMS ||
				mentions.length === MOST_INBOX_ITEMS ||
				conversationMessages.length === MOST_CONVERSATION_MESSAGES_SCANNED ||
				scannedReplies.length === MOST_THREAD_REPLIES_SCANNED,
		};
	});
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

function readSelectorOf(event: BuzzEvent) {
	return { channelID: channelOf(event), threadRootID: threadTagsOf(event).rootEventId, messageID: event.id };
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
	};
}

function channelOf(event: BuzzEvent): string {
	return firstTagValue(event, "h") ?? "";
}

function messagesWithIDs(relay: QueryingRelay, messageIDs: string[]): Promise<BuzzEvent[]> {
	if (messageIDs.length === 0) return Promise.resolve([]);
	return relay.query({ kinds: [STREAM_MESSAGE_KIND], ids: messageIDs, limit: messageIDs.length });
}
