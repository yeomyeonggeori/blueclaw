import { markReadThroughAsUser, type ActivityRow, type ReadContext } from "./personal-read.ts";
import { withRelayAs } from "./relay-pool.ts";
import { STREAM_MESSAGE_KIND } from "./types.ts";

type Reading = {
	relayURL: string;
	userSecretHex: string;
	authTagJSON?: string;
	context: ReadContext;
	messageID: string;
};

export async function readThroughAsUser(reading: Reading): Promise<void> {
	const { relayURL, userSecretHex, context, messageID } = reading;
	const row = await markReadThroughAsUser(relayURL, userSecretHex, context, messageID);
	if (!row?.latestMessage || !(await isEveryUnreadMessageShownBefore(reading, row))) return;
	await markReadThroughAsUser(relayURL, userSecretHex, context, row.latestMessage.id);
}

async function isEveryUnreadMessageShownBefore(reading: Reading, row: ActivityRow): Promise<boolean> {
	const { ids, hasMore } = row.unreadMessages;
	if (ids.length === 0 || hasMore) return false;
	const messages = await withRelayAs(reading.relayURL, reading.userSecretHex, reading.authTagJSON, (relay) =>
		relay.query({ kinds: [STREAM_MESSAGE_KIND], ids: [reading.messageID, ...ids], limit: ids.length + 1 }),
	);
	const signedAtOf = new Map(messages.map((message) => [message.id, message.created_at]));
	const readThrough = signedAtOf.get(reading.messageID);
	if (readThrough === undefined) return false;
	return ids.every((id) => (signedAtOf.get(id) ?? Number.POSITIVE_INFINITY) <= readThrough);
}
