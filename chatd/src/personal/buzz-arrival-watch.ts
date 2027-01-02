import { asAHostService } from "../service-credential.ts";
import { createBuzzRelayClient, type BuzzRelayClient } from "../adapters/buzz/relay-client.ts";
import {
	attachmentsOf,
	listUserConversations,
	pubkeyFromSecret,
	unreactedMessageOf,
	type UserConversation,
} from "../adapters/buzz/user-session.ts";
import { EDIT_MESSAGE_KIND, firstTagValue, threadTagsOf, type BuzzEvent } from "../adapters/buzz/types.ts";
import { mentionsOf } from "../adapters/buzz/user-mentions.ts";
import { publisherClockAllowanceSeconds } from "../adapters/buzz/publisher-clock.ts";
import { TYPING_INDICATOR_KIND } from "../adapters/buzz/user-typing.ts";
import { DELETE_MESSAGE_KIND, EVENT_DELETION_KIND, REACTION_KIND, isAbout } from "../adapters/buzz/deletions.ts";
import { saysTypingStopped, webhookThatWrote } from "../event-tags.ts";
import { arrivalPreviewOf, type AttachmentKind } from "./arrival-preview.ts";
import type { PersonalMessage } from "./gateway.ts";
import { personalMessageOf, webhookFieldOf } from "./personal-message.ts";

const STREAM_MESSAGE_KIND = 9;
const MEMBER_ADDED_NOTIFICATION_KIND = 44100;
const MEMBER_REMOVED_NOTIFICATION_KIND = 44101;
const SYSTEM_MESSAGE_KIND = 40099;
const EDIT_METADATA_KIND = 9002;
const MESSAGE_CHANGE_KINDS = new Set([REACTION_KIND, EVENT_DELETION_KIND, DELETE_MESSAGE_KIND, EDIT_MESSAGE_KIND]);
const renewalWindowMilliseconds = 10 * 60_000;
const freshnessSeconds = 10 * 60;
const typingFreshnessSeconds = 8;
const rememberedEventLimit = 10_000;

export type ConversationKind = "dm" | "group";

export type Arrival = {
	conversationID: string;
	conversationKind?: ConversationKind;
	messageID: string;
	authorExternalID: string;
	authorIsTheAgent?: true;
	authorName?: string;
	recipientExternalIDs: string[];
	preview: string;
	attachmentKinds: AttachmentKind[];
	pictureDigest: string;
	pictureContentType: string;
	message?: PersonalMessage;
};

export type Typing = {
	conversationID: string;
	threadRootID?: string;
	isStopped?: boolean;
	authorExternalID: string;
	recipientExternalIDs: string[];
};

export type Withdrawal = {
	conversationID: string;
	messageID: string;
	authorExternalID: string;
	recipientExternalIDs: string[];
};

export type ChangeSubject = "message" | "channel";

export type Change = {
	subject: ChangeSubject;
	conversationID: string;
	authorExternalID: string;
	recipientExternalIDs: string[];
};

export type AttachmentNaming = {
	conversationID: string;
	messageID: string;
	digests: string[];
};

export type ArrivalWatchDependencies = {
	openRelay: (userSecretHex: string) => BuzzRelayClient;
	listConversations: (userSecretHex: string) => Promise<UserConversation[]>;
	tell: (arrivalsURL: string, arrival: Arrival) => Promise<void>;
	tellTyping: (typingURL: string, typing: Typing) => Promise<void>;
	tellWithdrawal: (withdrawalsURL: string, withdrawal: Withdrawal) => Promise<void>;
	tellAttachments: (attachmentsURL: string, naming: AttachmentNaming) => Promise<void>;
	tellChange: (changesURL: string, change: Change) => Promise<void>;
	now: () => number;
	agentExternalID?: string;
};

type Watcher = {
	userSecretHex: string;
	relay: BuzzRelayClient;
	connecting: Promise<void>;
	participantsByChannel: Map<string, string[]>;
	conversationKindByChannel: Map<string, ConversationKind>;
	subscribedChannelIDs: Set<string>;
	listedAtSeconds: number;
	listingsStarted: number;
	listingsApplied: number;
	renewedAt: number;
};

