import { MalformedRequest, optionalTime, parseKeptAttachment, parseMentions } from "./personal/parse.ts";
import type { AttachmentAlreadyKept } from "./outgoing-attachment.ts";
import type {
	AskChoiceOptionDocument,
	AskInteractionDocument,
	AttachmentImportRequest,
	CardCompileRequest,
	ChannelEnsureRequest,
	DirectMessageEnsureRequest,
	DirectMessageOpenRequest,
	DirectMessagePostRequest,
	DirectMessageSendRequest,
	HistoryFetchRequest,
	IdentityResolveRequest,
	InputAttachmentDocument,
	InteractionResolveRequest,
	MessageDeleteRequest,
	MessageEditRequest,
	MessagePostRequest,
	MessageRepliesRequest,
	MessageSearchRequest,
	ProgressRequest,
	ReactionRequest,
	ReplyAttachmentDocument,
	ReplySendRequest,
	WebhookPostRequest,
} from "./outbound-types.ts";

function requireRecord(value: unknown, context: string): Record<string, unknown> {
	if (typeof value !== "object" || value === null) {
		throw new Error(`expected ${context} to be a JSON object`);
	}
	return value as Record<string, unknown>;
}

function requireString(record: Record<string, unknown>, field: string): string {
	const value = record[field];
	if (typeof value !== "string" || value.trim().length === 0) {
		throw new Error(`missing required field ${field}`);
	}
	return value;
}

function optionalString(record: Record<string, unknown>, field: string): string | undefined {
	const value = record[field];
	return typeof value === "string" ? value : undefined;
}

function optionalNumber(record: Record<string, unknown>, field: string): number | undefined {
	const value = record[field];
	return typeof value === "number" ? value : undefined;
}

function textsIn(record: Record<string, unknown>, field: string): string[] {
	return optionalArray(record, field).filter((entry): entry is string => typeof entry === "string" && entry !== "");
}

function optionalArray(record: Record<string, unknown>, field: string): unknown[] {
	const value = record[field];
	return Array.isArray(value) ? value : [];
}

type PostedAttachments = { attachments: ReplyAttachmentDocument[]; keptAttachments: AttachmentAlreadyKept[] };

function attachmentsIn(record: Record<string, unknown>): PostedAttachments {
	const entries = optionalArray(record, "attachments").map((entry) => requireRecord(entry, "attachment"));
	return {
		attachments: entries.filter((entry) => !("address" in entry)).map(parseReplyAttachment),
		keptAttachments: entries.filter((entry) => "address" in entry).map(parseKeptAttachment),
	};
}

function postedMessageIn(record: Record<string, unknown>, posted: PostedAttachments): string {
	const carriesFiles = posted.attachments.length + posted.keptAttachments.length > 0;
	return carriesFiles ? (optionalString(record, "message") ?? "") : requireString(record, "message");
}

function parseReplyAttachment(value: unknown): ReplyAttachmentDocument {
	const record = requireRecord(value, "reply attachment");
	return {
		devicePath: optionalString(record, "devicePath"),
		filename: optionalString(record, "filename"),
		contentType: optionalString(record, "contentType"),
		sizeBytes: optionalNumber(record, "sizeBytes"),
		title: optionalString(record, "title"),
		contentBase64: optionalString(record, "contentBase64"),
	};
}

function parseAskChoiceOption(value: unknown): AskChoiceOptionDocument {
	const record = requireRecord(value, "ask choice option");
	return {
		key: requireString(record, "key"),
		label: optionalString(record, "label") ?? "",
		shortLabel: optionalString(record, "shortLabel"),
		value: optionalString(record, "value"),
	};
}

function parseAskInteraction(value: unknown): AskInteractionDocument {
	const record = requireRecord(value, "interaction");
	return {
		interactionID: optionalString(record, "interactionID"),
		taskRunID: optionalString(record, "taskRunID"),
		kind: optionalString(record, "kind"),
		message: optionalString(record, "message"),
		question: optionalString(record, "question"),
		options: optionalArray(record, "options").map(parseAskChoiceOption),
		recommendedOptionKey: optionalString(record, "recommendedOptionKey"),
		selectionMode: optionalString(record, "selectionMode"),
		responseLanguage: optionalString(record, "responseLanguage"),
		targetPlatformUserID: optionalString(record, "targetPlatformUserID"),
		card: optionalString(record, "card"),
	};
}

export function parseCardCompileRequest(value: unknown): CardCompileRequest {
	return { card: requireString(requireRecord(value, "card.compile request"), "card") };
}

