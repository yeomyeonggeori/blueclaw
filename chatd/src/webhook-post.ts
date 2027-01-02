import { RelayRejectedEvent } from "./adapters/buzz/relay-connection.ts";
import { withRelayAs } from "./adapters/buzz/relay-pool.ts";
import { STREAM_MESSAGE_KIND } from "./adapters/buzz/types.ts";
import { sendTags } from "./adapters/buzz/user-session.ts";
import { webhookTag } from "./event-tags.ts";
import type { WebhookPostRequest, WebhookPostResponse } from "./outbound-types.ts";

const archivedReason = "invalid: channel is archived";

// NIP-01: a relay's OK that refuses an event opens with a machine-readable prefix, and these two never pass on a later try.
const lastingRefusals = ["invalid:", "restricted:"];

export async function postAsWebhook(
	relayURL: string,
	webhookSecretHex: string,
	{ channelID, webhookName, message, sendID, sentAtSeconds }: WebhookPostRequest,
): Promise<WebhookPostResponse> {
	const tags = [["h", channelID], webhookTag(webhookName), ...sendTags(sendID)];
	try {
		const posted = await withRelayAs(relayURL, webhookSecretHex, undefined, (relay) =>
			relay.publish(STREAM_MESSAGE_KIND, message, tags, sentAtSeconds),
		);
		return { messageID: posted.id };
	} catch (failure) {
		if (!(failure instanceof RelayRejectedEvent)) throw failure;
		const { answer } = failure;
		if (answer === archivedReason) return { refusal: "archived" };
		if (!lastingRefusals.some((prefix) => answer.startsWith(prefix))) throw failure;
		console.warn("a webhook's message was refused", { channelID, answer });
		return { refusal: "refused" };
	}
}
