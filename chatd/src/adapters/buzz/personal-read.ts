import { RelayRequestRefused, asArray, asRecord, askRelayAsUser, isRecord, optionalString } from "./relay-request.ts";

// The relay's private activity API, docs/buzz-v1-activity.md in the Buzz source.
// `unread_messages` is added by internkim's tools/buzz-relay-patches.
const basePath = "/buzz/v1/me";
const mostRowsPerPage = 500;
const mostIntentsPerWrite = 100;

export type ReadContext = { channelID: string; threadRootID?: string };

export type UnreadMessages = { ids: string[]; hasMore: boolean };

export type ActivityRow = ReadContext & {
	isUnread: boolean;
	unreadMessages: UnreadMessages;
	latestMessage?: { id: string; arrivedAt: number };
};

export function listActivityAsUser(relayURL: string, userSecretHex: string): Promise<ActivityRow[]> {
	return readEveryRow(relayURL, userSecretHex, "activity", {});
}

export function listUnreadMentionsAsUser(relayURL: string, userSecretHex: string): Promise<ActivityRow[]> {
	return readEveryRow(relayURL, userSecretHex, "mentions", { unread: "true" });
}

async function readEveryRow(
	relayURL: string,
	userSecretHex: string,
	list: "activity" | "mentions",
	filter: Record<string, string>,
): Promise<ActivityRow[]> {
	const rows: ActivityRow[] = [];
	let next: string | undefined;
	do {
		const query = new URLSearchParams({ ...filter, limit: String(mostRowsPerPage), ...(next && { before: next }) });
		const page = asRecord(await askRelayAsUser(relayURL, userSecretHex, "GET", `${basePath}/${list}?${query}`), `${list} page`);
		rows.push(...asArray(page.rows, `${list} rows`).map(activityRowOf));
		next = optionalString(page.next);
	} while (next);
	return rows;
}

export async function markReadThroughAsUser(
	relayURL: string,
	userSecretHex: string,
	context: ReadContext,
	messageID: string,
): Promise<ActivityRow | undefined> {
	const rows = await writeIntents(relayURL, userSecretHex, [markThrough(context, messageID)]);
	return rows.find((row) => row.channelID === context.channelID && row.threadRootID === context.threadRootID);
}

export async function markConversationsReadAsUser(
	relayURL: string,
	userSecretHex: string,
	channelIDs?: readonly string[],
): Promise<string[]> {
	const [activity, unreadMentions] = await Promise.all([
		listActivityAsUser(relayURL, userSecretHex),
		listUnreadMentionsAsUser(relayURL, userSecretHex),
	]);
	const isNamed = (row: ActivityRow) => channelIDs === undefined || channelIDs.includes(row.channelID);
	const unread = firstRowPerContext([...activity.filter((row) => row.isUnread), ...unreadMentions].filter(isNamed));
	const intents = unread.flatMap((row) => (row.latestMessage ? [markThrough(row, row.latestMessage.id)] : []));
	for (let start = 0; start < intents.length; start += mostIntentsPerWrite) {
		await writeIntents(relayURL, userSecretHex, intents.slice(start, start + mostIntentsPerWrite));
	}
	return [...new Set(intents.map((intent) => intent.target.channel_id))];
}

function firstRowPerContext(rows: ActivityRow[]): ActivityRow[] {
	const byContext = new Map<string, ActivityRow>();
	for (const row of rows) {
		const key = `${row.channelID}:${row.threadRootID ?? ""}`;
		if (!byContext.has(key)) byContext.set(key, row);
	}
	return [...byContext.values()];
}

async function writeIntents(relayURL: string, userSecretHex: string, intents: Record<string, unknown>[]): Promise<ActivityRow[]> {
	const answer = asRecord(await askRelayAsUser(relayURL, userSecretHex, "POST", `${basePath}/read-state`, { intents }), "read-state write");
	const outcomes = asArray(answer.outcomes, "read-state outcomes").map((entry) => asRecord(entry, "read-state outcome"));
	if (outcomes.length !== intents.length) throw new RelayRequestRefused(502, "malformed read-state outcomes");
	for (const { status } of outcomes) {
		if (status === "applied" || status === "blocked") continue;
		throw new RelayRequestRefused(status === "unknown" ? 503 : 400, String(status));
	}
	return asArray(answer.rows ?? [], "read-state rows").map(activityRowOf);
}

function markThrough(context: ReadContext, messageID: string) {
	return {
		type: "mark_through",
		target: { channel_id: context.channelID, ...(context.threadRootID && { root_id: context.threadRootID }) },
		message_id: messageID,
	};
}

function activityRowOf(value: unknown): ActivityRow {
	const row = asRecord(value, "activity row");
	if (typeof row.unread !== "boolean") throw new RelayRequestRefused(502, "malformed activity row");
	return {
		channelID: String(row.channel_id),
		threadRootID: optionalString(row.root_id),
		isUnread: row.unread,
		unreadMessages: row.kind === "mention" ? { ids: row.unread ? [String(row.id)] : [], hasMore: false } : unreadMessagesOf(row.unread_messages),
		latestMessage: isRecord(row.preview) ? { id: String(row.preview.id), arrivedAt: Number(row.at) } : undefined,
	};
}

function unreadMessagesOf(value: unknown): UnreadMessages {
	const unreadMessages = asRecord(value, "activity row's unread messages");
	return { ids: asArray(unreadMessages.ids, "unread message ids").map(String), hasMore: unreadMessages.has_more === true };
}
