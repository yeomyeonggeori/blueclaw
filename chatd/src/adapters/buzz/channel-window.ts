import { RelayRequestRefused, asArray, asRecord, askRelayAsUser } from "./relay-request.ts";
import { STREAM_MESSAGE_KIND, firstTagValue, type BuzzEvent } from "./types.ts";
import { verifiedEvent } from "./verified-event.ts";

// The relay's channel window, docs/nips/NIP-CW.md in the Buzz source.
const THREAD_SUMMARY_KIND = 39005;
const WINDOW_BOUNDS_KIND = 39006;

export type ChannelWindow = {
	roots: BuzzEvent[];
	lastReplyAtByRoot: Map<string, string>;
	hasMoreBefore: boolean;
};

export async function readChannelWindowAsUser(
	relayURL: string,
	userSecretHex: string,
	channelID: string,
	limit: number,
): Promise<ChannelWindow> {
	const filter = { kinds: [STREAM_MESSAGE_KIND], "#h": [channelID], limit, top_level: true, include_summaries: true };
	const answer = await askRelayAsUser(relayURL, userSecretHex, "POST", "/query", [filter]);
	const events = asArray(answer, "channel window").map(windowEventOf);
	const bounds = events.find((event) => event.kind === WINDOW_BOUNDS_KIND);
	return {
		roots: events.filter((event) => event.kind === STREAM_MESSAGE_KIND),
		lastReplyAtByRoot: new Map(events.filter((event) => event.kind === THREAD_SUMMARY_KIND).flatMap(lastReplyIn)),
		hasMoreBefore: bounds !== undefined && overlayOf(bounds).has_more === true,
	};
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

function overlayOf(event: BuzzEvent): Record<string, unknown> {
	return asRecord(JSON.parse(event.content), "channel window overlay");
}
