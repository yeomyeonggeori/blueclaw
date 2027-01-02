import {
	BaseFormatConverter,
	defaultEmojiResolver,
	Message,
	parseMarkdown,
	stringifyMarkdown,
	type Adapter,
	type AdapterPostableMessage,
	type Attachment,
	type Author,
	type ChatInstance,
	type FetchOptions,
	type FetchResult,
	type RawMessage,
	type Root,
	type ThreadInfo,
	type UserInfo,
	type WebhookOptions,
} from "chat";
import {
	canonicalChannelName,
	type ManagedChannel,
	type ManagedChannelSpec,
} from "../../channels.ts";
import { isServedByTheRelay, readAuthorizationHeader } from "./blossom.ts";
import { fetchFromRelay } from "./relay-trust.ts";
import { createBuzzRelayClient, type BuzzRelayClient } from "./relay-client.ts";
import { threadEventsOf } from "./thread-events.ts";
import { profileEventsOrNone } from "./relay-connection.ts";
import {
	BUZZ_ADAPTER_NAME,
	EDIT_MESSAGE_KIND,
	SEND_TAG,
	STREAM_MESSAGE_KIND,
	firstTagValue,
	threadTagsOf,
	type BuzzAdapterConfig,
	type BuzzChannel,
	type BuzzEvent,
	type BuzzThreadId,
} from "./types.ts";
import type { NormalizedMessageEdit, ReactionSummary } from "../../visible-context.ts";
import type { AttachmentAlreadyKept, OutgoingAttachment } from "../../outgoing-attachment.ts";
import {
	TIME_ZONE_TAG,
	TRANSCRIBED_TAG,
	buildMessageBody,
	ensureUserDirectMessageChannel,
	attachmentTagsStandingOn,
	editsTo,
	latestEditsTo,
	participantsOf,
	tagsAnEditCarriesOn,
	shownMessagesOf,
	type UserMessage,
	pubkeyFromSecret,
} from "./user-session.ts";
import { sentOnce } from "./sent-once.ts";
import { mentionTags, type UserMentions } from "./user-mentions.ts";
import { answeredChoiceOf, resolvedTag } from "./ask-tags.ts";
import type { AnsweredChoice } from "../../choice.ts";
import { tagsOf, typingStoppedTag, webhookThatWrote, type HostKeys } from "../../event-tags.ts";
import { catchUpIntervalMilliseconds, messagesSentSince } from "./catch-up.ts";
import { publisherClockAllowanceSeconds } from "./publisher-clock.ts";
import { clockSeconds, deliveredMessagesInMemory, type DeliveredMessages } from "../../delivered-messages.ts";
import { withRelayAs } from "./relay-pool.ts";
import {
	DELETE_MESSAGE_KIND,
	REACTION_KIND,
	isAbout,
	takenBackIDs,
	takenBackReactionIDs,
	type QueryingRelay,
} from "./deletions.ts";

const mostDeletionsReadPerMessage = 4;
import {
	firstMessageSearchPage,
	type MessageSearchPage,
	messageSearchPageAfter,
	messageSearchScanLimit,
	rankBySearchScore,
	type ScoredCandidate,
} from "../../message-search.ts";
import { scanMessages } from "./message-scan.ts";
import { originOfTags } from "../../mirror/origin.ts";
import { reactionContentOf } from "../../mirror/reaction-emoji.ts";

const TYPING_INDICATOR_KIND = 20002;

export type BuzzMessageSearchRequest = {
	channelId: string;
	rootEventId?: string;
	messageIds?: string[];
	authorPubkeyHex?: string;
	queries: string[];
	limit: number;
	page?: MessageSearchPage;
	changedSinceSeconds?: number;
};

export type BuzzMessageSearchResult = {
	candidates: BuzzMessageSearchCandidate[];
	nextPage?: MessageSearchPage;
	withdrawnIDs: string[];
};

export type BuzzMessageSearchCandidate = {
	messageID: string;
	channelID: string;
	rootMessageID?: string;
	authorPubkeyHex: string;
	authoredByAssistant: boolean;
	createdAt: number;
	text: string;
	score: number;
	message: UserMessage;
};

export type BuzzMessageEdit = {
	signerSecretHex?: string;
	keptAttachments?: AttachmentAlreadyKept[];
	mentions?: UserMentions;
	target?: { event: BuzzEvent; relay: QueryingRelay };
};

function isAskedFor(event: BuzzEvent, request: BuzzMessageSearchRequest): boolean {
	if (request.channelId && firstTagValue(event, "h") !== request.channelId) return false;
	if (request.authorPubkeyHex && event.pubkey !== request.authorPubkeyHex) return false;
	if (!request.rootEventId) return true;
	return event.id === request.rootEventId || threadTagsOf(event).rootEventId === request.rootEventId;
}

function encodeCreatedAtCursor(createdAt: number): string {
	return String(createdAt);
}

function decodeCreatedAtCursor(cursor?: string): number | undefined {
	if (!cursor) return undefined;
	const parsed = Number.parseInt(cursor, 10);
	return Number.isFinite(parsed) ? parsed : undefined;
}

const PROFILE_KIND = 0;
const GROUP_METADATA_KIND = 39000;
const GROUP_ADMINS_KIND = 39001;
const GROUP_MEMBERS_KIND = 39002;
const elevatedChannelRoles = new Set(["owner", "admin"]);
const CREATE_CHANNEL_KIND = 9007;
const SET_TOPIC_KIND = 9002;
const MEMBER_ADDED_NOTIFICATION_KIND = 44100;
const MEMBER_REMOVED_NOTIFICATION_KIND = 44101;


function attachmentsFromEvent(event: BuzzEvent): Attachment[] {
	const filenamesByURL = filenamesFromBody(event.content);
	const attachments: Attachment[] = [];
	for (const tag of event.tags) {
		if (tag[0] !== "imeta") continue;
		const fields = imetaFieldsOf(tag);
		if (!fields.url) continue;
		const isImage = fields.mimeType?.startsWith("image/") ?? false;
		attachments.push({
			type: isImage ? "image" : "file",
			url: fields.url,
			mimeType: fields.mimeType,
			size: fields.size,
			name: filenamesByURL.get(fields.url) ?? basenameOf(fields.url),
		});
	}
	return attachments;
}