export function createBuzzArrivalWatch(
	relayURL: string,
	authTagJSON: string | undefined,
	agentExternalID: string,
): BuzzArrivalWatch {
	return new BuzzArrivalWatch({
		openRelay: (userSecretHex) => createBuzzRelayClient(relayURL, userSecretHex, authTagJSON),
		listConversations: (userSecretHex) => listUserConversations(relayURL, userSecretHex, { withProfiles: false }),
		tell: postToTheRelay,
		tellTyping: postToTheRelay,
		tellWithdrawal: postToTheRelay,
		tellAttachments: postToTheRelay,
		tellChange: postToTheRelay,
		now: () => Date.now(),
		agentExternalID,
	});
}

export class BuzzArrivalWatch {
	private readonly watchers = new Map<string, Watcher>();
	private readonly toldEventIDs = new Set<string>();
	private readonly namingVersions = new Map<string, number>();
	private readonly namingsBeingTold = new Map<string, Promise<void>>();
	private arrivalsURL = "";
	private typingURL = "";
	private withdrawalsURL = "";
	private attachmentsURL = "";
	private changesURL = "";

	constructor(private readonly dependencies: ArrivalWatchDependencies) {}

	async watch(
		userSecretHex: string,
		arrivalsURL: string,
		typingURL = "",
		withdrawalsURL = "",
		attachmentsURL = "",
		changesURL = "",
	): Promise<void> {
		this.changesURL = changesURL;
		this.arrivalsURL = arrivalsURL;
		this.typingURL = typingURL;
		this.withdrawalsURL = withdrawalsURL;
		this.attachmentsURL = attachmentsURL;
		this.closeUnrenewed();
		const pubkey = pubkeyFromSecret(userSecretHex);
		const watcher = this.watchers.get(pubkey) ?? this.open(pubkey, userSecretHex);
		watcher.renewedAt = this.dependencies.now();
		try {
			await watcher.connecting;
		} catch (reason) {
			this.close(pubkey, watcher);
			throw reason;
		}
		await this.followConversations(watcher);
	}

	watchedCount(): number {
		return this.watchers.size;
	}

	closeEvery(): void {
		for (const [pubkey, watcher] of this.watchers) this.close(pubkey, watcher);
	}

	private close(pubkey: string, watcher: Watcher): void {
		if (this.watchers.get(pubkey) !== watcher) return;
		this.watchers.delete(pubkey);
		watcher.relay.disconnect();
	}

	private open(pubkey: string, userSecretHex: string): Watcher {
		const relay = this.dependencies.openRelay(userSecretHex);
		const openedAtSeconds = this.nowSeconds();
		const watcher: Watcher = {
			userSecretHex,
			relay,
			connecting: relay.connectUnlessRestricted().then(() =>
				relay.subscribe(
					[
						{
							kinds: [MEMBER_ADDED_NOTIFICATION_KIND, MEMBER_REMOVED_NOTIFICATION_KIND],
							"#p": [pubkey],
							since: openedAtSeconds,
						},
					],
					(event) => {
						this.membershipChanged(pubkey, event);
						void this.followConversations(watcher).catch((reason) => reportWatchFailure(pubkey, reason));
					},
				),
			),
			participantsByChannel: new Map(),
			conversationKindByChannel: new Map(),
			subscribedChannelIDs: new Set(),
			listedAtSeconds: openedAtSeconds,
			listingsStarted: 0,
			listingsApplied: 0,
			renewedAt: this.dependencies.now(),
		};
		this.watchers.set(pubkey, watcher);
		return watcher;
	}

