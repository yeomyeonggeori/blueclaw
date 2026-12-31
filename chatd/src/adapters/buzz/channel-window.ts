import { parsedJSON } from "../../message-search.ts";
import { RelayRequestRefused, asArray, asRecord, askRelayAsUser, isRecord } from "./relay-request.ts";
import { STREAM_MESSAGE_KIND, firstTagValue, type BuzzEvent } from "./types.ts";
import { verifiedEvent } from "./verified-event.ts";

// The relay's channel window, docs/nips/NIP-CW.md in the Buzz source.
const THREAD_SUMMARY_KIND = 39005;
const WINDOW_BOUNDS_KIND = 39006;

export type ChannelWindowCursor = { until: number; beforeID: string };

export type ChannelWindow = {
	isServed: boolean;
	roots: BuzzEvent[];
	lastReplyAtByRoot: Map<string, string>;
	replyCountByRoot: Map<string, number>;
	hasMoreBefore: boolean;
	nextCursor?: ChannelWindowCursor;
};

export async function readChannelWindowAsUser(
	relayURL: string,
	userSecretHex: string,
	channelID: string,
	limit: number,
	cursor?: ChannelWindowCursor,
): Promise<ChannelWindow> {
	const filter = {
		kinds: [STREAM_MESSAGE_KIND],
		"#h": [channelID],
		limit,
		top_level: true,
		include_summaries: true,
		...(cursor && { until: cursor.until, before_id: cursor.beforeID }),
	};
	const answer = await askRelayAsUser(relayURL, userSecretHex, "POST", "/query", [filter]);
	const events = asArray(answer, "channel window").map(windowEventOf);
	const bounds = events.find((event) => event.kind === WINDOW_BOUNDS_KIND);
	const summaries = events.filter((event) => event.kind === THREAD_SUMMARY_KIND);
	return {
		isServed: bounds !== undefined,
		roots: events.filter((event) => event.kind === STREAM_MESSAGE_KIND),
		lastReplyAtByRoot: new Map(summaries.flatMap(lastReplyIn)),
		replyCountByRoot: new Map(summaries.flatMap(replyCountIn)),
		hasMoreBefore: bounds !== undefined && overlayOf(bounds).has_more === true,
		nextCursor: bounds && nextCursorIn(overlayOf(bounds)),
	};
}

export function encodeChannelWindowCursor(cursor: ChannelWindowCursor): string {
	return Buffer.from(JSON.stringify(cursor)).toString("base64url");
}

export function decodeChannelWindowCursor(encoded: string): ChannelWindowCursor | undefined {
	const cursor = parsedJSON(Buffer.from(encoded, "base64url").toString("utf8"));
	if (!isRecord(cursor)) return undefined;
	const { until, beforeID } = cursor;
	return typeof until === "number" && typeof beforeID === "string" ? { until, beforeID } : undefined;
}

function nextCursorIn(bounds: Record<string, unknown>): ChannelWindowCursor | undefined {
	if (!isRecord(bounds.next_cursor)) return undefined;
	const { created_at: until, id: beforeID } = bounds.next_cursor;
	return typeof until === "number" && typeof beforeID === "string" ? { until, beforeID } : undefined;
}

function windowEventOf(value: unknown): BuzzEvent {
	const event = verifiedEvent(value);
	if (!event) throw new RelayRequestRefused(502, "malformed channel window event");
	return event;
}

function lastReplyIn(summary: BuzzEvent): [string, string][] {
	const rootID = firstTagValue(summary, "e");
	const lastReplyAt = overlayOf(summary).last_reply_at;
	if (!rootID || typeof lastReplyAt !== "number") return [];
	return [[rootID, new Date(lastReplyAt * 1000).toISOString()]];
}

function replyCountIn(summary: BuzzEvent): [string, number][] {
	const rootID = firstTagValue(summary, "e");
	const replyCount = overlayOf(summary).reply_count;
	return rootID && typeof replyCount === "number" ? [[rootID, replyCount]] : [];
}

function overlayOf(event: BuzzEvent): Record<string, unknown> {
	return asRecord(JSON.parse(event.content), "channel window overlay");
}
