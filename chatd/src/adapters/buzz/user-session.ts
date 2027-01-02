import { getPublicKey } from "nostr-tools/pure";
import { withRelayAs } from "./relay-pool.ts";
import { profileEventsOrNone } from "./relay-connection.ts";
import { BlobRefused, imetaTag, uploadBlob, type BlossomBlob } from "./blossom.ts";
import {
	EDIT_MESSAGE_KIND,
	SEND_TAG,
	STREAM_MESSAGE_KIND,
	carriesTag,
	firstTagValue,
	threadTagsOf,
	type BuzzEvent,
} from "./types.ts";
import { isWriterSeat, rolesOnRoster } from "./user-channels.ts";
import { readChannelWindowAsUser } from "./channel-window.ts";
import { sentOnce } from "./sent-once.ts";
import { threadEventsOf } from "./thread-events.ts";
import { hiddenDirectMessageIDs } from "./user-dm-visibility.ts";
import { DELETE_MESSAGE_KIND, EVENT_DELETION_KIND, REACTION_KIND, isAbout, takenBackIDs } from "./deletions.ts";
import { reactionsTo, type UserMessageReaction } from "./user-reactions.ts";
import { mentionTags, mentionsOf, type UserMentions } from "./user-mentions.ts";
import { askOf, recordsAResolution, resolutionOf } from "./ask-tags.ts";
import type { PersonalAsk, PersonalAskResolution } from "../../choice.ts";
import { answeredMessageIDsIn, carriesReplyKind, failureTextOf, webhookNamedIn } from "../../event-tags.ts";
import {
	AttachmentRefused,
	isAlreadyKept,
	type AttachmentRefusal,
	type OutgoingAttachment,
} from "../../outgoing-attachment.ts";

const DM_OPEN_KIND = 41010;
const GROUP_METADATA_KIND = 39000;
const GROUP_MEMBERS_KIND = 39002;
const PROFILE_KIND = 0;

export type UserConversation = {
	channelID: string;
	name: string;
	isDM: boolean;
	isHidden?: boolean;
	isPrivate: boolean;
	participantPubkeyHexes: string[];
	avatarURL?: string;
	description?: string;
	roleOfPubkeyHex?: Record<string, string>;
};

function hexToBytes(hex: string): Uint8Array {
	const bytes = new Uint8Array(hex.length / 2);
	for (let index = 0; index < bytes.length; index++) {
		bytes[index] = Number.parseInt(hex.slice(index * 2, index * 2 + 2), 16);
	}
	return bytes;
}

export function pubkeyFromSecret(userSecretHex: string): string {
	return getPublicKey(hexToBytes(userSecretHex));
}

type ProfileReader = { query: (filter: object) => Promise<BuzzEvent[]> };

async function latestProfileContent(relay: ProfileReader, pubkey: string): Promise<Record<string, unknown> | null> {
	const events = await profileEventsOrNone(relay, { kinds: [PROFILE_KIND], authors: [pubkey], limit: 5 });
	if (events === null) return null;
	const latest = events.sort((first, second) => second.created_at - first.created_at)[0];
	if (!latest?.content) return {};
	try {
		const parsed: unknown = JSON.parse(latest.content);
		return typeof parsed === "object" && parsed !== null && !Array.isArray(parsed)
			? (parsed as Record<string, unknown>)
			: {};
	} catch {
		return {};
	}
}

function profileText(value: unknown): string | undefined {
	return typeof value === "string" ? value : undefined;
}

async function fetchProfileAsUser(relay: ProfileReader, pubkey: string): Promise<{ name?: string; picture?: string }> {
	const held = (await latestProfileContent(relay, pubkey)) ?? {};
	return { name: profileText(held.name) ?? profileText(held.display_name), picture: profileText(held.picture) };
}

export async function setProfilePictureAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	pictureURL: string;
	authTagJSON?: string;
}): Promise<void> {
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, async (relay) => {
		const held = await latestProfileContent(relay, pubkeyFromSecret(request.userSecretHex));
		if (held === null) {
			throw new Error("the profile this picture belongs on could not be read, so the picture was not set; try again");
		}
		await relay.publish(PROFILE_KIND, JSON.stringify({ ...held, picture: request.pictureURL }), []);
	});
}