	private async followConversations(watcher: Watcher): Promise<void> {
		const listingStartedAt = this.nowSeconds();
		watcher.listingsStarted += 1;
		const listing = watcher.listingsStarted;
		const conversations = await this.dependencies.listConversations(watcher.userSecretHex);
		if (listing !== watcher.listingsStarted) return;
		watcher.listingsApplied = listing;
		watcher.participantsByChannel = new Map(
			conversations.map((conversation) => [conversation.channelID, conversation.participantPubkeyHexes]),
		);
		watcher.conversationKindByChannel = new Map(
			conversations.map((conversation): [string, ConversationKind] => [conversation.channelID, conversation.isDM ? "dm" : "group"]),
		);
		const joinedChannelIDs = [...watcher.participantsByChannel.keys()].filter(
			(channelID) => !watcher.subscribedChannelIDs.has(channelID),
		);
		for (const channelID of joinedChannelIDs) watcher.subscribedChannelIDs.add(channelID);
		if (joinedChannelIDs.length > 0) {
			watcher.relay.subscribe(
				[{ kinds: this.watchedKinds(), "#h": joinedChannelIDs, since: watcher.listedAtSeconds - publisherClockAllowanceSeconds }],
				(event) => this.heard(watcher, event),
			);
		}
		watcher.listedAtSeconds = listingStartedAt;
	}

	private watchedKinds(): number[] {
		return [
			STREAM_MESSAGE_KIND,
			EDIT_MESSAGE_KIND,
			SYSTEM_MESSAGE_KIND,
			...(this.typingURL ? [TYPING_INDICATOR_KIND] : []),
			...(this.withdrawalsURL || this.attachmentsURL || this.changesURL ? [DELETE_MESSAGE_KIND] : []),
			...(this.changesURL ? [REACTION_KIND, EVENT_DELETION_KIND, EDIT_METADATA_KIND] : []),
		];
	}

	private heard(watcher: Watcher, event: BuzzEvent): void {
		const channelID = firstTagValue(event, "h");
		if (!channelID || !watcher.participantsByChannel.has(channelID)) return;
		if (this.toldEventIDs.has(event.id)) return;
		this.namedAttachments(channelID, event);
		if (event.kind === SYSTEM_MESSAGE_KIND) this.membershipMayHaveChanged(watcher, event);
		if (event.kind === STREAM_MESSAGE_KIND) this.arrived(watcher, channelID, event);
		if (event.kind === EDIT_MESSAGE_KIND) this.edited(watcher, channelID, event);
		if (event.kind === TYPING_INDICATOR_KIND) this.typed(watcher, channelID, event);
		if (event.kind === DELETE_MESSAGE_KIND) this.withdrawn(watcher, channelID, event);
		if (MESSAGE_CHANGE_KINDS.has(event.kind)) this.changed(watcher, "message", channelID, event);
		if (event.kind === EDIT_METADATA_KIND) this.changed(watcher, "channel", channelID, event);
	}

	private changed(watcher: Watcher, subject: ChangeSubject, channelID: string, event: BuzzEvent): void {
		this.tellChange(subject, channelID, event, watcher.participantsByChannel.get(channelID) ?? []);
	}

	private membershipChanged(pubkey: string, event: BuzzEvent): void {
		const channelID = firstTagValue(event, "h");
		if (!channelID || this.toldEventIDs.has(`${event.id}:${pubkey}`)) return;
		this.remember(`${event.id}:${pubkey}`);
		this.tellChange("channel", channelID, event, [pubkey]);
	}

	private tellChange(subject: ChangeSubject, channelID: string, event: BuzzEvent, recipientExternalIDs: string[]): void {
		if (!this.changesURL || this.nowSeconds() - event.created_at > freshnessSeconds) return;
		this.remember(event.id);
		const change: Change = { subject, conversationID: channelID, authorExternalID: event.pubkey, recipientExternalIDs };
		void this.dependencies
			.tellChange(this.changesURL, change)
			.catch((reason) => reportWatchFailure(`${subject} change ${event.id} in ${channelID}`, reason));
	}

	private membershipMayHaveChanged(watcher: Watcher, event: BuzzEvent): void {
		if (this.nowSeconds() - event.created_at > freshnessSeconds) return;
		void this.followConversations(watcher).catch((reason) => reportWatchFailure(`conversations after ${event.id}`, reason));
	}

	private namedAttachments(channelID: string, event: BuzzEvent): void {
		const naming = this.attachmentsURL ? attachmentNamingOf(channelID, event) : null;
		if (!naming || this.nowSeconds() - event.created_at > freshnessSeconds) return;
		this.remember(event.id);
		if (!this.recordedAsTheNewestNaming(naming.messageID, namingVersionOf(event))) return;
		this.tellNamingAfterTheOneBefore(channelID, naming);
	}

