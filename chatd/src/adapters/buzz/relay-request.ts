import { getToken } from "nostr-tools/nip98";
import { finalizeEvent, type EventTemplate } from "nostr-tools/pure";
import { hexToBytes } from "nostr-tools/utils";
import { blossomBaseURL } from "./blossom.ts";
import { fetchFromRelay } from "./relay-trust.ts";

const unavailableStatuses = new Set([429, 503]);

export class RelayRequestRefused extends Error {
	constructor(
		readonly status: number,
		readonly code: string,
	) {
		super(`the relay answered ${status} ${code}`);
		this.name = "RelayRequestRefused";
	}

	get isUnavailable(): boolean {
		return unavailableStatuses.has(this.status);
	}
}

export async function askRelayAsUser(
	relayURL: string,
	userSecretHex: string,
	method: "GET" | "POST",
	pathAndQuery: string,
	body?: object,
): Promise<unknown> {
	const url = blossomBaseURL(relayURL) + pathAndQuery;
	const authorization = await getToken(url, method, (event) => signedWithNonce(event, userSecretHex), true, body);
	const headers: Record<string, string> = { Authorization: authorization };
	if (body) headers["Content-Type"] = "application/json";
	const response = await fetchFromRelay(url, { method, headers, ...(body && { body: JSON.stringify(body) }) });
	const answer: unknown = await response.json().catch(() => ({}));
	if (!response.ok) throw new RelayRequestRefused(response.status, errorCodeOf(answer));
	return answer;
}

// The relay refuses a NIP-98 event id it has seen (replay protection), and two
// identical requests in one second would share one; buzz-cli adds the same tag.
function signedWithNonce(event: EventTemplate, userSecretHex: string) {
	const tags = [...event.tags, ["nonce", crypto.randomUUID()]];
	return finalizeEvent({ ...event, tags }, hexToBytes(userSecretHex));
}

function errorCodeOf(answer: unknown): string {
	const error = isRecord(answer) ? answer.error : undefined;
	const code = isRecord(error) ? error.code : undefined;
	return typeof code === "string" ? code : "unavailable";
}

export function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function asRecord(value: unknown, what: string): Record<string, unknown> {
	if (!isRecord(value)) throw new RelayRequestRefused(502, `malformed ${what}`);
	return value;
}

export function asArray(value: unknown, what: string): unknown[] {
	if (!Array.isArray(value)) throw new RelayRequestRefused(502, `malformed ${what}`);
	return value;
}

export function optionalString(value: unknown): string | undefined {
	return typeof value === "string" && value !== "" ? value : undefined;
}