function imetaFieldsOf(tag: string[]): { url?: string; mimeType?: string; size?: number } {
	const fields: { url?: string; mimeType?: string; size?: number } = {};
	for (const entry of tag.slice(1)) {
		const separatorIndex = entry.indexOf(" ");
		if (separatorIndex < 0) continue;
		const key = entry.slice(0, separatorIndex);
		const value = entry.slice(separatorIndex + 1);
		if (key === "url") fields.url = value;
		else if (key === "m") fields.mimeType = value;
		else if (key === "size") fields.size = Number(value) || undefined;
	}
	return fields;
}

function filenamesFromBody(body: string): Map<string, string> {
	const filenames = new Map<string, string>();
	const pattern = /!?\[([^\]]*)\]\((\S+?)\)/g;
	for (const match of body.matchAll(pattern)) {
		const [, label, url] = match;
		if (url && label) filenames.set(url, label);
	}
	return filenames;
}

function basenameOf(url: string): string {
	const withoutQuery = url.split("?")[0] ?? url;
	const segments = withoutQuery.split("/");
	return segments[segments.length - 1] || "attachment";
}

function reactionDisplayOf(event: BuzzEvent): { emoji: string; imageURL?: string } {
	const content = event.content.trim();
	const shortcode =
		content.startsWith(":") && content.endsWith(":") ? content.slice(1, -1) : content;
	const emojiTag = event.tags.find((tag) => tag[0] === "emoji" && tag[1] === shortcode);
	if (emojiTag?.[2]) return { emoji: content, imageURL: emojiTag[2] };
	// A bare emoji name (e.g. white_check_mark, mirrored from Mattermost) resolves
	// to its unicode; content that is already unicode is not a shortcode name and
	// passes through untouched.
	if (/^[a-z0-9_+-]+$/i.test(shortcode)) return { emoji: reactionContentOf(shortcode) };
	return { emoji: content };
}

function pubkeyTagValuesOf(raw: unknown): string[] {
	if (typeof raw !== "object" || raw === null || !("tags" in raw)) return [];
	const { tags } = raw;
	if (!Array.isArray(tags)) return [];
	const pubkeys: string[] = [];
	for (const tag of tags) {
		if (Array.isArray(tag) && tag[0] === "p" && typeof tag[1] === "string") {
			pubkeys.push(tag[1]);
		}
	}
	return pubkeys;
}

class BuzzFormatConverter extends BaseFormatConverter {
	toAst(platformText: string): Root {
		return parseMarkdown(platformText);
	}

	fromAst(ast: Root): string {
		return stringifyMarkdown(ast);
	}
}

function newestOf(events: BuzzEvent[]): BuzzEvent | undefined {
	return events.reduce<BuzzEvent | undefined>(
		(newest, event) => (!newest || event.created_at > newest.created_at ? event : newest),
		undefined,
	);
}

function elevatedPubkeysOf(adminList: BuzzEvent | undefined): Set<string> {
	const elevated = new Set<string>();
	for (const tag of adminList?.tags ?? []) {
		const pubkey = tag[1];
		if (tag[0] !== "p" || !pubkey) continue;
		if (namesAnElevatedRole(tag.slice(2))) elevated.add(pubkey);
	}
	return elevated;
}

// A kind 39001 entry carries the role words the relay gave that administrator,
// and an entry that names none is the bare listing of one.
function namesAnElevatedRole(roles: string[]): boolean {
	if (roles.length === 0) return true;
	return roles.some((role) => elevatedChannelRoles.has(role.trim().toLowerCase()));
}

function latestEditContentByTarget(editEvents: BuzzEvent[]): Map<string, string> {
	const latest = new Map<string, BuzzEvent>();
	for (const event of editEvents) {
		const messageId = firstTagValue(event, "e");
		if (!messageId) continue;
		const known = latest.get(messageId);
		if (!known || known.created_at < event.created_at) latest.set(messageId, event);
	}
	return new Map([...latest].map(([messageId, event]) => [messageId, event.content]));
}

// A relay subscription hands each event to a callback that cannot await it, so a
// failure here has nowhere to go but the process. One message the agent could
// not take is not a reason to stop taking the rest.
function linkedEmailIn(links: Record<string, unknown>, pubkey: string): string | undefined {
	const email = links[pubkey.toLowerCase()];
	return typeof email === "string" && email.trim() !== "" ? email.trim().toLowerCase() : undefined;
}

function latestEventOf(events: BuzzEvent[]): BuzzEvent | undefined {
	return events.reduce<BuzzEvent | undefined>((latest, event) => (!latest || event.created_at > latest.created_at ? event : latest), undefined);
}

function reportBuzzFailure(doing: string, reason: unknown): void {
	console.error(`[buzz] ${doing} failed:`, reason instanceof Error ? reason.message : reason);
}

export class BuzzAdapter implements Adapter<BuzzThreadId, BuzzEvent> {
	readonly name = BUZZ_ADAPTER_NAME;
	readonly userName: string;
	private readonly config: BuzzAdapterConfig;
	private readonly relay: BuzzRelayClient;
	private readonly converter = new BuzzFormatConverter();
	private chat: ChatInstance | null = null;
	private messageEditHandler: ((edit: NormalizedMessageEdit) => Promise<void>) | undefined;
	private channelsById = new Map<string, BuzzChannel>();
	private subscribedChannelIds = new Set<string>();
	private elevatedPubkeysByChannel = new Map<string, Set<string>>();
	private profileByPubkey = new Map<string, { name?: string; nip05?: string; picture?: string }>();
	private readonly deliveredMessages: DeliveredMessages;
	private readonly messagesInFlight = new Set<string>();
	private isTakingABaseline: boolean;
	private listeningSinceSeconds = 0;
	readonly webhookPubkey: string | undefined;
	private catchUpTimer: ReturnType<typeof setInterval> | undefined;

	constructor(config: BuzzAdapterConfig) {
		this.config = config;
		this.userName = config.botDisplayName;
		this.webhookPubkey = config.webhookPrivateKeyHex && pubkeyFromSecret(config.webhookPrivateKeyHex);
		this.deliveredMessages = config.deliveredMessages ?? deliveredMessagesInMemory();
		this.isTakingABaseline = this.deliveredMessages.startedEmpty;
		this.relay = createBuzzRelayClient(config.relayURL, config.privateKeyHex, config.authTagJSON);
	}

	renderFormatted(content: Root): string {
		return this.converter.fromAst(content);
	}

	get botPubkey(): string {
		return this.relay.pubkeyHex;
	}

	get hostKeys(): HostKeys {
		return { agentPubkeyHex: this.botPubkey, webhookPubkeyHex: this.webhookPubkey };
	}

	private startsNoRun(pubkeyHex: string): boolean {
		return pubkeyHex === this.relay.pubkeyHex || pubkeyHex === this.webhookPubkey;
	}