	private recordedAsTheNewestNaming(messageID: string, version: number): boolean {
		if (version < (this.namingVersions.get(messageID) ?? Number.NEGATIVE_INFINITY)) return false;
		this.namingVersions.delete(messageID);
		this.namingVersions.set(messageID, version);
		if (this.namingVersions.size > rememberedEventLimit) {
			const oldest = this.namingVersions.keys().next().value;
			if (oldest !== undefined) this.namingVersions.delete(oldest);
		}
		return true;
	}

	private tellNamingAfterTheOneBefore(channelID: string, naming: AttachmentNaming): void {
		const tell = () =>
			this.dependencies
				.tellAttachments(this.attachmentsURL, naming)
				.catch((reason) => reportWatchFailure(`attachments of ${naming.messageID} in ${channelID}`, reason));
		const before = this.namingsBeingTold.get(naming.messageID);
		const telling = before ? before.then(tell) : tell();
		this.namingsBeingTold.set(naming.messageID, telling);
		void telling.then(() => {
			if (this.namingsBeingTold.get(naming.messageID) === telling) this.namingsBeingTold.delete(naming.messageID);
		});
	}

	private withdrawn(watcher: Watcher, channelID: string, event: BuzzEvent): void {
		if (!this.withdrawalsURL || isAbout(event, REACTION_KIND)) return;
		if (this.nowSeconds() - event.created_at > freshnessSeconds) return;
		const messageID = firstTagValue(event, "e");
		if (!messageID) return;
		this.remember(event.id);
		const withdrawal: Withdrawal = {
			conversationID: channelID,
			messageID,
			authorExternalID: event.pubkey,
			recipientExternalIDs: watcher.participantsByChannel.get(channelID) ?? [],
		};
		void this.dependencies
			.tellWithdrawal(this.withdrawalsURL, withdrawal)
			.catch((reason) => reportWatchFailure(`withdrawal of ${messageID} in ${channelID}`, reason));
	}

	private typed(watcher: Watcher, channelID: string, event: BuzzEvent): void {
		if (!this.typingURL) return;
		if (this.nowSeconds() - event.created_at > typingFreshnessSeconds) return;
		this.remember(event.id);
		const { rootEventId } = threadTagsOf(event);
		const typing: Typing = {
			conversationID: channelID,
			...(rootEventId ? { threadRootID: rootEventId } : {}),
			...(saysTypingStopped(event.tags) ? { isStopped: true } : {}),
			authorExternalID: event.pubkey,
			recipientExternalIDs: watcher.participantsByChannel.get(channelID) ?? [],
		};
		void this.dependencies
			.tellTyping(this.typingURL, typing)
			.catch((reason) => reportWatchFailure(`typing by ${event.pubkey} in ${channelID}`, reason));
	}

	private arrived(watcher: Watcher, channelID: string, event: BuzzEvent): void {
		if (this.nowSeconds() - event.created_at > freshnessSeconds) return;
		this.remember(event.id);
		const arrival: Arrival = {
			conversationID: channelID,
			...conversationKindOf(watcher, channelID),
			messageID: event.id,
			authorExternalID: event.pubkey,
			...this.authorshipOf(event),
			recipientExternalIDs: watcher.participantsByChannel.get(channelID) ?? [],
			...arrivalPreviewOf(event),
			...(watcher.listingsApplied === watcher.listingsStarted
				? { message: this.carriedMessageOf(event, channelID) }
				: {}),
		};
		void this.dependencies
			.tell(this.arrivalsURL, arrival)
			.catch((reason) => reportWatchFailure(`message ${event.id} in ${channelID}`, reason));
	}

	private edited(watcher: Watcher, channelID: string, event: BuzzEvent): void {
		if (this.nowSeconds() - event.created_at > freshnessSeconds) return;
		const messageID = firstTagValue(event, "e");
		if (!messageID) return;
		const mentioned = mentionsOf(event);
		const participants = watcher.participantsByChannel.get(channelID) ?? [];
		const recipientExternalIDs = mentioned.isEveryone
			? participants
			: participants.filter((participant) => mentioned.pubkeyHexes.includes(participant));
		if (recipientExternalIDs.length === 0) return;
		this.remember(event.id);
		const arrival: Arrival = {
			conversationID: channelID,
			...conversationKindOf(watcher, channelID),
			messageID,
			authorExternalID: event.pubkey,
			...this.authorshipOf(event),
			recipientExternalIDs,
			...arrivalPreviewOf(event),
		};
		void this.dependencies
			.tell(this.arrivalsURL, arrival)
			.catch((reason) => reportWatchFailure(`edit of ${messageID} in ${channelID}`, reason));
	}