export async function listUserConversations(
	relayURL: string,
	userSecretHex: string,
	{ withProfiles = true, channelIDs: namedChannelIDs }: { withProfiles?: boolean; channelIDs?: readonly string[] } = {},
): Promise<UserConversation[]> {
	if (namedChannelIDs?.length === 0) return [];
	const namedOnly = namedChannelIDs ? { "#d": [...namedChannelIDs] } : {};
	return withRelayAs(relayURL, userSecretHex, undefined, async (relay) => {
			const userPubkeyHex = relay.pubkeyHex;
			const memberships = await relay.query({ kinds: [GROUP_MEMBERS_KIND], "#p": [userPubkeyHex], ...namedOnly });
			const channelIDs = [
				...new Set(
					memberships.map((event) => firstTagValue(event, "d")).filter((id): id is string => Boolean(id)),
				),
			];
			if (channelIDs.length === 0) return [];
			const [metadataEvents, hiddenChannelIDs] = await Promise.all([
				relay.query({ kinds: [GROUP_METADATA_KIND], "#d": channelIDs }),
				hiddenDirectMessageIDs(relay, userPubkeyHex),
			]);
			const membershipsByChannel = new Map<string, BuzzEvent>();
			for (const event of memberships) {
				const channelID = firstTagValue(event, "d");
				if (!channelID) continue;
				const known = membershipsByChannel.get(channelID);
				if (!known || event.created_at > known.created_at) membershipsByChannel.set(channelID, event);
			}
			const latestMetadata = new Map<string, BuzzEvent>();
			for (const event of metadataEvents) {
				const channelID = firstTagValue(event, "d");
				if (!channelID) continue;
				const known = latestMetadata.get(channelID);
				if (!known || event.created_at > known.created_at) latestMetadata.set(channelID, event);
			}
			const counterparts = new Map<string, string>();
			for (const channelID of channelIDs) {
				const metadata = latestMetadata.get(channelID);
				if (!metadata || firstTagValue(metadata, "t") !== "dm") continue;
				const participants = participantsOf(metadata, membershipsByChannel.get(channelID));
				const counterpart = participants.find((pubkey) => pubkey !== userPubkeyHex);
				if (counterpart) counterparts.set(channelID, counterpart);
			}
			const profiles = withProfiles
				? new Map(await Promise.all([...new Set(counterparts.values())].map(async (pubkey) => [pubkey, await fetchProfileAsUser(relay, pubkey)] as const)))
				: new Map<string, { name?: string; picture?: string }>();
			const conversations: UserConversation[] = [];
			for (const channelID of channelIDs) {
				const metadata = latestMetadata.get(channelID);
				const isDM = metadata ? firstTagValue(metadata, "t") === "dm" : false;
				if (isDM) {
					const participants = participantsOf(metadata, membershipsByChannel.get(channelID));
					const counterpart = counterparts.get(channelID);
					if (!counterpart) continue;
					const profile = profiles.get(counterpart) ?? {};
					conversations.push({
						channelID,
						name: profile.name ?? counterpart.slice(0, 8),
						isDM: true,
						isHidden: hiddenChannelIDs.has(channelID),
						isPrivate: true,
						participantPubkeyHexes: participants,
						avatarURL: profile.picture,
					});
				} else {
					if (metadata && firstTagValue(metadata, "archived") === "true") continue;
					conversations.push({
						channelID,
						name: metadata ? (firstTagValue(metadata, "name") ?? "") : "",
						isDM: false,
						isPrivate: metadata ? carriesTag(metadata, "private") : false,
						participantPubkeyHexes: participantsOf(metadata, membershipsByChannel.get(channelID)),
						description: metadata ? firstTagValue(metadata, "about") : undefined,
						roleOfPubkeyHex: Object.fromEntries(rolesOnRoster(membershipsByChannel.get(channelID))),
					});
				}
			}
			return conversations;
	});
}

export const TIME_ZONE_TAG = "tz";

export function timeZoneTags(timeZone: string | undefined): string[][] {
	return timeZone ? [[TIME_ZONE_TAG, timeZone]] : [];
}

export function sendTags(sendID: string | undefined): string[][] {
	return sendID ? [[SEND_TAG, sendID]] : [];
}

export const TEMPORARY_TAG = "temporary";

export function temporaryTags(isTemporary: boolean | undefined): string[][] {
	return isTemporary ? [[TEMPORARY_TAG]] : [];
}

