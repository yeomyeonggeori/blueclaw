import type { UserMessageMatch } from "../adapters/buzz/user-message-search.ts";
import type { UserMessage, UserMessageAttachment } from "../adapters/buzz/user-session.ts";
import type { HostKeys } from "../event-tags.ts";
import type { PersonalAttachment, PersonalMessage, PersonalMessageMatch, PersonalWebhook } from "./gateway.ts";

export function personalMessageOf(message: UserMessage, hostKeys: HostKeys = {}): PersonalMessage {
	return {
		id: message.id,
		conversationID: message.conversationID,
		parentID: message.parentID,
		authorExternalID: message.authorPubkeyHex,
		body: message.body,
		postedAt: message.postedAt,
		mentions: { externalIDs: message.mentions.pubkeyHexes, isEveryone: message.mentions.isEveryone },
		reactions: message.reactions.map((reaction) => ({
			emoji: reaction.emoji,
			imageURL: reaction.imageURL,
			byExternalIDs: reaction.byPubkeyHexes,
		})),
		attachments: personalAttachmentsOf(message.attachments),
		...(message.ask && message.authorPubkeyHex === hostKeys.agentPubkeyHex && { ask: message.ask }),
		...(message.answeredMessageIDs && { answeredMessageIDs: message.answeredMessageIDs }),
		...(message.isCheckpoint && { isCheckpoint: true }),
		...(message.isFailure && { isFailure: true }),
		...(message.isRawFailure && { isRawFailure: true }),
		...(message.isWordsOnlyAnswer && { isWordsOnlyAnswer: true }),
		...(message.failureCause && { failureCause: message.failureCause }),
		...(message.isTemporary && { isTemporary: true }),
		...(message.lastReplyAt && { lastReplyAt: message.lastReplyAt }),
		...webhookFieldOf(message, hostKeys),
	};
}

export function personalMatchOf(match: UserMessageMatch, hostKeys: HostKeys): PersonalMessageMatch {
	return {
		id: match.id,
		conversationID: match.conversationID,
		parentID: match.parentID,
		authorExternalID: match.authorPubkeyHex,
		body: match.body,
		postedAt: match.postedAt,
		attachments: personalAttachmentsOf(match.attachments),
		...webhookFieldOf(match, hostKeys),
	};
}

function webhookFieldOf(
	message: Pick<UserMessage, "authorPubkeyHex" | "webhookName">,
	{ webhookPubkeyHex }: HostKeys,
): { webhook?: PersonalWebhook } {
	if (!message.webhookName || message.authorPubkeyHex !== webhookPubkeyHex) return {};
	return { webhook: { name: message.webhookName } };
}

export function personalAttachmentsOf(attachments: UserMessageAttachment[]): PersonalAttachment[] {
	return attachments.map((attachment) => ({
		id: attachment.url,
		filename: attachment.filename,
		contentType: attachment.contentType,
		sizeBytes: attachment.sizeBytes,
		digest: attachment.digest,
	}));
}