export function parseReplySendRequest(value: unknown): ReplySendRequest {
	const record = requireRecord(value, "reply.send request");
	const interactionValue = record.interaction;
	const posted = attachmentsIn(record);
	return {
		replyTargetID: requireString(record, "replyTargetID"),
		answeringMessageID: optionalString(record, "answeringMessageID"),
		answeredMessageIDs: textsIn(record, "answeredMessageIDs"),
		message: postedMessageIn(record, posted),
		taskRunID: optionalString(record, "taskRunID"),
		replyKind: optionalString(record, "replyKind"),
		rawEventID: optionalString(record, "rawEventID"),
		outboxID: optionalString(record, "outboxID"),
		...posted,
		interaction: interactionValue === undefined ? undefined : parseAskInteraction(interactionValue),
		isError: hasFailureNotice(record.failureNotice),
		isRawFailure: record.isRawFailure === true,
		isWordsOnlyAnswer: record.isWordsOnlyAnswer === true,
		failureCause: failureCauseOf(record.failureNotice),
	};
}

function failureCauseOf(value: unknown): string | undefined {
	if (typeof value !== "object" || value === null || !("cause" in value)) return undefined;
	return typeof value.cause === "string" && value.cause !== "" ? value.cause : undefined;
}

function hasFailureNotice(value: unknown): boolean {
	if (typeof value !== "object" || value === null) return false;
	const message = (value as Record<string, unknown>).message;
	return typeof message === "string" && message.trim().length > 0;
}

export function parseInteractionResolveRequest(value: unknown): InteractionResolveRequest {
	const record = requireRecord(value, "interaction.resolve request");
	return {
		replyTargetID: requireString(record, "replyTargetID"),
		messageID: requireString(record, "messageID"),
		interactionID: requireString(record, "interactionID"),
		choiceKey: optionalString(record, "choiceKey") || undefined,
	};
}

export function parseProgressRequest(value: unknown): ProgressRequest {
	const record = requireRecord(value, "progress request");
	return {
		replyTargetID: requireString(record, "replyTargetID"),
		answeringMessageID: optionalString(record, "answeringMessageID"),
	};
}

export function parseReactionRequest(value: unknown): ReactionRequest {
	const record = requireRecord(value, "reaction request");
	return {
		conversationID: optionalString(record, "conversationID"),
		messageID: requireString(record, "messageID"),
		emojiName: requireString(record, "emojiName"),
		reason: optionalString(record, "reason"),
	};
}

export function parseHistoryFetchRequest(value: unknown): HistoryFetchRequest {
	const record = requireRecord(value, "history.fetch request");
	const request = {
		historyCursor: optionalString(record, "historyCursor"),
		threadID: optionalString(record, "threadID"),
		channelID: optionalString(record, "channelID"),
		channelName: optionalString(record, "channelName"),
		limit: optionalNumber(record, "limit"),
		direction: optionalString(record, "direction"),
	};
	if (!request.historyCursor && !request.threadID && !request.channelID && !request.channelName) {
		throw new MalformedRequest("history.fetch needs a historyCursor, a threadID, a channelID, or a channelName");
	}
	return request;
}

export function parseMessageEditRequest(value: unknown): MessageEditRequest {
	const record = requireRecord(value, "message.edit request");
	return {
		replyTargetID: optionalString(record, "replyTargetID") ?? "",
		messageID: requireString(record, "messageID"),
		message: requireString(record, "message"),
		requesterPubkeyHex: optionalString(record, "requesterPubkeyHex"),
		readAsRequester: record.readAsRequester === true,
		mentions: parseMentions(record),
		...attachmentsIn(record),
	};
}

export function parseMessageDeleteRequest(value: unknown): MessageDeleteRequest {
	const record = requireRecord(value, "message_delete request");
	return {
		replyTargetID: optionalString(record, "replyTargetID") ?? "",
		messageID: requireString(record, "messageID"),
		requesterPubkeyHex: optionalString(record, "requesterPubkeyHex"),
		readAsRequester: record.readAsRequester === true,
	};
}

export function parseMessageRepliesRequest(value: unknown): MessageRepliesRequest {
	const record = requireRecord(value, "message.replies request");
	const messageIDs = textsIn(record, "messageIDs");
	if (messageIDs.length === 0) throw new MalformedRequest("message.replies names no message in messageIDs");
	return {
		replyTargetID: optionalString(record, "replyTargetID") ?? "",
		messageIDs,
		requesterPubkeyHex: optionalString(record, "requesterPubkeyHex"),
		readAsRequester: record.readAsRequester === true,
	};
}

export function parseMessageSearchRequest(value: unknown): MessageSearchRequest {
	const record = requireRecord(value, "message.search request");
	const request: MessageSearchRequest = {
		replyTargetID: optionalString(record, "replyTargetID"),
		channelID: optionalString(record, "channelID"),
		rootMessageID: optionalString(record, "rootMessageID"),
		messageIDs: optionalArray(record, "messageIDs").filter(
			(entry): entry is string => typeof entry === "string" && entry.trim() !== "",
		),
		authoredBy: optionalString(record, "authoredBy"),
		requesterPubkeyHex: optionalString(record, "requesterPubkeyHex"),
		readAsRequester: record.readAsRequester === true,
		queries: optionalArray(record, "queries").filter(
			(entry): entry is string => typeof entry === "string" && entry.trim() !== "",
		),
		limit: optionalNumber(record, "limit"),
		cursor: optionalString(record, "cursor"),
		threadRootsOnly: record.threadRootsOnly === true,
		changedSince: optionalTime(optionalString(record, "changedSince"), "changedSince"),
	};
	return request;
}