export const TRANSCRIBED_TAG = "transcribed";

export function transcribedTags(isTranscribed: boolean | undefined): string[][] {
	return isTranscribed ? [[TRANSCRIBED_TAG]] : [];
}

// A person replies only to a thread's root from here, and NIP-10 marks a direct
// reply with the root it answers; the reply marker names the parent of a reply
// to a reply, which this has no way to express.
export function channelMessageTags(
	channelID: string,
	mediaTags: string[][],
	extraTags: string[][] | undefined,
	replyToRootId: string | undefined,
): string[][] {
	const tags: string[][] = [["h", channelID], ...mediaTags, ...(extraTags ?? [])];
	// The relay reads NIP-10 ancestry from the pair: resolve_nip10_thread_meta
	// gives no thread metadata to an event that names a root and no reply, so the
	// message hangs off nothing and the thread opens empty.
	if (replyToRootId) tags.push(["e", replyToRootId, "", "root"], ["e", replyToRootId, "", "reply"]);
	return tags;
}

export async function sendChannelMessageAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	channelID: string;
	message: string;
	attachments?: OutgoingAttachment[];
	replyToRootId?: string;
	extraTags?: string[][];
	createdAtSeconds?: number;
	sendID?: string;
	authTagJSON?: string;
}): Promise<{ id: string; body: string; attachments: UserMessageAttachment[] }> {
	const { body, mediaTags } = await buildMessageBody(request);
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, async (relay) => {
			const publish = async () => {
				const replyToRootId = await threadRootOf(relay, request.replyToRootId);
				return relay.publish(
					STREAM_MESSAGE_KIND,
					body,
					channelMessageTags(request.channelID, mediaTags, request.extraTags, replyToRootId),
					request.createdAtSeconds,
				);
			};
			const send = { authorPubkeyHex: relay.pubkeyHex, channelID: request.channelID, sendID: request.sendID };
			const event = await sentOnce(relay, send, publish);
			return { id: event.id, body: event.content, attachments: attachmentsOf(event) };
	});
}

// A conversation is a message and the replies to it, and nothing deeper. Tags
// name whatever they are given as the root, so answering a reply would open a
// second conversation rooted inside the first one, and the screen would show a
// thread hanging off a thread. Answering a reply answers what it replied to.
export async function threadRootOf(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	replyToId: string | undefined,
): Promise<string | undefined> {
	if (!replyToId) return undefined;
	const [target] = await relay.query({ ids: [replyToId], limit: 1 });
	if (!target) return replyToId;
	return threadTagsOf(target).rootEventId ?? replyToId;
}

// Separating an edit that can never succeed from one worth retrying would
// otherwise mean reading the relay's rejection text.
export class EditTargetLost extends Error {
	constructor(readonly targetEventId: string) {
		super(`the relay has no event ${targetEventId} to edit`);
		this.name = "EditTargetLost";
	}
}

export async function editChannelMessageAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	channelID: string;
	targetEventId: string;
	message: string;
	extraTags?: string[][];
	authTagJSON?: string;
}): Promise<string> {
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, async (relay) => {
			const [target] = await relay.query({ ids: [request.targetEventId] });
			if (!target) throw new EditTargetLost(request.targetEventId);
			const tags: string[][] = [
				["h", request.channelID],
				["e", request.targetEventId],
				...(await attachmentTagsStandingOn(relay, target)),
				...(request.extraTags ?? []),
			];
			const event = await relay.publish(EDIT_MESSAGE_KIND, request.message, tags);
			return event.id;
	});
}

export async function deleteChannelMessageAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	channelID: string;
	targetEventId: string;
	extraTags?: string[][];
	authTagJSON?: string;
}): Promise<void> {
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, async (relay) => {
			const tags: string[][] = [["h", request.channelID], ["e", request.targetEventId], ...(request.extraTags ?? [])];
			await relay.publish(DELETE_MESSAGE_KIND, "", tags);
	});
}

export type UserDirectMessageSend = {
	relayURL: string;
	userSecretHex: string;
	counterpartPubkeyHex: string;
	message: string;
	attachments?: OutgoingAttachment[];
};

export type UserDirectMessageChannel = {
	channelID: string;
	userPubkeyHex: string;
};

