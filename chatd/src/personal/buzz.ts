import type { BuzzAdapter } from "../adapters/buzz/adapter.ts";
import { deleteThread } from "../adapters/buzz/thread-deletion.ts";
import type { BuzzEvent } from "../adapters/buzz/types.ts";
import { isElevatedIn, signingKeyring } from "../message-ownership.ts";
import { type BlobBody, BlobRefused, isServedByTheRelay, putBlobUntilKept, readAuthorizationHeader } from "../adapters/buzz/blossom.ts";
import { fetchFromRelay } from "../adapters/buzz/relay-trust.ts";
import type { AttachmentAlreadyKept } from "../outgoing-attachment.ts";
import { withSpooledMedia } from "./media-spool.ts";
import { publisherClockAllowanceSeconds } from "../adapters/buzz/publisher-clock.ts";
import { withCanonicalMedia } from "./media-canonical.ts";
import { rangesOf } from "./ranged-read.ts";
import { MalformedRequest } from "./parse.ts";
import { addReactionAsUser, removeReactionAsUser } from "../adapters/buzz/user-reactions.ts";
import { mentionTags } from "../adapters/buzz/user-mentions.ts";
import { answerTags } from "../adapters/buzz/ask-tags.ts";
import type { AnsweredChoice } from "../choice.ts";
import { withWhatEachOptionSends } from "../card-press.ts";
import { emojiTagsFor, listCustomEmojiAsUser, normalizedShortcode, shortcodesIn, type CustomEmoji } from "../adapters/buzz/user-emoji.ts";
import { listActivityAsUser, markConversationsReadAsUser, type ActivityRow } from "../adapters/buzz/personal-read.ts";
import { RelayRequestRefused } from "../adapters/buzz/relay-request.ts";
import { readThroughAsUser } from "../adapters/buzz/read-through.ts";
import { announceTypingAsUser } from "../adapters/buzz/user-typing.ts";
import { searchChannelMessagesAsUser } from "../adapters/buzz/user-message-search.ts";
import { hideDirectMessageAsUser, revealDirectMessageAsUser } from "../adapters/buzz/user-dm-visibility.ts";
import { listInboxAsUser } from "../adapters/buzz/user-inbox.ts";
import {
	deleteChannelMessageAsUser,
	editChannelMessageAsUser,
	ensureUserDirectMessageChannel,
	listChannelChangesAsUser,
	listChannelMessagesAsUser,
	listThreadAsUser,
	listThreadRootsAsUser,
	listUserConversations,
	pubkeyFromSecret,
	readMessageAsUser,
	sendChannelMessageAsUser,
	sendTags,
	setProfilePictureAsUser,
	temporaryTags,
	timeZoneTags,
	transcribedTags,
	type UserMessagePage,
} from "../adapters/buzz/user-session.ts";
import {
	addChannelMembersAsUser,
	addChannelOwnerAsUser,
	allowWebhooksAsUser,
	changeChannelAsUser,
	createChannelAsUser,
	deleteChannelAsUser,
	handOverOwnershipAsUser,
	joinChannelAsUser,
	leaveChannelAsUser,
	listOpenChannelsAsUser,
	removeChannelMemberAsUser,
} from "../adapters/buzz/user-channels.ts";
import {
	CredentialRefused,
	UnsupportedByPlatform,
	requireMatchingCredential,
	type ActorCredential,
	type CreatedPersonalChannel,
	type CredentialRequirement,
	type PersonalConversation,
	type PersonalEmoji,
	type PersonalGateway,
	type IssuedCredential,
	type NewPersonalChannel,
	type PersonalChannelChange,
	type PersonalIdentity,
	type KeptMedia,
	type KnownPicture,
	type MediaSource,
	MediaRefused,
	type PersonalMentions,
	type PersonalInbox,
	type PersonalInboxPage,
	type PersonalMessage,
	type PersonalMessageMatch,
	type PersonalMessageChanges,
	type PersonalMessagePage,
	type PersonalPerson,
	type PersonalReadCount,
	type PersonalSend,
	ReadRefused,
} from "./gateway.ts";
import { createBuzzArrivalWatch, type BuzzArrivalWatch } from "./buzz-arrival-watch.ts";
import { personalMatchOf, personalMessageOf } from "./personal-message.ts";
import type { HostKeys } from "../event-tags.ts";