	channelIdFromThreadId(threadId: string): string {
		return this.decodeThreadId(threadId).channelId;
	}

	async channelIdByName(name: string): Promise<string | undefined> {
		return this.findChannelIdByName(canonicalChannelName(name));
	}

	get signingSecretHex(): string {
		return this.config.privateKeyHex;
	}

	async fetchAttachment(attachment: { url?: string }): Promise<Response> {
		const address = attachment.url ?? "";
		if (!isServedByTheRelay(address, this.config.relayURL)) {
			return new Response("attachment url is not served by this relay", { status: 400 });
		}
		return fetchFromRelay(address, {
			headers: { Authorization: readAuthorizationHeader(this.config.privateKeyHex, address) },
		});
	}

	// Somebody who writes under a root is answering that root, so what they wrote
	// is read against it and not against whatever else the channel holds. A
	// message that is its own root has no thread yet, and reads the channel.
	// A direct conversation threads the same way a channel does.
	historyScopeThreadId(threadId: string, messageId: string): string {
		const decoded = this.decodeThreadId(threadId);
		if (!decoded.rootEventId || decoded.rootEventId === messageId) {
			return this.encodeThreadId({ channelId: decoded.channelId });
		}
		return threadId;
	}

	threadRootIdOf(raw: unknown): string | undefined {
		if (typeof raw !== "object" || raw === null || !("tags" in raw)) return undefined;
		return threadTagsOf(raw as BuzzEvent).rootEventId;
	}

	addressingOf(raw: unknown): { botMentioned: boolean; otherPersonMentioned: boolean } {
		const mentionedPubkeys = pubkeyTagValuesOf(raw);
		return {
			botMentioned: mentionedPubkeys.includes(this.relay.pubkeyHex),
			otherPersonMentioned: mentionedPubkeys.some((pubkey) => pubkey !== this.relay.pubkeyHex),
		};
	}

	timeZoneOf(raw: unknown): string | undefined {
		if (typeof raw !== "object" || raw === null || !("tags" in raw)) return undefined;
		return firstTagValue(raw as BuzzEvent, TIME_ZONE_TAG);
	}

	isTranscribed(raw: unknown): boolean {
		return tagsOf(raw).some(([name]) => name === TRANSCRIBED_TAG);
	}

	answeredChoiceOf(raw: unknown): AnsweredChoice | undefined {
		return answeredChoiceOf(tagsOf(raw));
	}

	encodeThreadId(data: BuzzThreadId): string {
		if (!data.rootEventId) return `${BUZZ_ADAPTER_NAME}:${data.channelId}`;
		return `${BUZZ_ADAPTER_NAME}:${data.channelId}:${data.rootEventId}`;
	}

	decodeThreadId(threadId: string): BuzzThreadId {
		const parts = threadId.split(":");
		const channelId = parts[1];
		if (parts[0] !== BUZZ_ADAPTER_NAME || !channelId) {
			throw new Error(`invalid buzz thread id: ${threadId}`);
		}
		return { channelId, rootEventId: parts[2] || undefined };
	}

	async initialize(chat: ChatInstance): Promise<void> {
		this.chat = chat;
		await this.relay.connect();
		await this.refreshChannels();
		this.listeningSinceSeconds = this.deliveredMessages.currentSeconds(clockSeconds());
		this.subscribeToChannels();
		this.subscribeToMembershipChanges();
		this.keepCatchingUp();
	}

	private keepCatchingUp(): void {
		const catchUp = () =>
			void this.catchUpOnMissedMessages().catch((reason) => reportBuzzFailure("catching up on missed messages", reason));
		catchUp();
		this.catchUpTimer = setInterval(catchUp, catchUpIntervalMilliseconds);
	}

	async catchUpOnMissedMessages(): Promise<void> {
		const sent = await messagesSentSince(
			this.relay,
			[...this.channelsById.keys()],
			this.deliveredMessages.oldestRememberedSeconds(clockSeconds()),
		);
		const missed = sent.filter((event) => !this.startsNoRun(event.pubkey) && !this.isHandledOrHandling(event));
		if (this.isTakingABaseline) {
			this.takeABaseline(missed);
			return;
		}
		let handedOver = 0;
		for (const event of missed) {
			await this.dispatchIncomingEvent(event)
				.then(() => handedOver++)
				.catch((reason) => reportBuzzFailure(`catching up on message ${event.id}`, reason));
		}
		if (handedOver > 0) console.log(`[buzz] caught up on ${handedOver} message(s) that had not been handed over`);
	}

	private isHandledOrHandling(event: BuzzEvent): boolean {
		return this.deliveredMessages.has(event.id) || this.messagesInFlight.has(event.id);
	}

	private takeABaseline(sentBeforeNow: BuzzEvent[]): void {
		const alreadyThere = sentBeforeNow.filter((event) => event.created_at < this.listeningSinceSeconds - publisherClockAllowanceSeconds);
		for (const event of alreadyThere) this.deliveredMessages.record(event.id, event.created_at);
		this.isTakingABaseline = false;
		console.log(
			`[buzz] no record of handed-over messages yet; counted ${alreadyThere.length} existing message(s) as handed over, so only later misses are caught up`,
		);
	}

	async ensureChannel(spec: ManagedChannelSpec): Promise<ManagedChannel> {
		const name = canonicalChannelName(spec.name);
		const existingChannelId = await this.findChannelIdByName(name);
		if (existingChannelId) {
			return this.managedChannel(existingChannelId, false);
		}
		const channelId = crypto.randomUUID();
		const tags: string[][] = [
			["h", channelId],
			["name", name],
			["visibility", "open"],
			["channel_type", "stream"],
		];
		if (spec.description) tags.push(["about", spec.description]);
		await this.relay.publish(CREATE_CHANNEL_KIND, "", tags);
		if (spec.topic) {
			await this.relay.publish(SET_TOPIC_KIND, "", [
				["h", channelId],
				["topic", spec.topic],
			]);
		}
		this.channelsById.set(channelId, { channelId, name, isDM: false });
		this.subscribeToChannels();
		return this.managedChannel(channelId, true);
	}

	async openDM(externalUserID: string): Promise<string> {
		const channel = await ensureUserDirectMessageChannel(
			this.config.relayURL,
			this.config.privateKeyHex,
			externalUserID,
		);
		this.channelsById.set(channel.channelID, { channelId: channel.channelID, name: "", isDM: true });
		this.subscribeToChannels();
		return this.encodeThreadId({ channelId: channel.channelID });
	}