export async function ensureUserDirectMessageChannel(
	relayURL: string,
	userSecretHex: string,
	counterpartPubkeyHex: string,
): Promise<UserDirectMessageChannel> {
	return withRelayAs(relayURL, userSecretHex, undefined, async (relay) => {
			const existingChannelID = await findDirectMessageChannelID(relay, relay.pubkeyHex, counterpartPubkeyHex);
			if (existingChannelID) {
				return { channelID: existingChannelID, userPubkeyHex: relay.pubkeyHex };
			}
			const acknowledgement = await relay.publishForAcknowledgement(DM_OPEN_KIND, "", [
				["p", counterpartPubkeyHex],
			]);
			const openedChannelID = channelIDFromAcknowledgement(acknowledgement);
			if (!openedChannelID) {
				throw new Error("relay did not return a direct message channel");
			}
			return { channelID: openedChannelID, userPubkeyHex: relay.pubkeyHex };
	});
}

export async function sendDirectMessageAsUser(request: UserDirectMessageSend): Promise<string> {
	const channel = await ensureUserDirectMessageChannel(
		request.relayURL,
		request.userSecretHex,
		request.counterpartPubkeyHex,
	);
	const { body, mediaTags } = await buildMessageBody(request);
	return withRelayAs(request.relayURL, request.userSecretHex, undefined, async (relay) => {
			const event = await relay.publish(STREAM_MESSAGE_KIND, body, [
				["h", channel.channelID],
				["p", request.counterpartPubkeyHex],
				...mediaTags,
			]);
			return event.id;
	});
}

export async function buildMessageBody(request: {
	relayURL: string;
	userSecretHex: string;
	message: string;
	attachments?: OutgoingAttachment[];
}): Promise<{ body: string; mediaTags: string[][] }> {
	const attachments = request.attachments ?? [];
	if (attachments.length === 0) return { body: request.message, mediaTags: [] };
	const mediaTags: string[][] = [];
	const bodyParts: string[] = request.message.trim() === "" ? [] : [request.message];
	const refusals: AttachmentRefusal[] = [];
	for (const [index, attachment] of attachments.entries()) {
		const blob = await blobOf(request.relayURL, request.userSecretHex, attachment).catch((error: unknown) => {
			if (error instanceof BlobRefused && error.willRefuseAgain) {
				refusals.push({ index, filename: attachment.filename, status: error.status, reason: error.reason });
				return null;
			}
			throw error;
		});
		if (!blob) continue;
		bodyParts.push(linkToBlob(blob, attachment));
		mediaTags.push(imetaTag(blob, attachment.filename));
	}
	if (refusals.length > 0) throw new AttachmentRefused(refusals);
	return { body: bodyParts.join("\n"), mediaTags };
}

async function blobOf(
	relayURL: string,
	userSecretHex: string,
	attachment: OutgoingAttachment,
): Promise<BlossomBlob> {
	if (isAlreadyKept(attachment)) {
		return {
			url: attachment.address,
			sha256: attachment.digest,
			size: attachment.sizeBytes,
			mimeType: attachment.contentType,
		};
	}
	const content = new Uint8Array(Buffer.from(attachment.contentBase64, "base64"));
	return uploadBlob(relayURL, userSecretHex, content, attachment.contentType);
}

function linkToBlob(blob: BlossomBlob, attachment: OutgoingAttachment): string {
	const mediaKind = inlineMediaKindOf(attachment.contentType);
	const label = attachment.filename.trim() || (mediaKind ?? "file");
	return mediaKind ? `![${label}](${blob.url})` : `[${label}](${blob.url})`;
}

function inlineMediaKindOf(contentType: string): "image" | "video" | undefined {
	if (contentType.startsWith("image/")) return "image";
	if (contentType.startsWith("video/")) return "video";
	return undefined;
}

// A room is found the way it is listed: from the membership the person holds in
// it. Asking the counterpart's metadata to name the room misses one they never
// joined, so a fresh room was opened on every send and hundreds of one-member
// rooms accumulated.
export async function findDirectMessageChannelID(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	userPubkeyHex: string,
	counterpartPubkeyHex: string,
): Promise<string | undefined> {
	const memberships = latestByChannelID(
		await relay.query({ kinds: [GROUP_MEMBERS_KIND], "#p": [userPubkeyHex] }),
	);
	const channelIDs = [...memberships.keys()];
	if (channelIDs.length === 0) return undefined;
	const metadataByChannel = latestByChannelID(
		await relay.query({ kinds: [GROUP_METADATA_KIND], "#d": channelIDs }),
	);
	for (const channelID of channelIDs) {
		const metadata = metadataByChannel.get(channelID);
		if (!metadata || firstTagValue(metadata, "t") !== "dm") continue;
		const participants = participantsOf(metadata, memberships.get(channelID));
		if (participants.length !== 2) continue;
		if (participants.includes(userPubkeyHex) && participants.includes(counterpartPubkeyHex)) {
			return channelID;
		}
	}
	return undefined;
}

