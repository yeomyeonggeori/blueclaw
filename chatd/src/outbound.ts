import type { AdapterPostableMessage, FileUpload } from "chat";
import { BuzzAdapter, type BuzzMessageSearchCandidate } from "./adapters/buzz/adapter.ts";
import type { MattermostAdapter } from "./adapters/mattermost/adapter.ts";
import type { ChatdConfiguration } from "./configuration.ts";
import type { AttachmentAlreadyKept } from "./outgoing-attachment.ts";
import { fetchAttachmentForDirectory, supportsAttachmentFetching } from "./outbound-attachments.ts";
import { supportsChannelProvisioning } from "./channels.ts";
import {
	deletionsTo,
	ensureUserDirectMessageChannel,
	listUserConversations,
	pubkeyFromSecret,
	sendChannelMessageAsUser,
	sendDirectMessageAsUser,
	sendTags,
	type UserMessage,
} from "./adapters/buzz/user-session.ts";
import { mentionTags, type UserMentions } from "./adapters/buzz/user-mentions.ts";
import {
	decodeChannelWindowCursor,
	encodeChannelWindowCursor,
	readChannelWindowAsUser,
	type ChannelWindowCursor,
} from "./adapters/buzz/channel-window.ts";
import { publisherClockAllowanceSeconds } from "./adapters/buzz/publisher-clock.ts";
import { personalMessageOf } from "./personal/personal-message.ts";
import { encodeHistoryCursor } from "./visible-context.ts";
import { CardRefused, compileCard, type CardAction } from "./card.ts";
import { withWhatEachOptionSends } from "./card-press.ts";
import { buildVisibleContext, decodeHistoryCursor } from "./visible-context.ts";
import {
	parseAttachmentImportRequest,
	parseCardCompileRequest,
	parseChannelEnsureRequest,
	parseDirectMessageEnsureRequest,
	parseDirectMessageOpenRequest,
	parseDirectMessagePostRequest,
	parseConversationsListRequest,
	parsePeopleListRequest,
	parseDirectMessageSendRequest,
	parseHistoryFetchRequest,
	parseIdentityResolveRequest,
	parseInteractionResolveRequest,
	parseMessageDeleteRequest,
	parseMessageEditRequest,
	parseMessagePostRequest,
	parseMessageRepliesRequest,
	parseMessageSearchRequest,
	parseProgressRequest,
	parseReactionRequest,
	parseReplySendRequest,
	parseWebhookPostRequest,
} from "./outbound-parse.ts";
import {
	MessageChangeRefused,
	MessageReadRefused,
	isElevatedIn,
	requesterSigningSecret,
	signerForMessageChange,
	signingKeyring,
} from "./message-ownership.ts";
import { withRelayAs } from "./adapters/buzz/relay-pool.ts";
import { firstTagValue, threadTagsOf, type BuzzEvent } from "./adapters/buzz/types.ts";
import { seenByBoth, type QueryingRelay } from "./adapters/buzz/deletions.ts";
import { ThreadPartlyDeleted, deleteThread, repliesUnder } from "./adapters/buzz/thread-deletion.ts";
import { RelayLoginRefused, RelayQueryIncomplete } from "./adapters/buzz/relay-connection.ts";
import { personCapabilities, type PersonCapability } from "./personal/capabilities.ts";
import { requesterCapabilityNamed } from "./personal/as-the-requester.ts";
import { MalformedRequest } from "./personal/parse.ts";
import {
	decodeMessageSearchCursor,
	encodeMessageSearchCursor,
	firstMessageSearchPage,
	type MessageSearchPage,
	messageSearchMostResults,
} from "./message-search.ts";
import {
	CredentialRefused,
	MediaRefused,
	UnsupportedByPlatform,
	type PersonalGateway,
	type PersonalMentions,
} from "./personal/gateway.ts";
import {
	LastOwnerCannotLeave,
	NotChannelManager,
	NotChannelOwner,
	OwnershipPartlyHandedOver,
	TargetIsChannelOwner,
} from "./adapters/buzz/user-channels.ts";
import { askKindOf, askTags } from "./adapters/buzz/ask-tags.ts";
import { answersTags, rawFailureTag, replyKindTag, webhookTag, webhookThatWrote, wordsOnlyAnswerTag } from "./event-tags.ts";
import type {
	AgentPartDocument,
	AskInteractionDocument,
	AttachmentImportResponse,
	ChannelEnsureResponse,
	DirectMessageEnsureResponse,
	DirectMessageOpenResponse,
	DirectMessagePostResponse,
	ConversationsListResponse,
	PeopleListResponse,
	DirectMessageSendResponse,
	HistoryFetchResponse,
	IdentityResolveResponse,
	IdentitySelfResponse,
	InputAttachmentDocument,
	MessageDetails,
	MessagePostRequest,
	MessagePostResponse,
	MessageRepliesResponse,
	MessageSearchCandidateDocument,
	MessageSearchRequest,
	MessageSearchResponse,
	ProgressRequest,
	ReplyAttachmentDocument,
	ReplySendRequest,
	ReplySendResponse,
	WebhookPostResponse,
} from "./outbound-types.ts";

type PlatformChatAdapter = MattermostAdapter | BuzzAdapter;

type CapabilityHandler = (
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestDocument: unknown,
) => Promise<object>;

const OUTBOUND_ROUTE_PATTERN = /^\/v1\/platform\/([^/]+)\/([^/]+)$/;

const capabilityHandlers: Record<string, CapabilityHandler> = {
	"reply.send": handleReplySend,
	"progress.start": handleProgressStart,
	"progress.stop": handleProgressStop,
	"reaction.add": handleReactionAdd,
	"reaction.remove": handleReactionRemove,
	"history.fetch": handleHistoryFetch,
	"attachments.import": handleAttachmentsImport,
	"identity.resolve": handleIdentityResolve,
	"identity.self": handleIdentitySelf,
	"channel.ensure": handleChannelEnsure,
	"dm.ensure": handleDirectMessageEnsure,
	"dm.open": handleDirectMessageOpen,
	"dm.post": handleDirectMessagePost,
	"dm.send": handleDirectMessageSend,
	"conversations.list": handleConversationsList,
	"channels.list": handleChannelsList,
	"people.list": handlePeopleList,
	"message.edit": handleMessageEdit,
	"message.post": handleMessagePost,
	"message.search": handleMessageSearch,
	"message_delete": handleMessageDelete,
	"message.replies": handleMessageReplies,
	"webhook.post": handleWebhookPost,
	"interaction.resolve": handleInteractionResolve,
	"card.compile": handleCardCompile,
};