	private managedChannel(channelId: string, created: boolean): ManagedChannel {
		return { channelID: channelId, replyTargetID: this.encodeThreadId({ channelId }), created };
	}

	async listChannels(): Promise<Array<{ channelID: string; name: string }>> {
		const metadataEvents = await this.relay.query({ kinds: [GROUP_METADATA_KIND], limit: 500 });
		const latestByChannel = new Map<string, BuzzEvent>();
		for (const event of metadataEvents) {
			const channelId = firstTagValue(event, "d");
			if (!channelId) continue;
			const known = latestByChannel.get(channelId);
			if (!known || event.created_at > known.created_at) latestByChannel.set(channelId, event);
		}
		const channels: Array<{ channelID: string; name: string }> = [];
		for (const [channelId, event] of latestByChannel) {
			if (firstTagValue(event, "archived") === "true") continue;
			channels.push({ channelID: channelId, name: canonicalChannelName(firstTagValue(event, "name") ?? "") });
		}
		return channels;
	}

	private async findChannelIdByName(name: string): Promise<string | undefined> {
		const channels = await this.listChannels();
		return channels.find((channel) => channel.name === name)?.channelID;
	}

	private subscribeToMembershipChanges(): void {
		this.relay.subscribe(
			[
				{
					kinds: [MEMBER_ADDED_NOTIFICATION_KIND, MEMBER_REMOVED_NOTIFICATION_KIND],
					"#p": [this.relay.pubkeyHex],
					since: this.deliveredMessages.currentSeconds(clockSeconds()),
				},
			],
			() => {
				void this.refreshChannels()
					.then(() => this.subscribeToChannels())
					.catch((reason) => reportBuzzFailure("refreshing channels", reason));
			},
		);
	}

	async disconnect(): Promise<void> {
		clearInterval(this.catchUpTimer);
		this.relay.disconnect();
	}

	async handleWebhook(_request: Request, _options?: WebhookOptions): Promise<Response> {
		return new Response("OK", { status: 200 });
	}

	private async refreshChannels(): Promise<void> {
		this.elevatedPubkeysByChannel.clear();
		const memberships = await this.relay.query({
			kinds: [GROUP_MEMBERS_KIND],
			"#p": [this.relay.pubkeyHex],
		});
		const channelIds = [
			...new Set(memberships.map((event) => firstTagValue(event, "d")).filter((id): id is string => Boolean(id))),
		];
		if (channelIds.length === 0) return;
		const metadataEvents = await this.relay.query({ kinds: [GROUP_METADATA_KIND], "#d": channelIds });
		const latestMetadata = new Map<string, BuzzEvent>();
		for (const event of metadataEvents) {
			const channelId = firstTagValue(event, "d");
			if (!channelId) continue;
			const known = latestMetadata.get(channelId);
			if (!known || event.created_at > known.created_at) latestMetadata.set(channelId, event);
		}
		for (const channelId of channelIds) {
			const metadata = latestMetadata.get(channelId);
			this.channelsById.set(channelId, {
				channelId,
				name: metadata ? (firstTagValue(metadata, "name") ?? "") : "",
				isDM: metadata ? firstTagValue(metadata, "t") === "dm" : false,
			});
		}
	}

	private subscribeToChannels(): void {
		for (const channelId of this.channelsById.keys()) {
			if (this.subscribedChannelIds.has(channelId)) continue;
			this.subscribedChannelIds.add(channelId);
			this.relay.subscribe(
				[
					{
						kinds: [STREAM_MESSAGE_KIND, EDIT_MESSAGE_KIND],
						"#h": [channelId],
						since: this.deliveredMessages.currentSeconds(clockSeconds()) - publisherClockAllowanceSeconds,
					},
				],
				(event) => {
					void this.dispatchIncomingEvent(event).catch((reason) =>
						reportBuzzFailure(`handling message ${event.id}`, reason),
					);
				},
			);
			if (this.config.mirror) {
				this.relay.subscribe(
					[
						{
							kinds: [REACTION_KIND, EDIT_MESSAGE_KIND, DELETE_MESSAGE_KIND],
							"#h": [channelId],
							since: this.deliveredMessages.currentSeconds(clockSeconds()),
						},
					],
					(event) => this.emitMirrorControlEvent(event, channelId),
				);
			}
		}
	}

	private emitMirrorControlEvent(event: BuzzEvent, channelId: string): void {
		const mirror = this.config.mirror;
		if (!mirror || event.pubkey === this.relay.pubkeyHex) return;
		const targetEventId = firstTagValue(event, "e");
		if (!targetEventId) return;
		const origin = originOfTags(event.tags);
		void this.linkedAccountEmail(event.pubkey)
			.then((senderEmail) => {
				if (event.kind === EDIT_MESSAGE_KIND) {
					mirror.edit({ targetEventId, buzzChannelId: channelId, text: event.content, senderEmail, origin });
				} else if (event.kind === DELETE_MESSAGE_KIND && !isAbout(event, REACTION_KIND)) {
					mirror.remove({ targetEventId, buzzChannelId: channelId, senderEmail, origin });
				} else if (event.kind === REACTION_KIND) {
					mirror.react({ targetEventId, buzzChannelId: channelId, emoji: event.content, senderEmail, origin });
				}
			})
			.catch(() => void 0);
	}

	private async dispatchIncomingEvent(event: BuzzEvent): Promise<void> {
		if (!this.chat || this.startsNoRun(event.pubkey)) return;
		if (this.isHandledOrHandling(event)) return;
		if (event.created_at < this.deliveredMessages.oldestRememberedSeconds(clockSeconds())) return;
		this.messagesInFlight.add(event.id);
		try {
			await this.handOver(event);
			this.deliveredMessages.record(event.id, event.created_at);
		} finally {
			this.messagesInFlight.delete(event.id);
		}
	}

	private async handOver(event: BuzzEvent): Promise<void> {
		if (!this.chat) return;
		const channelId = firstTagValue(event, "h");
		if (!channelId) return;
		if (!this.channelsById.has(channelId)) {
			await this.refreshChannels();
			this.subscribeToChannels();
		}
		if (event.kind === EDIT_MESSAGE_KIND) {
			await this.dispatchIncomingEdit(event, channelId);
			return;
		}
		this.emitMirrorInbound(event, channelId);
		const threadId = this.threadIdForEvent(event);
		await this.chat.processMessage(this, threadId, async () => await this.messageFromEvent(event));
	}

	onMessageEdit(handler: (edit: NormalizedMessageEdit) => Promise<void>): void {
		this.messageEditHandler = handler;
	}

