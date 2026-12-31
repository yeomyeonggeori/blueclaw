import { requesterSigningSecret } from "../message-ownership.ts";
import { reactionContentOf } from "../mirror/reaction-emoji.ts";
import { CredentialRefused, UnsupportedByPlatform, type ActorCredential, type PersonalGateway } from "./gateway.ts";
import { personCapabilities, type PersonCapability } from "./capabilities.ts";
import { MalformedRequest } from "./parse.ts";

const buzzSecretKind = "buzz-secret";

const personCapabilityAskedAsTheRequester: Record<string, string> = {
	"requester.conversations.list": "person.conversations.list",
	"requester.channels.open.list": "person.channels.open.list",
	"requester.channel.create": "person.channel.create",
	"requester.channel.join": "person.channel.join",
	"requester.channel.leave": "person.channel.leave",
	"requester.channel.members.add": "person.channel.members.add",
	"requester.channel.member.remove": "person.channel.member.remove",
	"requester.channel.owner.set": "person.channel.owner.set",
	"requester.channel.owner.add": "person.channel.owner.add",
	"requester.channel.change": "person.channel.change",
	"requester.channel.delete": "person.channel.delete",
	"requester.message.get": "person.message.get",
	"requester.message.send": "person.message.send",
	"requester.reaction.add": "person.reaction.add",
	"requester.reaction.remove": "person.reaction.remove",
	"requester.dm.hide": "person.dm.hide",
	"requester.dm.reveal": "person.dm.reveal",
	"requester.inbox.list": "person.inbox.list",
	"requester.emoji.list": "person.emoji.list",
};

const capabilitiesNamingAnEmoji = new Set(["requester.reaction.add", "requester.reaction.remove"]);

export function requesterCapabilityNamed(
	capabilityName: string,
	admindBaseURL: string | undefined,
): PersonCapability | undefined {
	const capability = personCapabilities[personCapabilityAskedAsTheRequester[capabilityName] ?? ""];
	if (!capability) return undefined;
	const namesAnEmoji = capabilitiesNamingAnEmoji.has(capabilityName);
	return async (gateway, body, agentExternalID) => {
		const actor = await requesterActor(gateway, body, admindBaseURL);
		const request = { ...requestRecord(body), actor };
		return await capability(gateway, namesAnEmoji ? withEmojiCharacter(request) : request, agentExternalID);
	};
}

function withEmojiCharacter(request: Record<string, unknown>): Record<string, unknown> {
	if (typeof request.emoji !== "string") return request;
	return { ...request, emoji: reactionContentOf(request.emoji.trim()) };
}

async function requesterActor(
	gateway: PersonalGateway,
	body: unknown,
	admindBaseURL: string | undefined,
): Promise<ActorCredential> {
	if (gateway.credentialKind !== buzzSecretKind) {
		throw new UnsupportedByPlatform(gateway.platform, "act for the person who asked the agent");
	}
	const secret = await requesterSigningSecret(
		requestRecord(body).requesterPubkeyHex,
		admindBaseURL,
		(reason) => new CredentialRefused(reason),
	);
	return { kind: gateway.credentialKind, secret };
}

function requestRecord(body: unknown): Record<string, unknown> {
	if (typeof body !== "object" || body === null || Array.isArray(body)) {
		throw new MalformedRequest("expected a JSON object");
	}
	return body as Record<string, unknown>;
}
