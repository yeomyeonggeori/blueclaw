import type { UserMessage, UserMessageAttachment } from "../adapters/buzz/user-session.ts";
import type { PersonalAttachment, PersonalMessage } from "./gateway.ts";

export function personalMessageOf(message: UserMessage, agentExternalID?: string): PersonalMessage {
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
		...(message.ask && message.authorPubkeyHex === agentExternalID && { ask: message.ask }),
		...(message.answeredMessageIDs && { answeredMessageIDs: message.answeredMessageIDs }),
		...(message.isCheckpoint && { isCheckpoint: true }),
		...(message.isFailure && { isFailure: true }),
		...(message.isRawFailure && { isRawFailure: true }),
		...(message.isWordsOnlyAnswer && { isWordsOnlyAnswer: true }),
		...(message.failureCause && { failureCause: message.failureCause }),
		...(message.isTemporary && { isTemporary: true }),
		...(message.lastReplyAt && { lastReplyAt: message.lastReplyAt }),
	};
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