	private carriedMessageOf(event: BuzzEvent, channelID: string): PersonalMessage {
		const message = { ...unreactedMessageOf(event, channelID), reactions: [] };
		return { ...personalMessageOf(message), ...webhookFieldOf(message, this.dependencies.agentExternalID) };
	}

	private authorshipOf(event: BuzzEvent): { authorIsTheAgent?: true; authorName?: string } {
		const agentExternalID = this.dependencies.agentExternalID;
		if (!agentExternalID || event.pubkey !== agentExternalID) return {};
		const authorName = webhookThatWrote(event, agentExternalID);
		return authorName ? { authorName } : { authorIsTheAgent: true };
	}

	private remember(eventID: string): void {
		this.toldEventIDs.add(eventID);
		if (this.toldEventIDs.size <= rememberedEventLimit) return;
		const oldest = this.toldEventIDs.values().next().value;
		if (oldest !== undefined) this.toldEventIDs.delete(oldest);
	}

	private closeUnrenewed(): void {
		const oldestRenewal = this.dependencies.now() - renewalWindowMilliseconds;
		for (const [pubkey, watcher] of this.watchers) {
			if (watcher.renewedAt < oldestRenewal) this.close(pubkey, watcher);
		}
	}

	private nowSeconds(): number {
		return Math.floor(this.dependencies.now() / 1000);
	}
}

function conversationKindOf(watcher: Watcher, channelID: string): { conversationKind?: ConversationKind } {
	const conversationKind = watcher.conversationKindByChannel.get(channelID);
	return conversationKind ? { conversationKind } : {};
}

function namingVersionOf(event: BuzzEvent): number {
	if (event.kind === DELETE_MESSAGE_KIND) return Number.POSITIVE_INFINITY;
	return event.created_at * 2 + (event.kind === EDIT_MESSAGE_KIND ? 1 : 0);
}

const mediaDigestPattern = /\/media\/([0-9a-f]{64})(?:\.[^/]*)?$/;

function digestNamedBy(attachment: { url: string; digest: string }): string {
	return URL.parse(attachment.url)?.pathname.match(mediaDigestPattern)?.[1] ?? attachment.digest;
}

export function attachmentNamingOf(channelID: string, event: BuzzEvent): AttachmentNaming | null {
	if (event.kind === DELETE_MESSAGE_KIND) {
		const messageID = firstTagValue(event, "e");
		if (!messageID || isAbout(event, REACTION_KIND)) return null;
		return { conversationID: channelID, messageID, digests: [] };
	}
	if (event.kind !== STREAM_MESSAGE_KIND && event.kind !== EDIT_MESSAGE_KIND) return null;
	const digests = [...new Set(attachmentsOf(event).map(digestNamedBy).filter(Boolean))];
	if (event.kind === STREAM_MESSAGE_KIND) return digests.length > 0 ? { conversationID: channelID, messageID: event.id, digests } : null;
	const messageID = firstTagValue(event, "e");
	return messageID ? { conversationID: channelID, messageID, digests } : null;
}

async function postToTheRelay(url: string, heard: Arrival | Typing | Withdrawal | AttachmentNaming | Change): Promise<void> {
	const response = await fetch(url, asAHostService({
		method: "POST",
		headers: { "Content-Type": "application/json" },
		body: JSON.stringify(heard),
		signal: AbortSignal.timeout(10_000),
	}));
	if (response.ok) return;
	throw new Error(`the relay answered ${response.status} at ${url}: ${await response.text()}`);
}

function reportWatchFailure(subject: string, reason: unknown): void {
	console.error("[arrival-watch]", subject, reason instanceof Error ? reason.message : String(reason));
}