	private async dispatchIncomingEdit(event: BuzzEvent, channelId: string): Promise<void> {
		const targetEventId = firstTagValue(event, "e");
		if (!targetEventId || !this.messageEditHandler) return;
		const [originalEvent] = await this.relay.query({
			ids: [targetEventId],
			kinds: [STREAM_MESSAGE_KIND],
			"#h": [channelId],
		});
		if (!originalEvent || originalEvent.pubkey !== event.pubkey || firstTagValue(originalEvent, "h") !== channelId) return;
		const profile = await this.fetchProfile(originalEvent.pubkey);
		const message = this.buildMessage(originalEvent, profile, { text: event.content, editedAt: event.created_at });
		await this.messageEditHandler({ eventID: event.id, threadID: message.threadId, message });
	}

	private emitMirrorInbound(event: BuzzEvent, channelId: string): void {
		const mirror = this.config.mirror;
		if (!mirror) return;
		const { rootEventId } = threadTagsOf(event);
		void Promise.all([this.fetchProfile(event.pubkey), this.linkedAccountEmail(event.pubkey)])
			.then(([profile, email]) => {
				mirror.message({
					buzzEventId: event.id,
					buzzChannelId: channelId,
					text: event.content,
					senderPubkey: event.pubkey,
					senderName: profile.name ?? `npub…${event.pubkey.slice(-6)}`,
					senderEmail: email,
					origin: originOfTags(event.tags),
					replyToBuzzEventId: rootEventId && rootEventId !== event.id ? rootEventId : undefined,
				});
			})
			.catch(() => void 0);
	}

	private threadIdForEvent(event: BuzzEvent): string {
		const channelId = firstTagValue(event, "h") ?? "";
		const { rootEventId } = threadTagsOf(event);
		return this.encodeThreadId({ channelId, rootEventId: rootEventId ?? event.id });
	}

	parseMessage(raw: BuzzEvent): Message<BuzzEvent> {
		const cachedProfile = this.profileByPubkey.get(raw.pubkey);
		return this.buildMessage(raw, cachedProfile);
	}

	private async messageFromEvent(event: BuzzEvent): Promise<Message<BuzzEvent>> {
		return this.buildMessage(event, await this.fetchProfile(event.pubkey));
	}

	private buildMessage(
		event: BuzzEvent,
		profile: { name?: string; nip05?: string } | undefined,
		edit?: string | { text: string; editedAt: number },
	): Message<BuzzEvent> {
		const text = typeof edit === "string" ? edit : (edit?.text ?? event.content);
		return new Message({
			id: event.id,
			threadId: this.threadIdForEvent(event),
			text,
			formatted: this.converter.toAst(text),
			raw: event,
			author: this.authorOf(event, profile),
			isMention: this.addressingOf(event).botMentioned,
			metadata: {
				dateSent: new Date(event.created_at * 1000),
				edited: edit !== undefined,
				editedAt: typeof edit === "object" ? new Date(edit.editedAt * 1000) : undefined,
			},
			attachments: attachmentsFromEvent(event),
		});
	}

	private authorOf(event: BuzzEvent, profile?: { name?: string; nip05?: string }): Author {
		const webhookName = webhookThatWrote(event, this.hostKeys);
		if (!webhookName) return this.authorForPubkey(event.pubkey, profile);
		return {
			userId: event.pubkey,
			userName: webhookName,
			fullName: `${webhookName} (webhook: text from an outside service, not from anyone here)`,
			isBot: true,
			isMe: false,
		};
	}

	private authorForPubkey(pubkey: string, profile?: { name?: string; nip05?: string }): Author {
		const displayName = profile?.name?.trim() || `npub…${pubkey.slice(-6)}`;
		return {
			userId: pubkey,
			userName: displayName,
			fullName: displayName,
			isBot: pubkey === this.relay.pubkeyHex,
			isMe: pubkey === this.relay.pubkeyHex,
		};
	}

	senderAvatarUrlOf(senderId: string): string | undefined {
		return this.profileByPubkey.get(senderId)?.picture;
	}

	forgetProfile(pubkey: string): void {
		this.profileByPubkey.delete(pubkey);
	}

	private async fetchProfile(pubkey: string): Promise<{ name?: string; nip05?: string; picture?: string }> {
		const cached = this.profileByPubkey.get(pubkey);
		if (cached) return cached;
		const events = await profileEventsOrNone(this.relay, { kinds: [PROFILE_KIND], authors: [pubkey], limit: 1 });
		if (events === null) return {};
		let profile: { name?: string; nip05?: string; picture?: string } = {};
		const content = events.at(-1)?.content;
		if (content) {
			try {
				const parsed = JSON.parse(content) as Record<string, unknown>;
				profile = {
					name: typeof parsed.display_name === "string" && parsed.display_name.trim() !== ""
						? parsed.display_name
						: typeof parsed.name === "string"
							? parsed.name
							: undefined,
					nip05: typeof parsed.nip05 === "string" ? parsed.nip05 : undefined,
					picture: typeof parsed.picture === "string" ? parsed.picture : undefined,
				};
			} catch {
				profile = {};
			}
		}
		this.profileByPubkey.set(pubkey, profile);
		return profile;
	}

	async postMessage(
		threadId: string,
		message: AdapterPostableMessage,
		extraTags: string[][] = [],
		keptAttachments: AttachmentAlreadyKept[] = [],
	): Promise<RawMessage<BuzzEvent>> {
		const decoded = this.decodeThreadId(threadId);
		const { body, mediaTags } = await this.renderPostableWithFiles(message, this.config.privateKeyHex, keptAttachments);
		const publish = async () => {
			const tags = [["h", decoded.channelId], ...mediaTags, ...(await this.threadTags(decoded, extraTags))];
			return this.relay.publish(STREAM_MESSAGE_KIND, body, tags);
		};
		const sendID = extraTags.find((tag) => tag[0] === SEND_TAG)?.[1];
		const event = await sentOnce(this.relay, { authorPubkeyHex: this.botPubkey, channelID: decoded.channelId, sendID }, publish);
		return { id: event.id, threadId, raw: event };
	}