export function createOutboundHandler(
	adapters: Record<string, PlatformChatAdapter>,
	configuration: ChatdConfiguration,
	personalGateways: Record<string, PersonalGateway> = {},
): (request: Request) => Promise<Response> {
	return async function handleOutboundRequest(request: Request): Promise<Response> {
		if (request.method !== "POST") {
			return jsonResponse(405, { error: "method not allowed" });
		}

		const routeMatch = OUTBOUND_ROUTE_PATTERN.exec(new URL(request.url).pathname);
		if (!routeMatch) {
			return jsonResponse(404, { error: "not found" });
		}

		const [, platform, capabilityName] = routeMatch;
		if (!platform || !capabilityName) {
			return jsonResponse(404, { error: "not found" });
		}
		const adapter = adapters[platform];
		if (!adapter) {
			return jsonResponse(404, { error: `unknown platform ${platform}` });
		}

		const personCapability = personCapabilityNamed(capabilityName, configuration);
		const handler = capabilityHandlers[capabilityName];
		if (!personCapability && !handler) {
			return jsonResponse(404, { error: `unknown capability ${capabilityName}` });
		}

		let requestDocument: unknown;
		try {
			requestDocument = await request.json();
		} catch {
			return jsonResponse(400, { error: "expected a JSON body" });
		}

		if (personCapability) {
			return answerAsPerson(personCapability, personalGateways[platform], platform, requestDocument, agentExternalIDOf(adapter));
		}

		try {
			const responseDocument = await handler?.(adapter, configuration, requestDocument);
			return jsonResponse(200, responseDocument ?? {});
		} catch (error) {
			if (error instanceof MalformedRequest) {
				return jsonResponse(400, { error: error.message });
			}
			if (error instanceof ThreadPartlyDeleted) {
			return jsonResponse(409, { error: error.message, reason: error.reason, remaining: error.remaining });
		}
		if (error instanceof MessageChangeRefused || error instanceof MessageReadRefused) {
				return jsonResponse(403, { error: error.message });
			}
			return jsonResponse(502, { error: error instanceof Error ? error.message : String(error) });
		}
	};
}

function personCapabilityNamed(capabilityName: string, configuration: ChatdConfiguration): PersonCapability | undefined {
	return personCapabilities[capabilityName] ?? requesterCapabilityNamed(capabilityName, configuration.admindBaseURL);
}

function agentExternalIDOf(adapter: PlatformChatAdapter): string | undefined {
	if ("botUserId" in adapter && typeof adapter.botUserId === "string") return adapter.botUserId;
	if ("botPubkey" in adapter && typeof adapter.botPubkey === "string") return adapter.botPubkey;
	return undefined;
}

async function answerAsPerson(
	capability: PersonCapability,
	gateway: PersonalGateway | undefined,
	platform: string,
	requestDocument: unknown,
	agentExternalID?: string,
): Promise<Response> {
	if (!gateway) {
		return jsonResponse(404, { error: `${platform} cannot act as a person` });
	}
	try {
		const answered = await capability(gateway, requestDocument, agentExternalID);
		return answered instanceof Response ? answered : jsonResponse(200, answered);
	} catch (error) {
		if (error instanceof MalformedRequest) {
			return jsonResponse(400, { error: error.message });
		}
		if (error instanceof CredentialRefused) {
			return jsonResponse(401, { error: error.message });
		}
		if (error instanceof RelayLoginRefused) {
			return jsonResponse(401, { error: error.message, reason: error.reason });
		}
		if (error instanceof MediaRefused) {
			return jsonResponse(415, { error: error.message });
		}
		if (error instanceof LastOwnerCannotLeave) {
			return jsonResponse(409, { error: error.message, reason: error.reason });
		}
		if (error instanceof NotChannelOwner || error instanceof NotChannelManager) {
			return jsonResponse(409, { error: error.message, reason: error.reason });
		}
		if (error instanceof OwnershipPartlyHandedOver) {
			return jsonResponse(409, { error: error.message, reason: error.reason });
		}
		if (error instanceof TargetIsChannelOwner) {
			return jsonResponse(409, { error: error.message, reason: error.reason });
		}
		if (error instanceof UnsupportedByPlatform) {
			return jsonResponse(501, { error: error.message, reason: error.reason, platform: error.platform });
		}
		if (error instanceof ThreadPartlyDeleted) {
			return jsonResponse(409, { error: error.message, reason: error.reason, remaining: error.remaining });
		}
		return jsonResponse(502, { error: error instanceof Error ? error.message : String(error) });
	}
}

function jsonResponse(statusCode: number, body: object): Response {
	return new Response(JSON.stringify(body), {
		status: statusCode,
		headers: { "Content-Type": "application/json" },
	});
}

