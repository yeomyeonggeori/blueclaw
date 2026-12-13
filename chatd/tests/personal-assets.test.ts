import { afterEach, describe, expect, test } from "bun:test";
import { verifyEvent } from "nostr-tools/pure";
import { createOutboundHandler } from "../src/outbound.ts";
import { createBuzzPersonalGateway } from "../src/personal/buzz.ts";
import { createMattermostPersonalGateway } from "../src/personal/mattermost.ts";
import type { ChatdConfiguration } from "../src/configuration.ts";

const baseURL = "https://mattermost.test";
const configuration = {} as ChatdConfiguration;
const adapters = { mattermost: {}, buzz: {} } as never;
const gateways = {
	mattermost: createMattermostPersonalGateway(baseURL),
	buzz: createBuzzPersonalGateway({} as never, {} as never),
};
const actor = { kind: "mattermost-token", secret: "a-members-own-token" };
const buzzSecretHex = "1".repeat(64);
const realFetch = globalThis.fetch;

type Seen = { url: string; authorization: string | null };

function serveMattermost(): Seen[] {
	const seen: Seen[] = [];
	globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
		const url = String(input);
		seen.push({ url, authorization: new Headers(init?.headers).get("Authorization") });
		return Response.json([{ id: "emoji-1", name: "shipit" }]);
	}) as typeof fetch;
	return seen;
}

function call(platform: string, capability: string, body: unknown): Promise<Response> {
	const handler = createOutboundHandler(adapters, configuration, gateways);
	return handler(
		new Request(`http://127.0.0.1/v1/platform/${platform}/${capability}`, {
			method: "POST",
			body: JSON.stringify(body),
		}),
	);
}

afterEach(() => {
	globalThis.fetch = realFetch;
});

describe("a person's assets are read with that person's own credential", () => {
	test("listing emoji carries the member token and draws nothing", async () => {
		const seen = serveMattermost();

		const answer = await call("mattermost", "person.emoji.list", { actor });

		expect(await answer.json()).toEqual({ emoji: [{ name: "shipit" }] });
		expect(seen).toHaveLength(1);
		expect(seen[0]?.authorization).toBe("Bearer a-members-own-token");
	});

	test.each([
		["a key the relay does not know is a failure", 401, 502, (url: string) => `buzz answered 401 for ${url}`],
		["a file outside the person's conversations is not there for them", 404, 404, (url: string) => `${url} is not a file this person may read`],
	])("%s", async (_said, relayed, answered, reason) => {
		const attachmentURL = `https://relay.test/media/${"b".repeat(64)}.png`;
		globalThis.fetch = (async (_input: RequestInfo | URL) => new Response("refused", { status: relayed })) as typeof fetch;
		const relayGateways = {
			...gateways,
			buzz: createBuzzPersonalGateway({} as never, { relayURL: "wss://relay.test" }),
		};
		const handler = createOutboundHandler(adapters, configuration, relayGateways);

		const answer = await handler(
			new Request("http://127.0.0.1/v1/platform/buzz/person.media.read", {
				method: "POST",
				body: JSON.stringify({
					actor: { kind: "buzz-secret", secret: buzzSecretHex },
					mediaURL: attachmentURL,
					range: "bytes=0-15",
				}),
			}),
		);

		expect(answer.status).toBe(answered);
		expect(await answer.json()).toEqual({ error: reason(attachmentURL) });
	});

	test("a relay-served attachment is read one range at a time with a signed blossom get authorization", async () => {
		const digest = "a".repeat(64);
		const attachmentURL = `https://relay.test/media/${digest}.png`;
		const seen: Seen[] = [];
		const rangesAsked: (string | null)[] = [];
		globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
			seen.push({ url: String(input), authorization: new Headers(init?.headers).get("Authorization") });
			rangesAsked.push(new Headers(init?.headers).get("Range"));
			return new Response(new Uint8Array(16).fill(7), {
				status: 206,
				headers: { "content-type": "image/png", "content-length": "16", "content-range": "bytes 0-15/16" },
			});
		}) as typeof fetch;
		const relayGateways = {
			...gateways,
			buzz: createBuzzPersonalGateway({} as never, { relayURL: "wss://relay.test" }),
		};
		const handler = createOutboundHandler(adapters, configuration, relayGateways);

		const answer = await handler(
			new Request("http://127.0.0.1/v1/platform/buzz/person.media.read", {
				method: "POST",
				body: JSON.stringify({
					actor: { kind: "buzz-secret", secret: buzzSecretHex },
					mediaURL: attachmentURL,
					range: "bytes=0-15",
				}),
			}),
		);

		expect(answer.headers.get("content-type")).toBe("image/png");
		expect(answer.status).toBe(206);
		expect(answer.headers.get("content-range")).toBe("bytes 0-15/16");
		expect(new Uint8Array(await answer.arrayBuffer())).toEqual(new Uint8Array(16).fill(7));
		expect(seen).toHaveLength(1);
		expect(rangesAsked).toEqual(["bytes=0-15"]);
		const authorization = seen[0]?.authorization ?? "";
		expect(authorization.startsWith("Nostr ")).toBe(true);
		const authEvent = JSON.parse(
			Buffer.from(authorization.slice("Nostr ".length), "base64").toString(),
		) as { kind: number; content: string; tags: string[][] };
		expect(authEvent.kind).toBe(24242);
		expect(authEvent.content).toBe("get");
		expect(authEvent.tags).toContainEqual(["t", "get"]);
		expect(authEvent.tags).toContainEqual(["x", digest]);
		expect(authEvent.tags).toContainEqual(["server", "https://relay.test"]);
		expect(verifyEvent(authEvent as never)).toBe(true);
	});
});