	// The base renderer keeps a postable's text and quietly drops its files, so
	// an attachment used to vanish behind a green "sent". Files travel the same
	// way a person's do: uploaded to the relay's media store, linked from the
	// body, named in imeta tags. A refused upload throws instead of shrinking
	// the message.
	private async renderPostableWithFiles(
		message: AdapterPostableMessage,
		signerSecretHex: string = this.config.privateKeyHex,
		keptAttachments: AttachmentAlreadyKept[] = [],
	): Promise<{ body: string; mediaTags: string[][] }> {
		const files = typeof message === "object" && "files" in message ? (message.files ?? []) : [];
		const text = this.converter.renderPostable(message);
		if (files.length === 0 && keptAttachments.length === 0) return { body: text, mediaTags: [] };
		const attachments: OutgoingAttachment[] = [...keptAttachments];
		for (const file of files) {
			attachments.push({
				filename: file.filename,
				contentType: file.mimeType ?? "application/octet-stream",
				contentBase64: (file.data instanceof Buffer
					? file.data
					: Buffer.from(new Uint8Array(file.data instanceof Blob ? await file.data.arrayBuffer() : file.data))
				).toString("base64"),
			});
		}
		return await buildMessageBody({
			relayURL: this.config.relayURL,
			userSecretHex: signerSecretHex,
			message: text,
			attachments,
		});
	}

	// The answer lives in the answered message's thread, and no deeper. A
	// question asked at the top level opens its own thread, so exchanges do not
	// mix on the timeline; a message inside a thread is answered inside that
	// thread, flat at its root — never back on the timeline, never as a thread
	// of its own.
	private async threadTags(
		decoded: BuzzThreadId,
		extraTags: string[][],
	): Promise<string[][]> {
		const plainTags = extraTags.filter((tag) => tag[0] !== "e");
		const answeredId = extraTags.find((tag) => tag[0] === "e")?.[1];
		const rootId = await this.threadRootFor(decoded, answeredId);
		if (!rootId) return plainTags;
		return [...plainTags, ["e", rootId, "", "root"], ["e", rootId, "", "reply"]];
	}

	private async threadRootFor(decoded: BuzzThreadId, answeredId: string | undefined): Promise<string | undefined> {
		if (!answeredId) return decoded.rootEventId;
		const [answered] = await this.relay.query({ ids: [answeredId], limit: 1 });
		return (answered ? threadTagsOf(answered).rootEventId : undefined) ?? answeredId;
	}

	async postChannelMessage(
		channelId: string,
		message: AdapterPostableMessage,
		keptAttachments: AttachmentAlreadyKept[] = [],
		extraTags: string[][] = [],
	): Promise<RawMessage<BuzzEvent>> {
		return this.postMessage(this.encodeThreadId({ channelId }), message, extraTags, keptAttachments);
	}

	async editMessage(
		threadId: string,
		messageId: string,
		message: AdapterPostableMessage,
		{ signerSecretHex, keptAttachments, mentions, target }: BuzzMessageEdit = {},
	): Promise<RawMessage<BuzzEvent>> {
		const { body, mediaTags } = await this.renderPostableWithFiles(message, signerSecretHex, keptAttachments);
		const edited = target ?? { event: await this.readMessageEvent(messageId), relay: this.relay };
		const carriedOn = edited.event ? await tagsAnEditCarriesOn(edited.relay, edited.event) : undefined;
		const event = await this.publishAs(signerSecretHex, EDIT_MESSAGE_KIND, body, [
			["h", this.channelOwning(edited.event, threadId)],
			["e", messageId],
			...(carriedOn?.attachmentTags ?? []),
			...mediaTags,
			...(mentions ? mentionTags(mentions) : (carriedOn?.mentionTags ?? [])),
		]);
		return { id: messageId, threadId, raw: event };
	}

	async recordInteractionResolution(
		threadId: string,
		questionId: string,
		interactionID: string,
		choiceKey: string | undefined,
	): Promise<void> {
		const [question, latestEdits] = await Promise.all([
			this.readMessageEvent(questionId),
			latestEditsTo(this.relay, [questionId]),
		]);
		if (!question) throw new Error(`the relay has no question message ${questionId} to record a resolution on`);
		await this.relay.publish(EDIT_MESSAGE_KIND, latestEdits.get(questionId)?.content ?? question.content, [
			["h", firstTagValue(question, "h") ?? this.decodeThreadId(threadId).channelId],
			["e", questionId],
			...(await attachmentTagsStandingOn(this.relay, question)),
			resolvedTag(interactionID, choiceKey),
		]);
	}

	async deleteMessage(threadId: string, messageId: string, signerSecretHex?: string): Promise<void> {
		await this.publishAs(signerSecretHex, DELETE_MESSAGE_KIND, "", [
			["h", await this.channelOwningMessage(threadId, messageId)],
			["e", messageId],
		]);
	}

	// The relay accepts a change to a message only from the key that wrote it, so
	// a change asked for by a person is signed with that person's key and the
	// relay stays the only judge of whether it may happen.
	private async publishAs(
		signerSecretHex: string | undefined,
		kind: number,
		content: string,
		tags: string[][],
	): Promise<BuzzEvent> {
		if (!signerSecretHex) return this.relay.publish(kind, content, tags);
		return withRelayAs(this.config.relayURL, signerSecretHex, this.config.authTagJSON, (relay) =>
			relay.publish(kind, content, tags),
		);
	}

	// An edit or a deletion belongs to the channel its target lives in, not to
	// the conversation it was asked from: the relay rejects a control event
	// whose channel tag names somewhere else, so "delete that 잡담 post" asked
	// in a DM has to land in 잡담.
	async channelOwningMessage(threadId: string, messageId: string): Promise<string> {
		return this.channelOwning(await this.readMessageEvent(messageId), threadId);
	}

	private channelOwning(message: BuzzEvent | undefined, threadId: string): string {
		const owningChannelId = message ? firstTagValue(message, "h") : undefined;
		return owningChannelId ?? this.decodeThreadId(threadId).channelId;
	}

	queryComplete(filter: object): Promise<{ events: BuzzEvent[]; complete: boolean }> {
		return this.relay.queryComplete(filter);
	}

	async readMessageEvent(messageId: string): Promise<BuzzEvent | undefined> {
		const [event] = await this.relay.query({ ids: [messageId], limit: 1 });
		return event;
	}

	// The relay provisions a room's roles and publishes them as its kind 39001
	// admin list, which makes the relay the record of who administers a channel
	// and leaves chatd nothing to decide but what that record says.
	async channelElevatedPubkeys(channelId: string, freshly = false): Promise<Set<string>> {
		const known = freshly ? undefined : this.elevatedPubkeysByChannel.get(channelId);
		if (known) return known;
		const events = await this.relay
			.query({ kinds: [GROUP_ADMINS_KIND], "#d": [channelId] })
			.catch(() => []);
		const elevated = elevatedPubkeysOf(newestOf(events));
		this.elevatedPubkeysByChannel.set(channelId, elevated);
		return elevated;
	}