async function handleReplySend(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<ReplySendResponse> {
	const requestDocument = parseReplySendRequest(requestBody);
	const fileUploads = await buildFileUploads(requestDocument.attachments ?? []);
	const message = buildPostableMessage(requestDocument, fileUploads);
	// The thread says where the reply belongs and the answered message says what it
	// is a reply to. Without the second, somebody who wrote deep in a thread finds
	// the answer at the top of it.
	const tags = [
		...replyKindTagsFor(adapter, requestDocument),
		...questionTagsFor(adapter, requestDocument.interaction),
		...answeringTagsFor(adapter, requestDocument.answeringMessageID),
		...answersTags(requestDocument.answeredMessageIDs),
	];
	const posted = await postIntoThread(adapter, requestDocument.replyTargetID, message, tags, requestDocument.keptAttachments);
	return { dispatchID: posted.id };
}

async function postIntoThread(
	adapter: PlatformChatAdapter,
	threadID: string,
	message: AdapterPostableMessage,
	tags: string[][],
	keptAttachments: AttachmentAlreadyKept[],
): Promise<{ id: string }> {
	if (adapter instanceof BuzzAdapter) return adapter.postMessage(threadID, message, tags, keptAttachments);
	if (keptAttachments.length > 0) throw new MalformedRequest(`${adapter.name} cannot link a file its messenger already keeps`);
	return adapter.postMessage(threadID, message);
}

function replyKindTagsFor(adapter: PlatformChatAdapter, requestDocument: ReplySendRequest): string[][] {
	if (!(adapter instanceof BuzzAdapter)) return [];
	if (requestDocument.replyKind === "progress" || requestDocument.replyKind === "checkpoint") return [replyKindTag(requestDocument.replyKind)];
	if (requestDocument.isRawFailure) return [replyKindTag("error"), rawFailureTag(requestDocument.failureCause)];
	if (requestDocument.isWordsOnlyAnswer) return [replyKindTag("error"), wordsOnlyAnswerTag(requestDocument.failureCause)];
	if (requestDocument.isError) return [replyKindTag("error")];
	return [];
}

function questionTagsFor(adapter: PlatformChatAdapter, interaction: AskInteractionDocument | undefined): string[][] {
	if (!(adapter instanceof BuzzAdapter) || !interaction?.interactionID) return [];
	const options = interaction.options ?? [];
	if (options.length === 0) return [];
	return askTags({
		interactionID: interaction.interactionID,
		kind: askKindOf(interaction.kind),
		targetExternalID: interaction.targetPlatformUserID ?? "",
		options,
		recommendedOptionKey: interaction.recommendedOptionKey,
		card: drawnCard(interaction),
	});
}

function drawnCard(interaction: AskInteractionDocument): unknown[] | undefined {
	if (!interaction.card) return undefined;
	try {
		return compileCard(interaction.card).messages;
	} catch (error) {
		if (!(error instanceof CardRefused)) throw error;
		console.error("chatd.card.refused_after_the_gate_took_it", { interactionID: interaction.interactionID, refusal: error.message });
		return undefined;
	}
}

async function handleCardCompile(
	_adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<{ actions: CardAction[] } | { refusal: string }> {
	const requestDocument = parseCardCompileRequest(requestBody);
	try {
		return { actions: compileCard(requestDocument.card).actions };
	} catch (error) {
		if (error instanceof CardRefused) return { refusal: error.message };
		throw error;
	}
}

async function handleInteractionResolve(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<Record<string, never>> {
	const requestDocument = parseInteractionResolveRequest(requestBody);
	if (!(adapter instanceof BuzzAdapter)) return {};
	await adapter.recordInteractionResolution(
		requestDocument.replyTargetID,
		requestDocument.messageID,
		requestDocument.interactionID,
		requestDocument.choiceKey,
	);
	return {};
}

function buildPostableMessage(
	requestDocument: ReplySendRequest,
	fileUploads: FileUpload[],
): AdapterPostableMessage {
	const markdown = messageCarryingItsOptions(requestDocument);
	if (fileUploads.length > 0) {
		return { markdown, files: fileUploads };
	}
	return markdown;
}

function messageCarryingItsOptions(requestDocument: ReplySendRequest): string {
	const options = (requestDocument.interaction?.options ?? []).filter((option) => option.label.trim() !== "");
	if (options.length === 0) {
		return requestDocument.message;
	}
	const written = requestDocument.message.trim();
	const question = (requestDocument.interaction?.question ?? "").trim();
	const stillToAsk = written.includes(question) ? "" : question;
	const numbered = options
		.map((option, position) => `${position + 1}. ${option.label}`)
		.join("\n");
	return [written, stillToAsk, numbered].filter((part) => part !== "").join("\n\n");
}

async function buildFileUploads(attachments: ReplyAttachmentDocument[]): Promise<FileUpload[]> {
	const fileUploads: FileUpload[] = [];
	for (const attachment of attachments) {
		const fileBytes = await readAttachmentBytes(attachment);
		if (!fileBytes) {
			continue;
		}
		fileUploads.push({
			data: fileBytes,
			filename: attachment.filename?.trim() || "attachment",
			mimeType: attachment.contentType,
		});
	}
	return fileUploads;
}

async function readAttachmentBytes(attachment: ReplyAttachmentDocument): Promise<Buffer | null> {
	if (attachment.contentBase64) {
		return Buffer.from(attachment.contentBase64, "base64");
	}
	if (attachment.devicePath) {
		const file = Bun.file(attachment.devicePath);
		if (await file.exists()) {
			return Buffer.from(await file.arrayBuffer());
		}
	}
	return null;
}

async function handleProgressStart(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<Record<string, never>> {
	const requestDocument = parseProgressRequest(requestBody);
	await adapter.startTyping(threadHoldingTheAnsweredMessage(adapter, requestDocument));
	return {};
}

function threadHoldingTheAnsweredMessage(adapter: PlatformChatAdapter, request: ProgressRequest): string {
	const answered = request.answeringMessageID?.trim();
	if (!answered || !(adapter instanceof BuzzAdapter)) return request.replyTargetID;
	return adapter.historyScopeThreadId(request.replyTargetID, answered);
}

async function handleProgressStop(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<Record<string, never>> {
	if (!(adapter instanceof BuzzAdapter)) return {};
	await adapter.stopTyping(threadHoldingTheAnsweredMessage(adapter, parseProgressRequest(requestBody)));
	return {};
}

async function handleReactionAdd(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<Record<string, never>> {
	const requestDocument = parseReactionRequest(requestBody);
	await adapter.addReaction("", requestDocument.messageID, requestDocument.emojiName);
	return {};
}

async function handleReactionRemove(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<Record<string, never>> {
	const requestDocument = parseReactionRequest(requestBody);
	await adapter.removeReaction("", requestDocument.messageID, requestDocument.emojiName);
	return {};
}

function requireBuzzAdapterForDirectMessages(adapter: PlatformChatAdapter): BuzzAdapter {
	if (!(adapter instanceof BuzzAdapter)) {
		throw new Error(`platform ${adapter.name} does not support user direct messages`);
	}
	return adapter;
}

async function handleDirectMessageEnsure(
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<DirectMessageEnsureResponse> {
	const requestDocument = parseDirectMessageEnsureRequest(requestBody);
	const buzzAdapter = requireBuzzAdapterForDirectMessages(adapter);
	if (requestDocument.channelId) {
		const replyTargetID = buzzAdapter.encodeThreadId({ channelId: requestDocument.channelId });
		return {
			channelID: requestDocument.channelId,
			replyTargetID,
			historyCursor: encodeHistoryCursor({ threadId: replyTargetID }),
			userPubkeyHex: pubkeyFromSecret(requestDocument.userSecretHex),
		};
	}
	const channel = await ensureUserDirectMessageChannel(
		requireBuzzRelayURL(configuration),
		requestDocument.userSecretHex,
		requestDocument.counterpartPubkeyHex ?? buzzAdapter.botPubkey,
	);
	const replyTargetID = buzzAdapter.encodeThreadId({ channelId: channel.channelID });
	const botUser = await buzzAdapter.getUser(buzzAdapter.botPubkey).catch(() => null);
	return {
		channelID: channel.channelID,
		replyTargetID,
		historyCursor: encodeHistoryCursor({ threadId: replyTargetID }),
		userPubkeyHex: channel.userPubkeyHex,
		botName: botUser?.fullName,
		botAvatarURL: botUser?.avatarUrl,
	};
}

async function handleDirectMessageOpen(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<DirectMessageOpenResponse> {
	const requestDocument = parseDirectMessageOpenRequest(requestBody);
	if (!("openDM" in adapter) || typeof adapter.openDM !== "function") {
		throw new Error(`platform ${adapter.name} does not support opening direct messages`);
	}
	const threadID = await adapter.openDM(requestDocument.externalUserID);
	return {
		conversationID: adapter.channelIdFromThreadId(threadID),
		replyTargetID: threadID,
	};
}

async function handleChannelsList(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	_requestBody: unknown,
): Promise<{ channels: Array<{ channelID: string; name: string }> }> {
	if (!(adapter instanceof BuzzAdapter)) {
		throw new MalformedRequest(`platform ${adapter.name} has no channel directory`);
	}
	return { channels: await adapter.listChannels() };
}

async function handleConversationsList(
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<ConversationsListResponse> {
	const requestDocument = parseConversationsListRequest(requestBody);
	requireBuzzAdapterForDirectMessages(adapter);
	const conversations = await listUserConversations(
		requireBuzzRelayURL(configuration),
		requestDocument.userSecretHex,
	);
	return {
		conversations: conversations.map((conversation) => ({
			id: conversation.channelID,
			name: conversation.name,
			kind: conversation.isDM ? "dm" : "group",
			avatarURL: conversation.avatarURL,
			participantExternalIDs: conversation.participantPubkeyHexes,
		})),
	};
}

async function handlePeopleList(
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<PeopleListResponse> {
	const requestDocument = parsePeopleListRequest(requestBody);
	const buzzAdapter = requireBuzzAdapterForDirectMessages(adapter);
	const people = await buzzAdapter.listPeople(pubkeyFromSecret(requestDocument.userSecretHex));
	return { people };
}

// The agent's own DM to a member: chatd signs with the key it already answers
// as, so no secret crosses this boundary — the caller supplies only the
// member's public key.
async function handleDirectMessagePost(
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<DirectMessagePostResponse> {
	const requestDocument = parseDirectMessagePostRequest(requestBody);
	requireBuzzAdapterForDirectMessages(adapter);
	const relayURL = requireBuzzRelayURL(configuration);
	const agentSecretHex = configuration.buzz?.privateKeyHex;
	if (!agentSecretHex) throw new Error("buzz agent key is not configured");
	const channel = await ensureUserDirectMessageChannel(
		relayURL,
		agentSecretHex,
		requestDocument.counterpartPubkeyHex,
	);
	const messageID = await sendDirectMessageAsUser({
		relayURL,
		userSecretHex: agentSecretHex,
		counterpartPubkeyHex: requestDocument.counterpartPubkeyHex,
		message: requestDocument.message,
	});
	return { channelID: channel.channelID, messageID };
}

async function handleDirectMessageSend(
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<DirectMessageSendResponse> {
	const requestDocument = parseDirectMessageSendRequest(requestBody);
	const buzzAdapter = requireBuzzAdapterForDirectMessages(adapter);
	const relayURL = requireBuzzRelayURL(configuration);
	const attachments = (requestDocument.attachments ?? []).map((attachment) => ({
		contentBase64: attachment.contentBase64 ?? "",
		filename: attachment.filename ?? "",
		contentType: attachment.contentType ?? "application/octet-stream",
	}));
	if (requestDocument.channelId) {
		const sent = await sendChannelMessageAsUser({
			relayURL,
			userSecretHex: requestDocument.userSecretHex,
			channelID: requestDocument.channelId,
			message: requestDocument.message,
			attachments,
			replyToRootId: requestDocument.replyToRootId,
		});
		return {
			channelID: requestDocument.channelId,
			replyTargetID: buzzAdapter.encodeThreadId({ channelId: requestDocument.channelId }),
			messageID: sent.id,
		};
	}
	// A person writing from the messenger web is writing to the agent, and says
	// so by naming nobody. A message the agent was asked to pass on is addressed
	// to the colleague, and goes out under the name of whoever asked for it.
	const counterpartPubkeyHex = requestDocument.counterpartPubkeyHex ?? buzzAdapter.botPubkey;
	const channel = await ensureUserDirectMessageChannel(
		relayURL,
		requestDocument.userSecretHex,
		counterpartPubkeyHex,
	);
	const messageID = await sendDirectMessageAsUser({
		relayURL,
		userSecretHex: requestDocument.userSecretHex,
		counterpartPubkeyHex,
		message: requestDocument.message,
		attachments,
	});
	return {
		channelID: channel.channelID,
		replyTargetID: buzzAdapter.encodeThreadId({ channelId: channel.channelID }),
		messageID,
	};
}

function requireBuzzRelayURL(configuration: ChatdConfiguration): string {
	const relayURL = configuration.buzz?.relayURL;
	if (!relayURL) throw new Error("buzz relay is not configured");
	return relayURL;
}

async function handleChannelEnsure(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<ChannelEnsureResponse> {
	const requestDocument = parseChannelEnsureRequest(requestBody);
	if (!supportsChannelProvisioning(adapter)) {
		throw new Error(`platform ${adapter.name} cannot provision channels`);
	}
	return await adapter.ensureChannel(requestDocument);
}

async function handleMessageEdit(
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<ReplySendResponse> {
	const requestDocument = parseMessageEditRequest(requestBody);
	const fileUploads = await buildFileUploads(requestDocument.attachments ?? []);
	const carriesFiles = fileUploads.length > 0 || requestDocument.keptAttachments.length > 0;
	if (carriesFiles && !(adapter instanceof BuzzAdapter)) {
		throw new MalformedRequest(`platform ${adapter.name} cannot attach files to an edit`);
	}
	if (requestDocument.mentions && !(adapter instanceof BuzzAdapter)) {
		throw new MalformedRequest(`platform ${adapter.name} cannot mention anyone in an edit`);
	}
	const message: AdapterPostableMessage =
		fileUploads.length > 0 ? { markdown: requestDocument.message, files: fileUploads } : requestDocument.message;
	if (!(adapter instanceof BuzzAdapter)) {
		const result = await adapter.editMessage(requestDocument.replyTargetID, requestDocument.messageID, message);
		return { dispatchID: result.id };
	}
	return await withTheMessageToChange(adapter, configuration, requestDocument, async (target) => {
		if (webhookThatWrote(target.event, adapter.botPubkey)) {
			throw new MessageChangeRefused(`message ${target.event.id} came in through a webhook, and nobody here edits what an outside service wrote`);
		}
		const result = await adapter.editMessage(target.threadID, target.event.id, message, {
			signerSecretHex: target.signerSecretHex,
			keptAttachments: requestDocument.keptAttachments,
			mentions: calledOn(requestDocument.mentions),
			target,
		});
		return { dispatchID: result.id };
	});
}

async function handleMessageDelete(
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<Record<string, never>> {
	const requestDocument = parseMessageDeleteRequest(requestBody);
	if (!(adapter instanceof BuzzAdapter)) {
		await adapter.deleteMessage(requestDocument.replyTargetID, requestDocument.messageID);
		return {};
	}
	const keyring = signingKeyring(configuration.admindBaseURL);
	return await withTheMessageToChange(adapter, configuration, requestDocument, async (target) => {
		const isAskedByAChannelAdministrator = () =>
			isElevatedIn(adapter, target.channelID, (requestDocument.requesterPubkeyHex ?? "").trim().toLowerCase(), true);
		if (webhookThatWrote(target.event, adapter.botPubkey) && !(await isAskedByAChannelAdministrator())) {
			throw new MessageChangeRefused(`message ${target.event.id} came in through a webhook, and only an owner or an admin of its channel deletes it`);
		}
		await deleteThread({
			relay: target.relay,
			channelID: target.channelID,
			rootEventId: target.event.id,
			mayClearReplies: async () => target.event.pubkey !== adapter.botPubkey || isAskedByAChannelAdministrator(),
			deleteRoot: () => adapter.deleteMessage(target.threadID, target.event.id, target.signerSecretHex),
			deleteReply: async (reply) =>
				adapter.deleteMessage(
					target.threadID,
					reply.id,
					reply.pubkey === adapter.botPubkey ? undefined : await keyring(reply.pubkey, reply.id),
				),
		});
		return {};
	});
}

async function handleMessageReplies(
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<MessageRepliesResponse> {
	const requestDocument = parseMessageRepliesRequest(requestBody);
	if (!(adapter instanceof BuzzAdapter)) {
		throw new MalformedRequest(`platform ${adapter.name} does not serve message.replies`);
	}
	return await throughTheRelayAChangeReads(adapter, configuration, requestDocument, async (relay) => {
		const messages = await relay.query({ ids: requestDocument.messageIDs });
		const threads = await Promise.all(
			messages.map(async (message) =>
				repliesUnder(relay, await channelHolding(adapter, message, requestDocument.replyTargetID), message.id),
			),
		);
		const replies = threads.flatMap((thread) => thread.replies);
		const takenBack = await deletionsTo(relay, replies.map((reply) => reply.id));
		return {
			replies: replies
				.filter((reply) => !takenBack.has(reply.id))
				.map((reply) => ({
					messageID: reply.id,
					rootMessageID: threadTagsOf(reply).rootEventId ?? "",
					authorPubkeyHex: reply.pubkey,
					authoredByAssistant: reply.pubkey === adapter.botPubkey,
				})),
			isWhole: threads.every((thread) => thread.wholeThread),
		};
	});
}

type ChangingRelay = QueryingRelay & {
	queryComplete: (filter: object) => Promise<{ events: BuzzEvent[]; complete: boolean }>;
};

type MessageToChange = {
	event: BuzzEvent;
	channelID: string;
	threadID: string;
	relay: ChangingRelay;
	signerSecretHex: string | undefined;
};

type MessageChangeRequest = {
	replyTargetID: string;
	messageID: string;
	requesterPubkeyHex?: string;
	readAsRequester?: boolean;
};

async function withTheMessageToChange<Result>(
	adapter: BuzzAdapter,
	configuration: ChatdConfiguration,
	request: MessageChangeRequest,
	change: (target: MessageToChange) => Promise<Result>,
): Promise<Result> {
	return await throughTheRelayAChangeReads(adapter, configuration, request, async (relay) => {
		const [event] = await relay.query({ ids: [request.messageID], limit: 1 });
		if (!event) {
			throw new MessageChangeRefused(
				`message ${request.messageID} cannot be read from this relay, so it cannot be changed`,
			);
		}
		const channelID = await channelHolding(adapter, event, request.replyTargetID);
		return await change({
			event,
			channelID,
			threadID: adapter.encodeThreadId({ channelId: channelID }),
			relay,
			signerSecretHex: await signerForMessageChange(
				adapter,
				event,
				request.requesterPubkeyHex,
				configuration.admindBaseURL,
			),
		});
	});
}

async function channelHolding(adapter: BuzzAdapter, event: BuzzEvent, replyTargetID: string): Promise<string> {
	return firstTagValue(event, "h") ?? (await adapter.channelOwningMessage(replyTargetID, event.id));
}

// A change is made to the message its reader can read: the agent's own relay
// shows the agent's rooms, and a person's own call reads with their key, which
// is the only one that opens a conversation the agent is not in.
async function throughTheRelayAChangeReads<Result>(
	adapter: BuzzAdapter,
	configuration: ChatdConfiguration,
	request: { requesterPubkeyHex?: string; readAsRequester?: boolean },
	work: (relay: ChangingRelay) => Promise<Result>,
): Promise<Result> {
	if (!request.readAsRequester) {
		return await work({
			query: (filter) => adapter.reader.query(filter),
			queryComplete: (filter) => adapter.queryComplete(filter),
		});
	}
	const requesterSecretHex = await requesterSigningSecret(
		request.requesterPubkeyHex,
		configuration.admindBaseURL,
		(reason) => new MessageChangeRefused(reason),
	);
	return await withRelayAs(
		requireBuzzRelayURL(configuration),
		requesterSecretHex,
		configuration.buzz?.authTagJSON,
		work,
	);
}

// A caller that was never spoken to in a channel holds no cursor for it, so the
// channel's own name is enough to start reading, the way message.post already
// resolves one to post into.
async function historyThreadIdForChannel(
	adapter: PlatformChatAdapter,
	requestDocument: { channelID?: string; channelName?: string },
): Promise<string> {
	const channelID = await resolveMessagePostChannelID(adapter, requestDocument);
	return adapter.encodeThreadId({ channelId: channelID });
}

const messageSearchDefaultLimit = 25;

async function handleMessageSearch(
	adapter: PlatformChatAdapter,
	configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<MessageSearchResponse> {
	const requestDocument = parseMessageSearchRequest(requestBody);
	if (!(adapter instanceof BuzzAdapter)) {
		throw new MalformedRequest(`platform ${adapter.name} does not serve message.search`);
	}
	const hasMessageIDs = (requestDocument.messageIDs?.length ?? 0) > 0;
	// An ID names one exact message wherever it lives, so reading by ID needs no
	// channel; every other search reads a channel's record and must name one.
	const channelId = hasMessageIDs ? "" : await resolveMessageSearchChannelId(adapter, requestDocument);
	const readAt = new Date();
	const requesterSecretHex = await requesterSigningSecret(
		requestDocument.requesterPubkeyHex,
		configuration.admindBaseURL,
		(reason) => new MessageReadRefused(reason),
	);
	const relayURL = requireBuzzRelayURL(configuration);
	const found = await withRelayAs(relayURL, requesterSecretHex, configuration.buzz?.authTagJSON, (requesterRelay) => {
		const reader = readerOfASearch(adapter.reader, requesterRelay, requestDocument.readAsRequester === true);
		if (requestDocument.threadRootsOnly) {
			return threadRootsFound(adapter, reader, { relayURL, requesterSecretHex, channelId, requestDocument });
		}
		return messagesFound(adapter, reader, { channelId, readAt, requestDocument });
	});
	return {
		channelID: channelId || found.candidates[0]?.channelID || "",
		agentPubkeyHex: adapter.botPubkey,
		candidates: found.candidates,
		nextCursor: found.nextCursor,
		...(!requestDocument.cursor && { readAt: readAt.toISOString() }),
		...(requestDocument.changedSince && { withdrawnMessageIDs: found.withdrawnIDs }),
	};
}

type MessagesFound = { candidates: MessageSearchCandidateDocument[]; nextCursor?: string; withdrawnIDs: string[] };

async function messagesFound(
	adapter: BuzzAdapter,
	reader: QueryingRelay,
	{ channelId, readAt, requestDocument }: { channelId: string; readAt: Date; requestDocument: MessageSearchRequest },
): Promise<MessagesFound> {
	const { changedSince, messageIDs = [] } = requestDocument;
	const found = await adapter.searchMessages(
		{
			channelId,
			rootEventId: requestDocument.rootMessageID?.trim() || undefined,
			messageIds: messageIDs.length > 0 ? messageIDs : undefined,
			authorPubkeyHex: messageSearchAuthorPubkey(adapter, requestDocument),
			queries: requestDocument.queries ?? [],
			limit: messageSearchLimit(requestDocument.limit),
			page: messageSearchPageNamedBy(requestDocument.cursor) ?? (changedSince && firstPageOfChangesUntil(readAt)),
			changedSinceSeconds: changedSince && secondsOf(changedSince) - publisherClockAllowanceSeconds,
		},
		reader,
	);
	return {
		candidates: await messageSearchCandidateDocuments(adapter, found.candidates, requestDocument.requesterPubkeyHex),
		nextCursor: found.nextPage && encodeMessageSearchCursor(found.nextPage),
		withdrawnIDs: found.withdrawnIDs,
	};
}

type ThreadRootsAsked = {
	relayURL: string;
	requesterSecretHex: string;
	channelId: string;
	requestDocument: MessageSearchRequest;
};

async function threadRootsFound(
	adapter: BuzzAdapter,
	reader: QueryingRelay,
	{ relayURL, requesterSecretHex, channelId, requestDocument }: ThreadRootsAsked,
): Promise<MessagesFound> {
	const limit = messageSearchLimit(requestDocument.limit);
	const cursor = channelWindowNamedBy(requestDocument.cursor);
	const window = await readChannelWindowAsUser(relayURL, requesterSecretHex, channelId, limit, cursor);
	if (!window.isServed) throw new MessageReadRefused("the person who asked may not read this conversation");
	const nextCursor = window.nextCursor && encodeChannelWindowCursor(window.nextCursor);
	if (window.roots.length === 0) return { candidates: [], nextCursor, withdrawnIDs: [] };
	const found = await adapter.searchMessages(
		{
			channelId,
			messageIds: window.roots.map((root) => root.id),
			authorPubkeyHex: messageSearchAuthorPubkey(adapter, requestDocument),
			queries: [],
			limit,
		},
		reader,
	);
	const documents = await messageSearchCandidateDocuments(adapter, found.candidates, requestDocument.requesterPubkeyHex);
	return {
		candidates: documents.map((document) => ({
			...document,
			replyCount: window.replyCountByRoot.get(document.messageID) ?? 0,
			lastReplyAt: window.lastReplyAtByRoot.get(document.messageID),
		})),
		nextCursor,
		withdrawnIDs: [],
	};
}

function channelWindowNamedBy(cursor: string | undefined): ChannelWindowCursor | undefined {
	if (!cursor?.trim()) return undefined;
	const window = decodeChannelWindowCursor(cursor.trim());
	if (!window) throw new MalformedRequest("cursor is not one a message.search answered with");
	return window;
}

function firstPageOfChangesUntil(readAt: Date): MessageSearchPage {
	return { ...firstMessageSearchPage, until: secondsOf(readAt) };
}

function secondsOf(time: Date): number {
	return Math.floor(time.getTime() / 1000);
}

function messageSearchPageNamedBy(cursor: string | undefined): MessageSearchPage | undefined {
	if (!cursor?.trim()) return undefined;
	const page = decodeMessageSearchCursor(cursor.trim());
	if (!page) throw new MalformedRequest("cursor is not one a message.search answered with");
	return page;
}

export function readerOfASearch(
	agentRelay: QueryingRelay,
	requesterRelay: QueryingRelay,
	isAnsweredToTheRequesterAlone: boolean,
): QueryingRelay {
	const asTheRequester = namingWhoIsRefused(requesterRelay, "the person who asked");
	if (isAnsweredToTheRequesterAlone) return asTheRequester;
	return seenByBoth(namingWhoIsRefused(agentRelay, "the agent"), asTheRequester);
}

function namingWhoIsRefused(reader: QueryingRelay, party: string): QueryingRelay {
	return {
		query: (filter) =>
			reader.query(filter).catch((failure: unknown) => {
				if (!isRefusedByTheRelay(failure)) throw failure;
				throw new MessageReadRefused(`${party} may not read this conversation (${failure.reason})`);
			}),
	};
}

// NIP-01: "restricted:" is the machine-readable prefix of a CLOSED for a subscription the relay does not permit.
function isRefusedByTheRelay(failure: unknown): failure is RelayQueryIncomplete {
	return failure instanceof RelayQueryIncomplete && failure.reason.startsWith("restricted:");
}

// These flags are a hint the caller can plan with, not a permission: the relay
// decides every change when it is asked for. An edit belongs to whoever wrote
// the message, and a deletion also to whoever administers the channel.
async function messageSearchCandidateDocuments(
	adapter: BuzzAdapter,
	candidates: BuzzMessageSearchCandidate[],
	requesterPubkeyHex: string | undefined,
): Promise<MessageSearchCandidateDocument[]> {
	const actorPubkeyHex = (requesterPubkeyHex ?? "").trim();
	const documents: MessageSearchCandidateDocument[] = [];
	for (const candidate of candidates) {
		const editable = candidate.authoredByAssistant || (actorPubkeyHex !== "" && candidate.authorPubkeyHex === actorPubkeyHex);
		const deletable = editable || (await isElevatedIn(adapter, candidate.channelID, actorPubkeyHex));
		const { message, ...found } = candidate;
		documents.push({ ...found, editable, deletable, ...messageDetailsOf(message, adapter.botPubkey) });
	}
	return documents;
}

function messageDetailsOf(message: UserMessage, agentPubkeyHex: string | undefined): MessageDetails {
	const { mentions, reactions, attachments, ask, answeredMessageIDs, isCheckpoint, isFailure, webhook } = personalMessageOf(message, agentPubkeyHex);
	return {
		editedAt: message.editedAt,
		mentions,
		reactions,
		attachments,
		ask: ask && withWhatEachOptionSends(ask),
		answeredMessageIDs,
		isCheckpoint,
		isFailure,
		webhook,
	};
}

function messageSearchLimit(limit: number | undefined): number {
	if (!limit || limit <= 0) return messageSearchDefaultLimit;
	return Math.min(limit, messageSearchMostResults);
}

function messageSearchAuthorPubkey(
	adapter: BuzzAdapter,
	requestDocument: MessageSearchRequest,
): string | undefined {
	switch (requestDocument.authoredBy?.trim() ?? "") {
		case "assistant":
			return adapter.botPubkey;
		case "requester": {
			const pubkey = requestDocument.requesterPubkeyHex?.trim();
			if (!pubkey) {
				throw new MalformedRequest("authoredBy=requester needs requesterPubkeyHex");
			}
			return pubkey;
		}
		default:
			return undefined;
	}
}

async function resolveMessageSearchChannelId(
	adapter: BuzzAdapter,
	requestDocument: MessageSearchRequest,
): Promise<string> {
	if (requestDocument.channelID?.trim()) {
		return requestDocument.channelID.trim();
	}
	const replyTargetID = requestDocument.replyTargetID?.trim();
	if (!replyTargetID) {
		throw new MalformedRequest("message.search requires replyTargetID or channelID");
	}
	return adapter.decodeThreadId(replyTargetID).channelId;
}

async function handleHistoryFetch(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<HistoryFetchResponse> {
	const requestDocument = parseHistoryFetchRequest(requestBody);
	const { threadId, cursor } = requestDocument.historyCursor
		? decodeHistoryCursor(requestDocument.historyCursor)
		: {
				threadId: requestDocument.threadID ?? (await historyThreadIdForChannel(adapter, requestDocument)),
				cursor: undefined,
			};
	const context = await buildVisibleContext(adapter, threadId, { cursor, limit: requestDocument.limit });
	return {
		messages: context.messages,
		hasMoreBefore: context.hasMoreBefore,
		historyCursor: context.historyCursor,
		channelID: context.channelID,
		channelName: context.channelName,
		conversationType: context.conversationType,
	};
}

async function handleAttachmentsImport(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<AttachmentImportResponse> {
	const requestDocument = parseAttachmentImportRequest(requestBody);
	const platformName = adapter.name;
	if (!supportsAttachmentFetching(adapter)) {
		return {
			inputParts: [],
			inputAttachments: requestDocument.inputAttachments.map((attachment) => ({
				...attachment,
				isAvailable: false,
				errorCode: "unsupported_platform",
				message: `platform ${platformName} cannot fetch attachments`,
			})),
		};
	}
	const importedAttachments = await Promise.all(
		requestDocument.inputAttachments.map((attachment) =>
			fetchAttachmentForDirectory(adapter, requestDocument.targetDirectoryPath, attachment),
		),
	);

	return {
		inputAttachments: importedAttachments,
		inputParts: importedAttachments
			.filter((attachment) => attachment.isAvailable && attachment.path)
			.map((attachment) => agentPartForAttachment(adapter.name, attachment, requestDocument.messageID)),
	};
}

function agentPartForAttachment(
	platform: string,
	attachment: InputAttachmentDocument,
	messageID: string,
): AgentPartDocument {
	const isImage = (attachment.contentType ?? "").startsWith("image/");
	const source = { platform: attachment.platform || platform, messageID, fileID: attachment.fileID };
	if (isImage) {
		return {
			type: "image",
			image: { path: attachment.path ?? "", filename: attachment.filename, mimeType: attachment.contentType },
			source,
		};
	}
	return {
		type: "file",
		file: {
			path: attachment.path ?? "",
			filename: attachment.filename,
			contentType: attachment.contentType,
			sizeBytes: attachment.sizeBytes,
		},
		source,
	};
}

type ChannelLookupAdapter = {
	channelIdByName(name: string): Promise<string | undefined>;
};

function supportsChannelLookup(adapter: object): adapter is ChannelLookupAdapter {
	return typeof (adapter as ChannelLookupAdapter).channelIdByName === "function";
}

async function handleMessagePost(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<MessagePostResponse> {
	const requestDocument = parseMessagePostRequest(requestBody);
	const keptAttachments = requestDocument.keptAttachments;
	const fileUploads = await buildFileUploads(requestDocument.attachments ?? []);
	const message: AdapterPostableMessage =
		fileUploads.length > 0 ? { markdown: requestDocument.message, files: fileUploads } : requestDocument.message;
	const tags = [...mentionTags(calledOn(requestDocument.mentions)), ...sendTags(requestDocument.sendID)];
	if (tags.length > 0 && !(adapter instanceof BuzzAdapter)) {
		throw new MalformedRequest(`${adapter.name} cannot mention anyone or tell a repeated send`);
	}
	if (requestDocument.threadID) {
		const posted = await postIntoThread(adapter, requestDocument.threadID, message, tags, keptAttachments);
		return { messageID: posted.id };
	}
	if (keptAttachments.length > 0 && !(adapter instanceof BuzzAdapter)) {
		throw new MalformedRequest(`${adapter.name} cannot link a file its messenger already keeps`);
	}
	const channelID = await resolveMessagePostChannelID(adapter, requestDocument);
	const posted =
		adapter instanceof BuzzAdapter
			? await adapter.postChannelMessage(channelID, message, keptAttachments, tags)
			: await adapter.postChannelMessage(channelID, message);
	return { messageID: posted.id, channelID };
}

async function handleWebhookPost(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<WebhookPostResponse> {
	const { channelID, webhookName, message, sendID } = parseWebhookPostRequest(requestBody);
	if (!(adapter instanceof BuzzAdapter)) {
		throw new MalformedRequest(`platform ${adapter.name} does not serve webhook.post`);
	}
	const standing = await adapter.channelStanding(channelID);
	if (standing !== "open") return { refusal: standing };
	const posted = await adapter.postChannelMessage(channelID, message, [], [webhookTag(webhookName), ...sendTags(sendID)]);
	return { messageID: posted.id };
}

function calledOn(mentions: PersonalMentions | undefined): UserMentions | undefined {
	return mentions && { pubkeyHexes: mentions.externalIDs, isEveryone: mentions.isEveryone };
}

async function resolveMessagePostChannelID(
	adapter: PlatformChatAdapter,
	requestDocument: Pick<MessagePostRequest, "channelID" | "channelName">,
): Promise<string> {
	// A channelID arrives from a model that may have reused whatever id it last
	// saw. When the caller also names the channel, the name is resolved and has
	// to agree; a mismatch fails closed instead of posting into the wrong room.
	if (requestDocument.channelID && requestDocument.channelName && supportsChannelLookup(adapter)) {
		const resolvedID = await adapter.channelIdByName(requestDocument.channelName);
		if (resolvedID && resolvedID !== requestDocument.channelID) {
			throw new MalformedRequest(
				`channelID ${requestDocument.channelID} is not the channel named ${JSON.stringify(requestDocument.channelName)} (${resolvedID}); pass one or the other`,
			);
		}
		return resolvedID ?? requestDocument.channelID;
	}
	if (requestDocument.channelID) {
		return requestDocument.channelID;
	}
	const channelName = requestDocument.channelName ?? "";
	if (!supportsChannelLookup(adapter)) {
		throw new MalformedRequest(`platform ${adapter.name} cannot resolve a channel by name; pass channelID`);
	}
	const channelID = await adapter.channelIdByName(channelName);
	if (!channelID) {
		throw new MalformedRequest(`no channel named ${JSON.stringify(channelName)} exists on ${adapter.name}`);
	}
	return channelID;
}

async function handleIdentityResolve(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	requestBody: unknown,
): Promise<IdentityResolveResponse> {
	const requestDocument = parseIdentityResolveRequest(requestBody);
	if (!adapter.getUser) {
		return {};
	}
	const user = await adapter.getUser(requestDocument.senderID);
	if (!user) {
		return {};
	}
	return { displayName: user.fullName, email: user.email };
}

// The agent's own platform identity lives with the adapter that signs as it,
// so a caller that must name the bot asks here instead of deriving the key.
async function handleIdentitySelf(
	adapter: PlatformChatAdapter,
	_configuration: ChatdConfiguration,
	_requestBody: unknown,
): Promise<IdentitySelfResponse> {
	if (!(adapter instanceof BuzzAdapter)) {
		throw new MalformedRequest(`platform ${adapter.name} does not serve identity.self`);
	}
	return { pubkeyHex: adapter.botPubkey, name: adapter.userName };
}

// Only buzz carries a marked reply tag; the other adapters thread by the target
// they were already given and take nothing here.
function answeringTagsFor(adapter: unknown, answeringMessageID: string | undefined): string[][] {
	const answered = answeringMessageID?.trim();
	if (!answered || !(adapter instanceof BuzzAdapter)) return [];
	return [["e", answered, "", "reply"]];
}