export function parseDirectMessageSendRequest(value: unknown): DirectMessageSendRequest {
	const record = requireRecord(value, "dm.send request");
	return {
		userSecretHex: requireString(record, "userSecretHex"),
		message: optionalString(record, "message") ?? "",
		attachments: optionalArray(record, "attachments").map(parseReplyAttachment),
		channelId: optionalString(record, "channelId"),
		replyToRootId: optionalString(record, "replyToRootId"),
		counterpartPubkeyHex: optionalString(record, "counterpartPubkeyHex"),
	};
}

export function parseDirectMessagePostRequest(value: unknown): DirectMessagePostRequest {
	const record = requireRecord(value, "dm.post request");
	const counterpartPubkeyHex = requireString(record, "counterpartPubkeyHex").toLowerCase();
	if (!/^[0-9a-f]{64}$/.test(counterpartPubkeyHex)) {
		throw new MalformedRequest("counterpartPubkeyHex must be 64 hex characters");
	}
	return { counterpartPubkeyHex, message: requireString(record, "message") };
}

export function parseDirectMessageEnsureRequest(value: unknown): DirectMessageEnsureRequest {
	const record = requireRecord(value, "dm.ensure request");
	return {
		userSecretHex: requireString(record, "userSecretHex"),
		channelId: optionalString(record, "channelId"),
		counterpartPubkeyHex: optionalString(record, "counterpartPubkeyHex"),
	};
}

export function parseDirectMessageOpenRequest(value: unknown): DirectMessageOpenRequest {
	const record = requireRecord(value, "dm.open request");
	return { externalUserID: requireString(record, "externalUserID") };
}

export function parseConversationsListRequest(value: unknown): { userSecretHex: string } {
	const record = requireRecord(value, "conversations.list request");
	return { userSecretHex: requireString(record, "userSecretHex") };
}

export function parsePeopleListRequest(value: unknown): { userSecretHex: string } {
	const record = requireRecord(value, "people.list request");
	return { userSecretHex: requireString(record, "userSecretHex") };
}

export function parseChannelEnsureRequest(value: unknown): ChannelEnsureRequest {
	const record = requireRecord(value, "channel.ensure request");
	return {
		name: requireString(record, "name"),
		displayName: optionalString(record, "displayName"),
		description: optionalString(record, "description"),
		topic: optionalString(record, "topic"),
	};
}

function parseInputAttachment(value: unknown): InputAttachmentDocument {
	const record = requireRecord(value, "input attachment");
	return {
		platform: optionalString(record, "platform"),
		fileID: optionalString(record, "fileID"),
		url: optionalString(record, "url"),
		messageID: optionalString(record, "messageID"),
		filename: optionalString(record, "filename"),
		contentType: optionalString(record, "contentType"),
		sizeBytes: optionalNumber(record, "sizeBytes"),
	};
}

export function parseMessagePostRequest(value: unknown): MessagePostRequest {
	const record = requireRecord(value, "message.post request");
	const posted = attachmentsIn(record);
	const request: MessagePostRequest = {
		threadID: optionalString(record, "threadID"),
		channelID: optionalString(record, "channelID"),
		channelName: optionalString(record, "channelName"),
		message: postedMessageIn(record, posted),
		mentions: parseMentions(record),
		sendID: optionalString(record, "sendID"),
		...posted,
	};
	if (!request.threadID && !request.channelID && !request.channelName) {
		throw new Error("message.post requires threadID, channelID, or channelName");
	}
	return request;
}

export function parseWebhookPostRequest(value: unknown): WebhookPostRequest {
	const record = requireRecord(value, "webhook.post request");
	return {
		channelID: requireString(record, "channelID"),
		webhookName: requireString(record, "webhookName"),
		message: requireString(record, "message"),
		sendID: requireString(record, "sendID"),
		sentAtSeconds: requireWholeNumber(record, "sentAtSeconds"),
	};
}

function requireWholeNumber(record: Record<string, unknown>, key: string): number {
	const value = record[key];
	if (typeof value !== "number" || !Number.isSafeInteger(value)) throw new MalformedRequest(`${key} must be a whole number`);
	return value;
}

export function parseAttachmentImportRequest(value: unknown): AttachmentImportRequest {
	const record = requireRecord(value, "attachments.import request");
	return {
		messageID: requireString(record, "messageID"),
		targetDirectoryPath: requireString(record, "targetDirectoryPath"),
		inputAttachments: optionalArray(record, "inputAttachments").map(parseInputAttachment),
	};
}

export function parseIdentityResolveRequest(value: unknown): IdentityResolveRequest {
	const record = requireRecord(value, "identity.resolve request");
	return { senderID: requireString(record, "senderID") };
}