	async addReaction(threadId: string, messageId: string, emoji: string): Promise<void> {
		const tags: string[][] = [["e", messageId]];
		if (threadId) {
			tags.push(["h", this.decodeThreadId(threadId).channelId]);
		}
		await this.relay.publish(REACTION_KIND, reactionContentOf(String(emoji)), tags);
	}

	async removeReaction(): Promise<void> {}

	async startTyping(threadId: string, _status?: string): Promise<void> {
		await this.signalTyping(threadId, []);
	}

	async stopTyping(threadId: string): Promise<void> {
		await this.signalTyping(threadId, [typingStoppedTag()]);
	}

	private async signalTyping(threadId: string, stateTags: string[][]): Promise<void> {
		const decoded = this.decodeThreadId(threadId);
		const tags: string[][] = [["h", decoded.channelId], ...stateTags];
		if (decoded.rootEventId) tags.push(["e", decoded.rootEventId, "", "root"]);
		await this.relay.publish(TYPING_INDICATOR_KIND, "", tags).catch(() => void 0);
	}

	async fetchMessages(threadId: string, options?: FetchOptions): Promise<FetchResult<BuzzEvent>> {
		const decoded = this.decodeThreadId(threadId);
		const limit = options?.limit && options.limit > 0 ? options.limit : 20;
		if (decoded.rootEventId) return this.fetchThreadMessages(decoded.channelId, decoded.rootEventId, limit);
		const until = decodeCreatedAtCursor(options?.cursor);
		const filter: Record<string, unknown> = {
			kinds: [STREAM_MESSAGE_KIND],
			"#h": [decoded.channelId],
			limit,
		};
		if (until !== undefined) filter.until = until;
		const [events, edits] = await Promise.all([
			this.relay.query(filter),
			this.latestEditsIn(decoded.channelId, limit),
		]);
		const deleted = await this.deletedAmong(events);
		const chronological = events
			.filter((event) => !deleted.has(event.id))
			.sort((first, second) => first.created_at - second.created_at);
		const messages: Message<BuzzEvent>[] = [];
		for (const event of chronological) {
			messages.push(this.buildMessage(event, await this.fetchProfile(event.pubkey), edits.get(event.id)));
		}
		const oldest = chronological[0];
		const nextCursor =
			oldest && events.length >= limit ? encodeCreatedAtCursor(oldest.created_at) : undefined;
		return { messages, nextCursor };
	}

	private async fetchThreadMessages(
		channelId: string,
		rootEventId: string,
		limit: number,
	): Promise<FetchResult<BuzzEvent>> {
		const { events } = await threadEventsOf(this.relay, channelId, rootEventId, limit * 3);
		const [deleted, edits] = await Promise.all([
			this.deletedAmong(events),
			latestEditsTo(this.relay, events.map((event) => event.id)),
		]);
		const chronological = events
			.filter((event) => !deleted.has(event.id))
			.sort((first, second) => first.created_at - second.created_at);
		const messages: Message<BuzzEvent>[] = [];
		for (const event of chronological.slice(-limit)) {
			messages.push(this.buildMessage(event, await this.fetchProfile(event.pubkey), edits.get(event.id)?.content));
		}
		return { messages, nextCursor: undefined };
	}

	// Search reads what a person would see: deletions removed, edits applied,
	// newest of the best matches first. The score only orders candidates; picking
	// the message that was meant stays with the caller.
	get reader(): QueryingRelay {
		return this.relay;
	}

	async searchMessages(request: BuzzMessageSearchRequest, reader: QueryingRelay): Promise<BuzzMessageSearchResult> {
		if (request.messageIds && request.messageIds.length > 0) {
			return { candidates: await this.searchMessagesById(request, request.messageIds, reader), withdrawnIDs: [] };
		}
		const page = request.page ?? firstMessageSearchPage;
		const scan = await scanMessages(reader, {
			channelID: request.channelId,
			rootEventID: request.rootEventId,
			changedSinceSeconds: request.changedSinceSeconds,
			until: page.until,
			limit: Math.max(request.limit * 3, messageSearchScanLimit),
		});
		const deleted = await this.deletedAmong(scan.events, reader);
		const surviving = scan.events.filter((event) => !deleted.has(event.id));
		const visible = surviving.filter((event) => !page.seen.includes(event.id) && isAskedFor(event, request));
		const matched = await this.rankedSearchEvents(visible, request, reader);
		const survivingIDs = new Set(surviving.map((event) => event.id));
		return {
			candidates: await this.searchCandidatesOf(matched.slice(page.skip, page.skip + request.limit), request.channelId, reader),
			nextPage: messageSearchPageAfter(page, scan.scanned, matched.length, request.limit, scan.isScannedToTheEnd),
			withdrawnIDs: scan.changedIDs.filter((messageID) => !survivingIDs.has(messageID)),
		};
	}

	// A message ID names one exact message wherever it lives, so reading by ID
	// crosses channels: what a search in one channel found must be readable from
	// the conversation the request came from.
	private async searchMessagesById(
		request: BuzzMessageSearchRequest,
		messageIds: string[],
		reader: QueryingRelay,
	): Promise<BuzzMessageSearchCandidate[]> {
		const events = await reader.query({
			kinds: [STREAM_MESSAGE_KIND],
			ids: messageIds,
			...(request.channelId && { "#h": [request.channelId] }),
		});
		const matched = await this.rankedSearchEvents(events.filter((event) => isAskedFor(event, request)), request, reader);
		return this.searchCandidatesOf(matched.slice(0, request.limit), request.channelId, reader);
	}

	private async rankedSearchEvents(
		events: BuzzEvent[],
		request: BuzzMessageSearchRequest,
		reader: QueryingRelay,
	): Promise<ScoredCandidate<BuzzEvent>[]> {
		const edits = request.queries.length === 0 ? new Map<string, string>() : await editsTo(reader, events.map((event) => event.id));
		return rankBySearchScore(
			events,
			request.queries,
			(event) => edits.get(event.id) ?? event.content,
			(event) => event.created_at,
			events.length,
		);
	}