function latestByChannelID(events: BuzzEvent[]): Map<string, BuzzEvent> {
	const latest = new Map<string, BuzzEvent>();
	for (const event of events) {
		const channelID = firstTagValue(event, "d");
		if (!channelID) continue;
		const known = latest.get(channelID);
		if (!known || event.created_at > known.created_at) latest.set(channelID, event);
	}
	return latest;
}

export function channelIDFromAcknowledgement(acknowledgement: string): string | undefined {
	const payloadStart = acknowledgement.indexOf("{");
	if (payloadStart < 0) return undefined;
	try {
		const payload: unknown = JSON.parse(acknowledgement.slice(payloadStart));
		if (typeof payload === "object" && payload !== null && "channel_id" in payload) {
			const { channel_id: channelID } = payload as { channel_id: unknown };
			return typeof channelID === "string" && channelID.trim() !== "" ? channelID : undefined;
		}
	} catch {
		return undefined;
	}
	return undefined;
}

export type UserMessage = {
	id: string;
	conversationID: string;
	parentID?: string;
	authorPubkeyHex: string;
	body: string;
	postedAt: string;
	editedAt?: string;
	mentions: UserMentions;
	attachments: UserMessageAttachment[];
	reactions: UserMessageReaction[];
	ask?: PersonalAsk;
	answeredMessageIDs?: string[];
	isCheckpoint?: boolean;
	isFailure?: boolean;
	isRawFailure?: boolean;
	isWordsOnlyAnswer?: boolean;
	failureCause?: string;
	isTemporary?: boolean;
	lastReplyAt?: string;
	webhookName?: string;
};

export type UserMessageAttachment = {
	url: string;
	contentType: string;
	sizeBytes: number;
	filename: string;
	digest: string;
};

// A person reads their own conversation with their own key, the same way they
// write to it: the relay decides what they may see, not this process.
export async function listChannelMessagesAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	channelID: string;
	limit: number;
	before?: string;
	authTagJSON?: string;
}): Promise<UserMessagePage> {
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, (relay) =>
		channelMessagePageOf(relay, request.channelID, request.limit, request.before),
	);
}

export type UserMessagePage = { messages: UserMessage[]; hasMoreBefore: boolean };

export async function channelMessagePageOf(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	channelID: string,
	limit: number,
	before?: string,
): Promise<UserMessagePage> {
	const filter: Record<string, unknown> = {
		kinds: [STREAM_MESSAGE_KIND],
		"#h": [channelID],
		limit,
	};
	if (before) filter.until = await postedSecondOf(relay, channelID, before);
	const page = await relay.query(filter);
	const events = page.filter((event) => event.id !== before);
	return { messages: await shownMessagesOf(relay, channelID, events), hasMoreBefore: page.length >= limit };
}

export async function listThreadRootsAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	channelID: string;
	limit: number;
	authTagJSON?: string;
}): Promise<UserMessagePage> {
	const { relayURL, userSecretHex, channelID } = request;
	const window = await readChannelWindowAsUser(relayURL, userSecretHex, channelID, request.limit);
	const messages = await withRelayAs(relayURL, userSecretHex, request.authTagJSON, (relay) =>
		shownMessagesOf(relay, channelID, window.roots),
	);
	return {
		messages: messages.map((message) => ({ ...message, lastReplyAt: window.lastReplyAtByRoot.get(message.id) })),
		hasMoreBefore: window.hasMoreBefore,
	};
}

export async function listThreadAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	channelID: string;
	rootID: string;
	limit: number;
	authTagJSON?: string;
}): Promise<UserMessagePage> {
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, async (relay) => {
		const { events, hasMoreBefore } = await threadEventsOf(relay, request.channelID, request.rootID, request.limit);
		return { messages: await shownMessagesOf(relay, request.channelID, events), hasMoreBefore };
	});
}