export type BuzzPersonalSettings = {
	relayURL: string;
	authTagJSON?: string;
	admindBaseURL?: string;
};

export function createBuzzPersonalGateway(
	adapter: BuzzAdapter,
	settings: BuzzPersonalSettings,
): PersonalGateway {
	return new BuzzPersonalGateway(adapter, settings);
}

const messagesReadAtOnce = 50;
const threadRootsReadAtOnce = 100;
const threadMessagesReadAtOnce = 200;


function createdAtOf(send: PersonalSend | undefined, nowSeconds: number): number | undefined {
	if (!send?.sentAt) return undefined;
	const sentAtSeconds = Math.floor(send.sentAt.getTime() / 1000);
	const secondsAgo = nowSeconds - sentAtSeconds;
	return secondsAgo >= 0 && secondsAgo <= publisherClockAllowanceSeconds ? sentAtSeconds : undefined;
}

function ownKeyFirst(
	actor: ActorCredential,
	keyring: (author: string, id: string) => Promise<string>,
): (author: string, id: string) => Promise<string> {
	const ownPubkey = pubkeyFromSecret(actor.secret);
	return (author, id) => (author === ownPubkey ? Promise.resolve(actor.secret) : keyring(author, id));
}

function unreadCountOf(activity: ActivityRow): PersonalReadCount {
	const { ids, hasMore } = activity.unreadMessages;
	const fewest = activity.isUnread ? 1 : 0;
	return { status: hasMore ? "at_least" : "exact", value: Math.max(ids.length, fewest) };
}

function personalPageOf(page: UserMessagePage, readAt: string, hostKeys: HostKeys): PersonalMessagePage {
	return {
		messages: page.messages.map((message) => personalMessageOf(message, hostKeys)),
		hasMoreBefore: page.hasMoreBefore,
		readAt,
	};
}

class BuzzPersonalGateway implements PersonalGateway {
	readonly platform = "buzz";
	readonly credentialKind = "buzz-secret";
	private readonly arrivals: BuzzArrivalWatch;

	constructor(
		private readonly adapter: BuzzAdapter,
		private readonly settings: BuzzPersonalSettings,
	) {
		this.arrivals = createBuzzArrivalWatch(settings.relayURL, settings.authTagJSON, adapter.hostKeys);
	}

	private hostKeysNaming(agentExternalID: string | undefined): HostKeys {
		return { ...this.adapter.hostKeys, agentPubkeyHex: agentExternalID };
	}

	async watchArrivals(
		actor: ActorCredential,
		arrivalsURL: string,
		typingURL?: string,
		withdrawalsURL?: string,
		attachmentsURL?: string,
		changesURL?: string,
	): Promise<void> {
		this.require(actor);
		await this.arrivals.watch(actor.secret, arrivalsURL, typingURL, withdrawalsURL, attachmentsURL, changesURL);
	}