	private async searchCandidatesOf(
		scored: ScoredCandidate<BuzzEvent>[],
		channelId: string,
		reader: QueryingRelay,
	): Promise<BuzzMessageSearchCandidate[]> {
		const shown = await shownMessagesOf(reader, channelId, scored.map(({ candidate }) => candidate));
		const messageByID = new Map(shown.map((message) => [message.id, message]));
		return scored.flatMap(({ candidate: event, score }) => {
			const message = messageByID.get(event.id);
			if (!message) return [];
			return [{
				messageID: event.id,
				channelID: firstTagValue(event, "h") ?? channelId,
				rootMessageID: threadTagsOf(event).rootEventId,
				authorPubkeyHex: event.pubkey,
				authoredByAssistant: event.pubkey === this.relay.pubkeyHex,
				createdAt: event.created_at * 1000,
				text: message.body,
				score,
				message,
			}];
		});
	}

	// An edited message is still the event that created it; the edit is an event
	// of its own carrying what the author now means. The agent narrates its work
	// by editing one message many times before it holds the answer, so a reader
	// that ignores edits shows the first draft forever.
	private async latestEditsIn(channelId: string, limit: number): Promise<Map<string, string>> {
		const events = await this.relay
			.query({ kinds: [EDIT_MESSAGE_KIND], "#h": [channelId], limit: Math.max(limit * 3, limit) })
			.catch(() => []);
		return latestEditContentByTarget(events);
	}

	// Somebody deletes a message to unsay it. The relay keeps what was said and
	// records that it was taken back, so a reader that asks only for messages is
	// handed words their author withdrew.
	private async deletedAmong(events: BuzzEvent[], reader: QueryingRelay = this.relay): Promise<Set<string>> {
		return takenBackIDs(
			reader,
			events.map((event) => event.id),
			mostDeletionsReadPerMessage,
		).catch(() => new Set<string>());
	}

	async listPeople(excludePubkeyHex?: string): Promise<{ id: string; name: string; avatarURL?: string }[]> {
		const profileEvents = await this.relay.query({ kinds: [PROFILE_KIND], limit: 500 });
		const latestByPubkey = new Map<string, BuzzEvent>();
		for (const event of profileEvents) {
			const known = latestByPubkey.get(event.pubkey);
			if (!known || event.created_at > known.created_at) latestByPubkey.set(event.pubkey, event);
		}
		const people: { id: string; name: string; avatarURL?: string }[] = [];
		for (const [pubkey, event] of latestByPubkey) {
			if (pubkey === excludePubkeyHex || this.startsNoRun(pubkey)) continue;
			try {
				const parsed = JSON.parse(event.content) as {
					name?: string;
					display_name?: string;
					picture?: string;
				};
				const name = parsed.name ?? parsed.display_name;
				if (!name) continue;
				people.push({ id: pubkey, name, avatarURL: parsed.picture });
			} catch {
				continue;
			}
		}
		return people.sort((first, second) => first.name.localeCompare(second.name));
	}

	async fetchReactions(scopeThreadId: string): Promise<Map<string, ReactionSummary[]>> {
		const decoded = this.decodeThreadId(scopeThreadId);
		const events = await this.relay.query({
			kinds: [REACTION_KIND],
			"#h": [decoded.channelId],
			limit: 500,
		});
		const takenBack = await takenBackReactionIDs(this.relay, events.map((event) => event.id));
		const countsByMessage = new Map<string, Map<string, ReactionSummary>>();
		for (const event of events) {
			if (takenBack.has(event.id)) continue;
			const targetId = firstTagValue(event, "e");
			if (!targetId) continue;
			const display = reactionDisplayOf(event);
			if (!display.emoji) continue;
			const perEmoji = countsByMessage.get(targetId) ?? new Map<string, ReactionSummary>();
			const existing = perEmoji.get(display.emoji);
			if (existing) existing.count += 1;
			else perEmoji.set(display.emoji, { emoji: display.emoji, count: 1, imageURL: display.imageURL });
			countsByMessage.set(targetId, perEmoji);
		}
		const summaries = new Map<string, ReactionSummary[]>();
		for (const [targetId, perEmoji] of countsByMessage) {
			summaries.set(targetId, [...perEmoji.values()]);
		}
		return summaries;
	}

	async fetchThread(threadId: string): Promise<ThreadInfo> {
		const decoded = this.decodeThreadId(threadId);
		const channel = this.channelsById.get(decoded.channelId);
		return {
			id: threadId,
			channelId: decoded.channelId,
			channelName: channel?.name,
			isDM: channel?.isDM ?? false,
			metadata: {},
		};
	}

	isDM(threadId: string): boolean {
		const decoded = this.decodeThreadId(threadId);
		return this.channelsById.get(decoded.channelId)?.isDM ?? false;
	}

	async getUser(userId: string): Promise<UserInfo | null> {
		const profile = await this.fetchProfile(userId);
		const linkedEmail = await this.linkedAccountEmail(userId);
		return {
			userId,
			userName: profile.name ?? userId.slice(0, 8),
			fullName: profile.name ?? userId.slice(0, 8),
			email: linkedEmail ?? profile.nip05,
			avatarUrl: profile.picture,
			isBot: userId === this.relay.pubkeyHex,
		};
	}

	// Everyone in the room but the agent, by the address they sign in with, or
	// nothing when somebody there has no linked account: a room that cannot be
	// named in full cannot be matched to the people who read a memory.
	async roomMemberEmailsOf(threadId: string): Promise<string[] | undefined> {
		const { channelId } = this.decodeThreadId(threadId);
		const [metadataEvents, rosterEvents] = await Promise.all([
			this.relay.query({ kinds: [GROUP_METADATA_KIND], "#d": [channelId] }),
			this.relay.query({ kinds: [GROUP_MEMBERS_KIND], "#d": [channelId] }),
		]);
		const pubkeys = participantsOf(latestEventOf(metadataEvents), latestEventOf(rosterEvents)).filter(
			(pubkey) => pubkey !== this.relay.pubkeyHex,
		);
		if (pubkeys.length === 0) return undefined;
		const links = await this.accountLinks();
		const emails = pubkeys.map((pubkey) => linkedEmailIn(links, pubkey));
		if (emails.some((email) => email === undefined)) {
			console.log(`[buzz] room ${channelId} holds somebody with no linked account, so no shared memory is offered for it`);
			return undefined;
		}
		return [...new Set(emails.filter((email): email is string => email !== undefined))];
	}

	private async linkedAccountEmail(pubkey: string): Promise<string | undefined> {
		return linkedEmailIn(await this.accountLinks(), pubkey);
	}

	private async accountLinks(): Promise<Record<string, unknown>> {
		const linksPath = this.config.accountLinksPath;
		if (!linksPath) return {};
		const linksFile = Bun.file(linksPath);
		if (!(await linksFile.exists())) return {};
		try {
			return (await linksFile.json()) as Record<string, unknown>;
		} catch {
			return {};
		}
	}
}