export type UserMessageChanges = { messages: UserMessage[]; withdrawnIDs: string[]; hasMoreSince: boolean };

const changeKinds = [REACTION_KIND, EDIT_MESSAGE_KIND, DELETE_MESSAGE_KIND, EVENT_DELETION_KIND];

export async function listChannelChangesAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	channelID: string;
	sinceSeconds: number;
	limit: number;
	authTagJSON?: string;
}): Promise<UserMessageChanges> {
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, (relay) =>
		channelMessageChangesOf(relay, request.channelID, request.sinceSeconds, request.limit),
	);
}

export async function channelMessageChangesOf(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	channelID: string,
	sinceSeconds: number,
	limit: number,
): Promise<UserMessageChanges> {
	const changed = await changedMessageEventsOf(relay, channelID, { since: sinceSeconds }, limit);
	if (!changed) return { messages: [], withdrawnIDs: [], hasMoreSince: true };
	const messages = await shownMessagesOf(relay, channelID, changed.events);
	const shownIDs = new Set(messages.map((message) => message.id));
	return { messages, withdrawnIDs: changed.changedIDs.filter((messageID) => !shownIDs.has(messageID)), hasMoreSince: false };
}

export type ChangedMessageEvents = { events: BuzzEvent[]; changedIDs: string[] };

export async function changedMessageEventsOf(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	channelID: string,
	span: { since: number; until?: number },
	limit: number,
): Promise<ChangedMessageEvents | undefined> {
	const [posted, changes] = await Promise.all([
		relay.query({ kinds: [STREAM_MESSAGE_KIND], "#h": [channelID], ...span, limit }),
		relay.query({ kinds: changeKinds, "#h": [channelID], ...span, limit }),
	]);
	if (posted.length >= limit || changes.length >= limit) return undefined;
	const postedIDs = new Set(posted.map((event) => event.id));
	const changedIDs = await messageIDsChangedBy(relay, changes);
	const earlier = await messagesByID(relay, channelID, changedIDs.filter((messageID) => !postedIDs.has(messageID)));
	return { events: [...posted, ...earlier], changedIDs };
}

async function messageIDsChangedBy(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	changes: BuzzEvent[],
): Promise<string[]> {
	const reactionTakeBacks = changes.filter((event) => isTakeBack(event) && isAbout(event, REACTION_KIND));
	const takenBackReactionIDs = targetsOf(reactionTakeBacks);
	const takenBackReactions = takenBackReactionIDs.length === 0
		? []
		: await relay.query({ ids: takenBackReactionIDs, kinds: [REACTION_KIND] });
	const direct = targetsOf(changes.filter((event) => !reactionTakeBacks.includes(event)));
	return [...new Set([...direct, ...targetsOf(takenBackReactions)])];
}

function isTakeBack(event: BuzzEvent): boolean {
	return event.kind === DELETE_MESSAGE_KIND || event.kind === EVENT_DELETION_KIND;
}

function targetsOf(events: BuzzEvent[]): string[] {
	return events.map((event) => firstTagValue(event, "e")).filter((target): target is string => Boolean(target));
}

export async function readMessageAsUser(request: {
	relayURL: string;
	userSecretHex: string;
	messageID: string;
	authTagJSON?: string;
}): Promise<UserMessage | undefined> {
	return withRelayAs(request.relayURL, request.userSecretHex, request.authTagJSON, async (relay) => {
		const [event] = await relay.query({ ids: [request.messageID], kinds: [STREAM_MESSAGE_KIND], limit: 1 });
		const channelID = event && firstTagValue(event, "h");
		if (!event || !channelID) return undefined;
		const [message] = await shownMessagesOf(relay, channelID, [event]);
		return message;
	});
}

async function messagesByID(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	channelID: string,
	messageIDs: string[],
): Promise<BuzzEvent[]> {
	if (messageIDs.length === 0) return [];
	return relay.query({ ids: messageIDs, kinds: [STREAM_MESSAGE_KIND], "#h": [channelID] });
}

