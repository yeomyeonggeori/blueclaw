import { describe, expect, test } from "bun:test";
import { BuzzAdapter } from "../src/adapters/buzz/adapter.ts";
import { pubkeyFromSecret } from "../src/adapters/buzz/user-session.ts";
import { createBuzzPersonalGateway } from "../src/personal/buzz.ts";

const AGENT_PUBKEY = "9".repeat(64);
const PERSON_SECRET = "2".repeat(64);
const COLLEAGUE_PUBKEY = "e".repeat(64);
const PROFILE_KIND = 0;

function profileOf(pubkey: string, content: Record<string, string>) {
	return { id: `profile-${pubkey}`, pubkey, created_at: 100, kind: PROFILE_KIND, tags: [], content: JSON.stringify(content), sig: "" };
}

function gatewayOver(profiles: ReturnType<typeof profileOf>[]) {
	const adapter = new BuzzAdapter({
		relayURL: "wss://people.test",
		privateKeyHex: "1".repeat(64),
		botDisplayName: "internkim",
	});
	(adapter as unknown as { relay: unknown }).relay = { pubkeyHex: AGENT_PUBKEY, query: async () => profiles };
	return createBuzzPersonalGateway(adapter, { relayURL: "wss://people.test" });
}

describe("the people a person lists on buzz", () => {
	test("include the person asking, with the picture their profile names", async () => {
		const personPubkey = pubkeyFromSecret(PERSON_SECRET);
		const gateway = gatewayOver([
			profileOf(personPubkey, { name: "이샘플", picture: "https://people.test/media/sample.png" }),
			profileOf(COLLEAGUE_PUBKEY, { name: "박예시" }),
			profileOf(AGENT_PUBKEY, { name: "internkim" }),
		]);

		const people = await gateway.listPeople({ kind: "buzz-secret", secret: PERSON_SECRET });

		expect(people).toEqual([
			{ externalID: COLLEAGUE_PUBKEY, name: "박예시", avatarURL: undefined },
			{ externalID: personPubkey, name: "이샘플", avatarURL: "https://people.test/media/sample.png" },
		]);
	});
});
