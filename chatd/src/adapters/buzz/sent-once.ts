import { SEND_TAG, STREAM_MESSAGE_KIND, firstTagValue, type BuzzEvent } from "./types.ts";

const retryWindowSeconds = 24 * 60 * 60;
const mostSendsLookedThrough = 500;

export type NamedSend = {
	authorPubkeyHex: string;
	channelID: string;
	sendID: string | undefined;
};

type SendsReader = { query: (filter: object) => Promise<BuzzEvent[]> };

const sendsUnderWay = new Map<string, Promise<BuzzEvent>>();

export function sentOnce(
	relay: SendsReader,
	{ authorPubkeyHex, channelID, sendID }: NamedSend,
	publish: () => Promise<BuzzEvent>,
): Promise<BuzzEvent> {
	if (!sendID) return publish();
	const key = JSON.stringify([authorPubkeyHex, channelID, sendID]);
	const underWay = sendsUnderWay.get(key);
	if (underWay) return underWay;
	const sending = sentBefore(relay, authorPubkeyHex, channelID, sendID)
		.then((earlier) => earlier ?? publish())
		.finally(() => sendsUnderWay.delete(key));
	sendsUnderWay.set(key, sending);
	return sending;
}

async function sentBefore(
	relay: SendsReader,
	authorPubkeyHex: string,
	channelID: string,
	sendID: string,
): Promise<BuzzEvent | undefined> {
	const sent = await relay.query({
		kinds: [STREAM_MESSAGE_KIND],
		authors: [authorPubkeyHex],
		"#h": [channelID],
		since: Math.floor(Date.now() / 1000) - retryWindowSeconds,
		limit: mostSendsLookedThrough,
	});
	return sent.find((event) => firstTagValue(event, SEND_TAG) === sendID);
}
