import { MalformedRequest } from "../../personal/parse.ts";
import type { QueryingRelay } from "./deletions.ts";
import { threadEventsOf } from "./thread-events.ts";
import { STREAM_MESSAGE_KIND, type BuzzEvent } from "./types.ts";
import { changedMessageEventsOf } from "./user-session.ts";

export type MessageScan = {
	events: BuzzEvent[];
	scanned: BuzzEvent[];
	isScannedToTheEnd: boolean;
	changedIDs: string[];
};

export type MessageSpan = {
	channelID: string;
	rootEventID?: string;
	changedSinceSeconds?: number;
	until?: number;
	limit: number;
};

export class TooManyChanges extends MalformedRequest {
	constructor(readonly limit: number) {
		super(
			`${limit} or more messages were posted or changed since then, which is more than one read holds; name a later time, or read the conversation without one`,
		);
		this.name = "TooManyChanges";
	}
}

export function scanMessages(reader: QueryingRelay, span: MessageSpan): Promise<MessageScan> {
	if (span.changedSinceSeconds !== undefined) return scanChanges(reader, span, span.changedSinceSeconds);
	if (span.rootEventID) return scanThread(reader, span, span.rootEventID);
	return scanChannel(reader, span);
}

async function scanChannel(reader: QueryingRelay, { channelID, limit, until }: MessageSpan): Promise<MessageScan> {
	const events = await reader.query({ kinds: [STREAM_MESSAGE_KIND], "#h": [channelID], limit, ...untilOf(until) });
	return { events, scanned: events, isScannedToTheEnd: events.length < limit, changedIDs: [] };
}

async function scanThread(
	reader: QueryingRelay,
	{ channelID, limit, until }: MessageSpan,
	rootEventID: string,
): Promise<MessageScan> {
	const { events, replies, hasMoreBefore } = await threadEventsOf(reader, channelID, rootEventID, limit, until);
	return { events: hasMoreBefore ? replies : events, scanned: replies, isScannedToTheEnd: !hasMoreBefore, changedIDs: [] };
}

async function scanChanges(
	reader: QueryingRelay,
	{ channelID, limit, until }: MessageSpan,
	since: number,
): Promise<MessageScan> {
	const changed = await changedMessageEventsOf(reader, channelID, { since, ...untilOf(until) }, limit);
	if (!changed) throw new TooManyChanges(limit);
	return { events: changed.events, scanned: changed.events, isScannedToTheEnd: true, changedIDs: changed.changedIDs };
}

function untilOf(until: number | undefined): { until?: number } {
	return until === undefined ? {} : { until };
}
