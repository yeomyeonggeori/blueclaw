import type { QueryingRelay } from "./deletions.ts";
import { messageReadStatusesAsUser, readSummariesAsUser } from "./personal-read.ts";
import { withRelayAs } from "./relay-pool.ts";
import { STREAM_MESSAGE_KIND, firstTagValue, threadTagsOf, type BuzzEvent } from "./types.ts";
import type { UserMessageMatch } from "./user-message-search.ts";
import { deletionsTo, editsTo } from "./user-session.ts";

export type InboxReason = "mention" | "thread_reply";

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
const MOST_OWN_MESSAGES_SCANNED = 500;
const MOST_PARTICIPATED_THREADS = 200;
const MOST_THREAD_REPLIES_SCANNED = 200;

export async function listInboxAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	untilSeconds?: number;
	authTagJSON?: string;
}): Promise<UserInbox> {
	const summaries = await readSummariesAsUser(request.relayURL, request.userSecretHex);
	const joinedChannelIDs = new Set(summaries.map((summary) => summary.channelID));
	const isFirstPage = request.untilSeconds === undefined;
	const unreadThreads = summaries.flatMap((summary) => summary.unreadThreads);
	const unreadThreadReplyIDs = isFirstPage ? unreadThreads.map((thread) => thread.latestReplyID) : [];
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, async (relay) => {
		const [mentions, ownMessages, unreadReplies] = await Promise.all([
			relay.query({ kinds: [STREAM_MESSAGE_KIND], "#p": [relay.pubkeyHex], until: request.untilSeconds, limit: MOST_INBOX_ITEMS }),
			relay.query({ kinds: [STREAM_MESSAGE_KIND], authors: [relay.pubkeyHex], limit: MOST_OWN_MESSAGES_SCANNED }),
			messagesWithIDs(relay, unreadThreadReplyIDs),
		]);
		const participatedRootIDs = participatedThreadsOf(ownMessages, unreadThreads.map((thread) => thread.rootID), joinedChannelIDs);
		const scannedReplies =
			participatedRootIDs.size > 0
				? await relay.query({
						kinds: [STREAM_MESSAGE_KIND],
						"#e": [...participatedRootIDs],
						until: request.untilSeconds,
						limit: MOST_THREAD_REPLIES_SCANNED,
					})
				: [];
		const mentioning = mentions.filter((event) => event.pubkey !== relay.pubkeyHex && joinedChannelIDs.has(channelOf(event)));
		const candidateReplies = uniqueEvents([...unreadReplies, ...scannedReplies]).filter((event) => {
			if (event.pubkey === relay.pubkeyHex || !joinedChannelIDs.has(channelOf(event))) return false;
			const rootID = threadTagsOf(event).rootEventId;
			return rootID !== undefined && participatedRootIDs.has(rootID);
		});
		const candidateIDs = [...new Set([...mentioning.map((event) => event.id), ...candidateReplies.map((event) => event.id)])];
		const deleted = await deletionsTo(relay, candidateIDs);
		const survivingMentions = mentioning.filter((event) => !deleted.has(event.id));
		const latestReplies = latestReplyPerThread(candidateReplies.filter((event) => !deleted.has(event.id)));
		const merged = withoutRepeats([
			...survivingMentions.map((event): Reasoned => ({ event, reason: "mention" })),
			...latestReplies.map((event): Reasoned => ({ event, reason: "thread_reply" })),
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
	};
}

function channelOf(event: BuzzEvent): string {
	return firstTagValue(event, "h") ?? "";
}

function messagesWithIDs(relay: QueryingRelay, messageIDs: string[]): Promise<BuzzEvent[]> {
	if (messageIDs.length === 0) return Promise.resolve([]);
	return relay.query({ kinds: [STREAM_MESSAGE_KIND], ids: messageIDs, limit: messageIDs.length });
}