export async function shownMessagesOf(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	channelID: string,
	events: BuzzEvent[],
): Promise<UserMessage[]> {
	const oldestFirst = [...events].sort((first, second) => first.created_at - second.created_at);
	const messageIDs = oldestFirst.map((event) => event.id);
	const [reacted, editEvents, deleted] = await Promise.all([
		reactionsTo(relay, messageIDs),
		editEventsTo(relay, messageIDs),
		deletionsTo(relay, messageIDs),
	]);
	const edited = latestEditByTarget(editEvents);
	return oldestFirst
		.filter((event) => !deleted.has(event.id))
		.map((event) => {
			const message = unreactedMessageOf(event, channelID);
			const edit = edited.get(message.id);
			return {
				...message,
				body: edit?.content ?? message.body,
				mentions: edit ? mentionsOf(edit) : message.mentions,
				attachments: attachmentsOfTags(attachmentTagsAfter(event, editEvents)),
				...(edit && { editedAt: new Date(edit.created_at * 1000).toISOString() }),
				reactions: reacted.get(message.id) ?? [],
				...askFieldOf(message, editEvents),
			};
		});
}

export function unreactedMessageOf(event: BuzzEvent, channelID: string): Omit<UserMessage, "reactions"> {
	return {
		id: event.id,
		conversationID: channelID,
		parentID: threadTagsOf(event).rootEventId,
		authorPubkeyHex: event.pubkey,
		body: event.content,
		postedAt: new Date(event.created_at * 1000).toISOString(),
		mentions: mentionsOf(event),
		attachments: attachmentsOf(event),
		...answeredFieldOf(event),
		...(carriesReplyKind(event.tags, "checkpoint") && { isCheckpoint: true }),
		...(carriesReplyKind(event.tags, "error") && { isFailure: true }),
		...failureTextOf(event.tags),
		...askOfEvent(event),
		...(carriesTag(event, TEMPORARY_TAG) && { isTemporary: true }),
		...webhookNameFieldOf(event),
	};
}

export function webhookNameFieldOf(event: BuzzEvent): { webhookName?: string } {
	const webhookName = webhookNamedIn(event.tags);
	return webhookName ? { webhookName } : {};
}

function answeredFieldOf(event: BuzzEvent): { answeredMessageIDs?: string[] } {
	const answeredMessageIDs = answeredMessageIDsIn(event.tags);
	return answeredMessageIDs.length > 0 ? { answeredMessageIDs } : {};
}

function askOfEvent(event: BuzzEvent): { ask?: PersonalAsk } {
	const ask = askOf(event.tags);
	return ask ? { ask } : {};
}

function askFieldOf(message: { id: string; authorPubkeyHex: string; ask?: PersonalAsk }, editEvents: BuzzEvent[]): { ask?: PersonalAsk } {
	if (!message.ask) return {};
	const resolution = resolutionByAuthor(message, message.ask.interactionID, editEvents);
	return { ask: resolution ? { ...message.ask, resolution } : message.ask };
}

function resolutionByAuthor(
	message: { id: string; authorPubkeyHex: string },
	interactionID: string,
	editEvents: BuzzEvent[],
): PersonalAskResolution | undefined {
	let latest: { createdAt: number; resolution: PersonalAskResolution } | undefined;
	for (const edit of editEvents) {
		if (edit.pubkey !== message.authorPubkeyHex || firstTagValue(edit, "e") !== message.id) continue;
		const resolution = resolutionOf(edit.tags, interactionID);
		if (!resolution) continue;
		if (!latest || edit.created_at > latest.createdAt) latest = { createdAt: edit.created_at, resolution };
	}
	return latest?.resolution;
}

async function postedSecondOf(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	channelID: string,
	messageID: string,
): Promise<number> {
	const [message] = await relay.query({ ids: [messageID], kinds: [STREAM_MESSAGE_KIND], "#h": [channelID], limit: 1 });
	if (!message) {
		throw new Error(`message ${messageID} is not in conversation ${channelID}; page older history from a message id the conversation returned`);
	}
	return message.created_at;
}

// A conversation the relay created names its participants on the metadata; one
// reconciled from an import names them only on the member roster. Either way
// the other person is who a direct conversation is called after.
export function participantsOf(metadata: BuzzEvent | undefined, roster: BuzzEvent | undefined): string[] {
	const named = pubkeysNamedOn(metadata);
	return named.length > 0 ? named : pubkeysNamedOn(roster);
}

function pubkeysNamedOn(event: BuzzEvent | undefined): string[] {
	return (event?.tags ?? [])
		.filter((tag) => tag[0] === "p" && typeof tag[1] === "string" && !isWriterSeat(tag))
		.map((tag) => tag[1] as string);
}