	async announceTyping(actor: ActorCredential, conversationID: string, threadRootID?: string): Promise<void> {
		this.require(actor);
		await announceTypingAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			threadRootID,
			authTagJSON: this.settings.authTagJSON,
		});
	}

	credentialRequirement(): CredentialRequirement {
		return {
			kind: "secret",
			credentialKind: this.credentialKind,
			fields: [{ name: "secret", label: "Your Buzz secret key", isSecret: true }],
		};
	}

	async issueCredential(answers: Record<string, string>): Promise<IssuedCredential> {
		const secret = answers.secret ?? "";
		if (!secret) throw new CredentialRefused("a Buzz identity needs its secret key");
		const credential = { kind: this.credentialKind, secret };
		return { credential, identity: await this.identity(credential) };
	}

	async identity(actor: ActorCredential): Promise<PersonalIdentity> {
		this.require(actor);
		const externalID = pubkeyFromSecret(actor.secret);
		const user = await this.adapter.getUser(externalID).catch(() => null);
		return { externalID, name: user?.fullName, serverURL: this.settings.relayURL };
	}

	async listConversations(actor: ActorCredential, conversationIDs?: readonly string[]): Promise<PersonalConversation[]> {
		this.require(actor);
		const [conversations, activityOfChannel] = await Promise.all([
			listUserConversations(this.settings.relayURL, actor.secret, { channelIDs: conversationIDs }),
			this.readActivityOfChannels(actor),
		]);
		return conversations.map((conversation) => {
			const activity = activityOfChannel.get(conversation.channelID);
			return {
				id: conversation.channelID,
				name: conversation.name,
				kind: conversation.isDM ? "dm" : "group",
				isHidden: conversation.isHidden,
				isPrivate: conversation.isPrivate,
				avatarURL: conversation.avatarURL,
				participantExternalIDs: conversation.participantPubkeyHexes,
				description: conversation.description,
				roleOfExternalID: conversation.roleOfPubkeyHex,
				unread: activity && unreadCountOf(activity),
				lastMessageAt: activity?.latestMessage && new Date(activity.latestMessage.arrivedAt * 1000).toISOString(),
				hasNoMessages: activity && !activity.latestMessage,
			};
		});
	}

	private async readActivityOfChannels(actor: ActorCredential): Promise<Map<string, ActivityRow>> {
		try {
			const activity = await listActivityAsUser(this.settings.relayURL, actor.secret);
			return new Map(activity.filter((row) => !row.threadRootID).map((row) => [row.channelID, row]));
		} catch (error) {
			if (error instanceof RelayRequestRefused && error.isUnavailable) return new Map();
			throw error;
		}
	}

	async listPeople(actor: ActorCredential): Promise<PersonalPerson[]> {
		this.require(actor);
		const people = await this.adapter.listPeople();
		return people.map((person) => ({
			externalID: person.id,
			name: person.name,
			avatarURL: person.avatarURL,
		}));
	}

	async ensureDirectConversation(
		actor: ActorCredential,
		counterpartExternalIDs: string[],
	): Promise<PersonalConversation> {
		this.require(actor);
		const counterpart = counterpartExternalIDs[0] ?? this.adapter.botPubkey;
		if (counterpartExternalIDs.length > 1) {
			throw new UnsupportedByPlatform(this.platform, "open a group direct conversation");
		}
		const channel = await ensureUserDirectMessageChannel(
			this.settings.relayURL,
			actor.secret,
			counterpart,
		);
		await this.revealDirectConversation(actor, channel.channelID);
		return { id: channel.channelID, name: "", kind: "dm", isPrivate: true };
	}

	async hideDirectConversation(actor: ActorCredential, conversationID: string): Promise<void> {
		this.require(actor);
		await hideDirectMessageAsUser({ relayURL: this.settings.relayURL, userSecretHex: actor.secret, channelID: conversationID });
	}

	async revealDirectConversation(actor: ActorCredential, conversationID: string): Promise<void> {
		this.require(actor);
		await revealDirectMessageAsUser({ relayURL: this.settings.relayURL, userSecretHex: actor.secret, channelID: conversationID });
	}

	async createChannel(actor: ActorCredential, channel: NewPersonalChannel): Promise<CreatedPersonalChannel> {
		this.require(actor);
		const created = await createChannelAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			spec: {
				name: channel.name,
				description: channel.description,
				visibility: channel.visibility,
				memberPubkeyHexes: this.membersOfNewChannel(channel),
			},
		});
		return {
			id: created.channelID,
			name: created.name,
			description: channel.description,
			kind: "group",
			isPrivate: channel.visibility === "private",
			uninvitedExternalIDs: created.uninvitedPubkeyHexes,
		};
	}

	private membersOfNewChannel(channel: NewPersonalChannel): string[] {
		if (channel.visibility !== "open") return channel.memberExternalIDs;
		return [...new Set([...channel.memberExternalIDs, this.adapter.botPubkey])];
	}

	async listOpenChannels(actor: ActorCredential): Promise<PersonalConversation[]> {
		this.require(actor);
		const channels = await listOpenChannelsAsUser({ relayURL: this.settings.relayURL, userSecretHex: actor.secret });
		return channels.map((channel) => ({
			id: channel.channelID,
			name: channel.name,
			description: channel.description,
			kind: "group",
			isPrivate: false,
		}));
	}

	async joinChannel(actor: ActorCredential, conversationID: string): Promise<void> {
		this.require(actor);
		await joinChannelAsUser({ relayURL: this.settings.relayURL, userSecretHex: actor.secret, channelID: conversationID });
	}

	async addChannelMembers(
		actor: ActorCredential,
		conversationID: string,
		memberExternalIDs: string[],
	): Promise<{ uninvitedExternalIDs: string[] }> {
		this.require(actor);
		const added = await addChannelMembersAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			memberPubkeyHexes: memberExternalIDs,
		});
		return { uninvitedExternalIDs: added.uninvitedPubkeyHexes };
	}

	async removeChannelMember(
		actor: ActorCredential,
		conversationID: string,
		externalID: string,
	): Promise<void> {
		this.require(actor);
		await removeChannelMemberAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			memberPubkeyHex: externalID,
		});
	}

	async leaveChannel(actor: ActorCredential, conversationID: string): Promise<void> {
		this.require(actor);
		await leaveChannelAsUser({ relayURL: this.settings.relayURL, userSecretHex: actor.secret, channelID: conversationID });
	}

	async handOverChannel(
		actor: ActorCredential,
		conversationID: string,
		newOwnerExternalID: string,
	): Promise<void> {
		this.require(actor);
		await handOverOwnershipAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			newOwnerPubkeyHex: newOwnerExternalID,
		});
	}

	async addChannelOwner(
		actor: ActorCredential,
		conversationID: string,
		externalID: string,
	): Promise<{ newToChannel: boolean }> {
		this.require(actor);
		return addChannelOwnerAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			newOwnerPubkeyHex: externalID,
		});
	}

	async changeChannel(actor: ActorCredential, conversationID: string, change: PersonalChannelChange): Promise<{ name?: string }> {
		this.require(actor);
		return changeChannelAsUser({ relayURL: this.settings.relayURL, userSecretHex: actor.secret, channelID: conversationID, change });
	}

	async allowWebhooks(actor: ActorCredential, conversationID: string): Promise<void> {
		this.require(actor);
		const { webhookPubkey } = this.adapter;
		if (!webhookPubkey) throw new UnsupportedByPlatform(this.platform, "take webhooks before it holds a key for them");
		await allowWebhooksAsUser({ relayURL: this.settings.relayURL, userSecretHex: actor.secret, channelID: conversationID, webhookPubkeyHex: webhookPubkey });
	}

	async deleteChannel(actor: ActorCredential, conversationID: string): Promise<void> {
		this.require(actor);
		await deleteChannelAsUser({ relayURL: this.settings.relayURL, userSecretHex: actor.secret, channelID: conversationID });
	}

	async markReadThrough(
		actor: ActorCredential,
		conversationID: string,
		messageID: string,
		threadRootID?: string,
	): Promise<void> {
		this.require(actor);
		await readThroughAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			authTagJSON: this.settings.authTagJSON,
			context: { channelID: conversationID, threadRootID },
			messageID,
		});
	}

	async markConversationsRead(actor: ActorCredential, conversationIDs?: readonly string[]): Promise<string[]> {
		this.require(actor);
		return await markConversationsReadAsUser(this.settings.relayURL, actor.secret, conversationIDs);
	}

	async listInbox(actor: ActorCredential, page: PersonalInboxPage): Promise<PersonalInbox> {
		this.require(actor);
		const inbox = await listInboxAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			untilSeconds: page.until ? Math.floor(page.until.getTime() / 1000) : undefined,
			excludeConversationIDs: page.excludeConversationIDs,
			isUnreadOnly: page.isUnreadOnly,
			authTagJSON: this.settings.authTagJSON,
		});
		const items = inbox.items.map((item) => ({
			reason: item.reason,
			isUnread: item.isUnread,
			message: personalMatchOf(item.message, this.adapter.hostKeys),
		}));
		return { items, hasMoreBefore: inbox.hasMoreBefore };
	}

	async listMessages(
		actor: ActorCredential,
		conversationID: string,
		before?: string,
		agentExternalID?: string,
	): Promise<PersonalMessagePage> {
		this.require(actor);
		const readAt = new Date().toISOString();
		const page = await listChannelMessagesAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			limit: messagesReadAtOnce,
			before,
			authTagJSON: this.settings.authTagJSON,
		});
		return personalPageOf(page, readAt, this.hostKeysNaming(agentExternalID));
	}

	async listThreadRoots(actor: ActorCredential, conversationID: string, agentExternalID?: string): Promise<PersonalMessagePage> {
		this.require(actor);
		const readAt = new Date().toISOString();
		const page = await listThreadRootsAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			limit: threadRootsReadAtOnce,
			authTagJSON: this.settings.authTagJSON,
		});
		return personalPageOf(page, readAt, this.hostKeysNaming(agentExternalID));
	}

	async listThread(
		actor: ActorCredential,
		conversationID: string,
		threadRootID: string,
		agentExternalID?: string,
	): Promise<PersonalMessagePage> {
		this.require(actor);
		const readAt = new Date().toISOString();
		const page = await listThreadAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			rootID: threadRootID,
			limit: threadMessagesReadAtOnce,
			authTagJSON: this.settings.authTagJSON,
		});
		return personalPageOf(page, readAt, this.hostKeysNaming(agentExternalID));
	}

	async listMessageChanges(
		actor: ActorCredential,
		conversationID: string,
		since: Date,
		agentExternalID?: string,
	): Promise<PersonalMessageChanges> {
		this.require(actor);
		const readAt = new Date().toISOString();
		const changes = await listChannelChangesAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			sinceSeconds: Math.floor(since.getTime() / 1000) - publisherClockAllowanceSeconds,
			limit: messagesReadAtOnce,
			authTagJSON: this.settings.authTagJSON,
		});
		return {
			messages: changes.messages.map((message) => personalMessageOf(message, this.hostKeysNaming(agentExternalID))),
			withdrawnIDs: changes.withdrawnIDs,
			hasMoreSince: changes.hasMoreSince,
			readAt,
		};
	}

	async readMessage(
		actor: ActorCredential,
		messageID: string,
		agentExternalID?: string,
	): Promise<PersonalMessage | undefined> {
		this.require(actor);
		const read = await readMessageAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			messageID,
			authTagJSON: this.settings.authTagJSON,
		});
		if (!read) return undefined;
		const message = personalMessageOf(read, this.hostKeysNaming(agentExternalID));
		return message.ask ? { ...message, ask: withWhatEachOptionSends(message.ask) } : message;
	}

	async searchMessages(
		actor: ActorCredential,
		conversationID: string,
		query: string,
	): Promise<PersonalMessageMatch[]> {
		this.require(actor);
		const matches = await searchChannelMessagesAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			query,
			authTagJSON: this.settings.authTagJSON,
		});
		return matches.map((match) => personalMatchOf(match, this.adapter.hostKeys));
	}

	async sendMessage(
		actor: ActorCredential,
		conversationID: string,
		body: string,
		parentID?: string,
		attachments: AttachmentAlreadyKept[] = [],
		mentions?: PersonalMentions,
		timeZone?: string,
		answer?: AnsweredChoice,
		send?: PersonalSend,
	): Promise<PersonalMessage> {
		this.require(actor);
		const createdAtSeconds = createdAtOf(send, Math.floor(Date.now() / 1000));
		const sent = await sendChannelMessageAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			message: body,
			attachments,
			replyToRootId: parentID,
			extraTags: [
				...mentionTags(mentions && { pubkeyHexes: mentions.externalIDs, isEveryone: mentions.isEveryone }),
				...(await this.customEmojiTagsFor(actor, body)),
				...timeZoneTags(timeZone),
				...answerTags(answer),
				...sendTags(send?.sendID),
				...temporaryTags(send?.isTemporary),
				...transcribedTags(send?.isTranscribed),
			],
			createdAtSeconds,
			sendID: createdAtSeconds === undefined ? send?.sendID : undefined,
			authTagJSON: this.settings.authTagJSON,
		});
		return {
			id: sent.id,
			conversationID,
			parentID,
			authorExternalID: pubkeyFromSecret(actor.secret),
			body: sent.body,
			postedAt: new Date().toISOString(),
			mentions,
			reactions: [],
			attachments: sent.attachments.map((attachment) => ({
				id: attachment.url,
				filename: attachment.filename,
				contentType: attachment.contentType,
				sizeBytes: attachment.sizeBytes,
				digest: attachment.digest,
			})),
			...(send?.isTemporary && { isTemporary: true }),
		};
	}

	async editMessage(
		actor: ActorCredential,
		conversationID: string,
		messageID: string,
		body: string,
		mentions?: PersonalMentions,
	): Promise<PersonalMessage> {
		this.require(actor);
		if (await this.isWrittenByTheAgent(messageID)) {
			const edited = await this.adapter.editMessage(
				this.adapter.encodeThreadId({ channelId: conversationID }),
				messageID,
				body,
			);
			return this.agentMessage(edited.id, conversationID, body);
		}
		const editID = await editChannelMessageAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			targetEventId: messageID,
			message: body,
			extraTags: [
				...mentionTags(mentions && { pubkeyHexes: mentions.externalIDs, isEveryone: mentions.isEveryone }),
				...(await this.customEmojiTagsFor(actor, body)),
			],
			authTagJSON: this.settings.authTagJSON,
		});
		return {
			id: editID,
			conversationID,
			authorExternalID: pubkeyFromSecret(actor.secret),
			body,
			postedAt: new Date().toISOString(),
			editedAt: new Date().toISOString(),
			mentions,
			reactions: [],
			attachments: [],
		};
	}

	async deleteMessage(
		actor: ActorCredential,
		conversationID: string,
		messageID: string,
	): Promise<void> {
		this.require(actor);
		const root = await this.adapter.readMessageEvent(messageID);
		const channelID = await this.adapter.channelOwningMessage(
			this.adapter.encodeThreadId({ channelId: conversationID }),
			messageID,
		);
		const keyring = ownKeyFirst(actor, signingKeyring(this.settings.admindBaseURL));
		await deleteThread({
			relay: this.adapter,
			channelID,
			rootEventId: messageID,
			mayClearReplies: () => this.mayClearReplies(actor, root, channelID),
			deleteRoot: () => this.deleteOneMessage(actor, channelID, messageID),
			deleteReply: (reply) => this.deleteSomebodyElses(channelID, reply, keyring),
		});
	}

	private async mayClearReplies(
		actor: ActorCredential,
		root: BuzzEvent | undefined,
		channelID: string,
	): Promise<boolean> {
		if (!root) return false;
		if (root.pubkey !== this.adapter.botPubkey) return true;
		return isElevatedIn(this.adapter, channelID, pubkeyFromSecret(actor.secret), true);
	}

	private async deleteOneMessage(
		actor: ActorCredential,
		conversationID: string,
		messageID: string,
	): Promise<void> {
		if (await this.isWrittenByTheAgent(messageID)) {
			await this.adapter.deleteMessage(this.adapter.encodeThreadId({ channelId: conversationID }), messageID);
			return;
		}
		await deleteChannelMessageAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			targetEventId: messageID,
			authTagJSON: this.settings.authTagJSON,
		});
	}

	private async deleteSomebodyElses(
		channelID: string,
		reply: BuzzEvent,
		keyring: (author: string, id: string) => Promise<string>,
	): Promise<void> {
		if (reply.pubkey === this.adapter.botPubkey) {
			await this.adapter.deleteMessage(this.adapter.encodeThreadId({ channelId: channelID }), reply.id);
			return;
		}
		await deleteChannelMessageAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: await keyring(reply.pubkey, reply.id),
			channelID,
			targetEventId: reply.id,
			authTagJSON: this.settings.authTagJSON,
		});
	}

	async addReaction(
		actor: ActorCredential,
		conversationID: string,
		messageID: string,
		emoji: string,
	): Promise<void> {
		this.require(actor);
		const custom = await this.customEmojiNamed(actor, emoji);
		await addReactionAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			targetEventId: messageID,
			emoji: custom ? `:${custom.shortcode}:` : emoji,
			extraTags: custom && [["emoji", custom.shortcode, custom.url]],
			authTagJSON: this.settings.authTagJSON,
		});
	}

	async removeReaction(
		actor: ActorCredential,
		conversationID: string,
		messageID: string,
		emoji: string,
	): Promise<void> {
		this.require(actor);
		await removeReactionAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			channelID: conversationID,
			targetEventId: messageID,
			emoji,
			authTagJSON: this.settings.authTagJSON,
		});
	}

	async listCustomEmoji(actor: ActorCredential): Promise<PersonalEmoji[]> {
		this.require(actor);
		const community = await this.communityEmoji(actor);
		return community.map((emoji) => ({ name: emoji.shortcode, url: emoji.url }));
	}

	async readMedia(actor: ActorCredential, url: string, range: string): Promise<Response> {
		this.require(actor);
		if (!isServedByTheRelay(url, this.settings.relayURL)) {
			throw new MalformedRequest(`${url} is not held by this messenger's file store`);
		}
		const response = await fetchFromRelay(url, { headers: { Authorization: readAuthorizationHeader(actor.secret, url), Range: range } });
		if (response.status === 404) return Response.json({ error: `${url} is not a file this person may read` }, { status: 404 });
		if (response.status !== 206 && response.status !== 200 && response.status !== 416) {
			throw new ReadRefused("buzz", url, response.status);
		}
		const headers = new Headers({
			"Content-Type": response.headers.get("content-type") ?? "application/octet-stream",
		});
		for (const name of ["content-length", "content-range"]) {
			const value = response.headers.get(name);
			if (value) headers.set(name, value);
		}
		return new Response(response.body, { status: response.status, headers });
	}

	async uploadMedia(actor: ActorCredential, source: MediaSource): Promise<KeptMedia> {
		this.require(actor);
		return this.uploadMediaSignedWith(actor.secret, source);
	}

	async uploadMediaAsTheAgent(source: MediaSource): Promise<KeptMedia> {
		return this.uploadMediaSignedWith(this.adapter.signingSecretHex, source);
	}

	private uploadMediaSignedWith(secretHex: string, source: MediaSource): Promise<KeptMedia> {
		const ranges = rangesOf((rangeHeader) => fetch(source.url, { headers: { Range: rangeHeader } }));
		return withSpooledMedia(ranges, (spooled) => withCanonicalMedia(spooled, source.contentType, async (media) => {
			const bodyOf = (): BlobBody => ({ body: Bun.file(media.path).stream(), digestHex: media.digestHex, sizeBytes: media.sizeBytes });
			const blob = await putBlobUntilKept(this.settings.relayURL, secretHex, bodyOf, media.contentType).catch((error: unknown) => {
				if (error instanceof BlobRefused && error.willRefuseAgain) {
					throw new MediaRefused(error.status, error.reason);
				}
				throw error;
			});
			return { address: blob.url, digest: blob.sha256, sourceDigest: spooled.digestHex, sizeBytes: blob.size, contentType: blob.mimeType };
		}));
	}

	async setProfilePicture(actor: ActorCredential, pictureURL: string): Promise<KnownPicture> {
		this.require(actor);
		if (!isServedByTheRelay(pictureURL, this.settings.relayURL)) {
			throw new MalformedRequest(`${pictureURL} is not held by this messenger's file store`);
		}
		await setProfilePictureAsUser({
			relayURL: this.settings.relayURL,
			userSecretHex: actor.secret,
			pictureURL,
			authTagJSON: this.settings.authTagJSON,
		});
		const externalID = pubkeyFromSecret(actor.secret);
		this.adapter.forgetProfile(externalID);
		return { externalID, avatarURL: pictureURL };
	}

	private communityEmoji(actor: ActorCredential): Promise<CustomEmoji[]> {
		return listCustomEmojiAsUser(this.settings.relayURL, actor.secret, this.settings.authTagJSON);
	}

	private async customEmojiNamed(actor: ActorCredential, name: string): Promise<CustomEmoji | undefined> {
		const shortcode = normalizedShortcode(name);
		if (!shortcode) return undefined;
		const community = await this.communityEmoji(actor);
		return community.find((emoji) => emoji.shortcode === shortcode);
	}

	private async customEmojiTagsFor(actor: ActorCredential, text: string): Promise<string[][]> {
		if (shortcodesIn(text).length === 0) return [];
		return emojiTagsFor(text, await this.communityEmoji(actor));
	}

	// A person's own key cannot sign away the agent's message, so a change to
	// one is published by the agent. Everything else stays the person's own
	// event and the relay decides whether they may make it.
	private async isWrittenByTheAgent(messageID: string): Promise<boolean> {
		const target = await this.adapter.readMessageEvent(messageID);
		return target?.pubkey === this.adapter.botPubkey;
	}

	private agentMessage(messageID: string, conversationID: string, body: string): PersonalMessage {
		const now = new Date().toISOString();
		return {
			id: messageID,
			conversationID,
			authorExternalID: this.adapter.botPubkey,
			body,
			postedAt: now,
			editedAt: now,
			reactions: [],
			attachments: [],
		};
	}

	private require(actor: ActorCredential): void {
		requireMatchingCredential(this, actor);
	}
}
