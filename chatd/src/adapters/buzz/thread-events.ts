import { STREAM_MESSAGE_KIND, threadTagsOf, type BuzzEvent } from "./types.ts";

export type ThreadEvents = { events: BuzzEvent[]; replies: BuzzEvent[]; hasMoreBefore: boolean };

export async function threadEventsOf(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	channelID: string,
	rootEventID: string,
	limit: number,
	until?: number,
): Promise<ThreadEvents> {
	const messagesInChannel = { kinds: [STREAM_MESSAGE_KIND], "#h": [channelID] };
	const [roots, naming] = await Promise.all([
		relay.query({ ...messagesInChannel, ids: [rootEventID], limit: 1 }),
		relay.query({ ...messagesInChannel, "#e": [rootEventID], limit, ...(until !== undefined && { until }) }),
	]);
	const replies = naming.filter((event) => event.id !== rootEventID && threadTagsOf(event).rootEventId === rootEventID);
	return { events: [...roots, ...replies], replies, hasMoreBefore: naming.length >= limit };
}