// A buzz message describes each file it carries on an imeta tag, whose entries
// are "name value" strings rather than positions, so the tag is read by name.
export function attachmentsOf(event: BuzzEvent): UserMessageAttachment[] {
	return attachmentsOfTags(event.tags);
}

export function attachmentsOfTags(tags: string[][]): UserMessageAttachment[] {
	const attachments: UserMessageAttachment[] = [];
	for (const tag of tags) {
		if (tag[0] !== "imeta") continue;
		const described = new Map<string, string>();
		for (const entry of tag.slice(1)) {
			if (typeof entry !== "string") continue;
			const space = entry.indexOf(" ");
			if (space > 0) described.set(entry.slice(0, space), entry.slice(space + 1));
		}
		const url = described.get("url");
		if (!url) continue;
		attachments.push({
			url,
			contentType: described.get("m") ?? "application/octet-stream",
			sizeBytes: Number(described.get("size") ?? 0) || 0,
			filename: described.get("filename")?.trim() || url.slice(url.lastIndexOf("/") + 1),
			digest: described.get("x")?.trim() ?? "",
		});
	}
	return attachments;
}

// A message that was edited still reads as the event that created it, so the
// latest edit is what the author last meant to say. An agent narrating its work
// edits one message many times before it holds the answer.
export async function editsTo(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	messageIDs: string[],
): Promise<Map<string, string>> {
	const latest = await latestEditsTo(relay, messageIDs);
	return new Map([...latest].map(([messageID, event]) => [messageID, event.content]));
}

export async function latestEditsTo(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	messageIDs: string[],
): Promise<Map<string, BuzzEvent>> {
	return latestEditByTarget(await editEventsTo(relay, messageIDs));
}

// Buzz reads a message's attachments off its newest edit alone (block/buzz
// docs/operator-private-media.md), so an edit names them again or takes them away.
export async function attachmentTagsStandingOn(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	message: BuzzEvent,
): Promise<string[][]> {
	return attachmentTagsAfter(message, await editEventsTo(relay, [message.id]));
}

export async function tagsAnEditCarriesOn(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	message: BuzzEvent,
): Promise<{ attachmentTags: string[][]; mentionTags: string[][] }> {
	const edits = await editEventsTo(relay, [message.id]);
	return {
		attachmentTags: attachmentTagsAfter(message, edits),
		mentionTags: mentionTags(mentionsOf(latestEditByTarget(edits).get(message.id) ?? message)),
	};
}

function attachmentTagsAfter(message: BuzzEvent, edits: BuzzEvent[]): string[][] {
	const namingAttachments = edits.filter((edit) => firstTagValue(edit, "e") === message.id && attachmentsOf(edit).length > 0);
	const standing = namingAttachments.reduce((newest, edit) => (edit.created_at >= newest.created_at ? edit : newest), message);
	return standing.tags.filter((tag) => tag[0] === "imeta");
}

async function editEventsTo(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	messageIDs: string[],
): Promise<BuzzEvent[]> {
	if (messageIDs.length === 0) return [];
	return relay.query({ kinds: [EDIT_MESSAGE_KIND], "#e": messageIDs, limit: messageIDs.length * mostEditsReadPerMessage });
}

function latestEditByTarget(events: BuzzEvent[]): Map<string, BuzzEvent> {
	const latest = new Map<string, BuzzEvent>();
	for (const event of events) {
		if (recordsAResolution(event.tags)) continue;
		const messageID = firstTagValue(event, "e");
		if (!messageID) continue;
		const known = latest.get(messageID);
		if (!known || known.created_at < event.created_at) latest.set(messageID, event);
	}
	return latest;
}

const mostEditsReadPerMessage = 32;

// A deleted message is still the event that created it, and the deletion is an
// event of its own tagging what it took back. The agent's reader has always
// listened for those; the reader a person's messenger screen uses had not, so a
// message somebody deleted went on being shown to everybody.
export async function deletionsTo(
	relay: { query: (filter: object) => Promise<BuzzEvent[]> },
	messageIDs: string[],
): Promise<Set<string>> {
	return takenBackIDs(relay, messageIDs, mostDeletionsReadPerMessage);
}

const mostDeletionsReadPerMessage = 4;
