import { expect, test } from "bun:test";

import { loadConfiguration } from "../src/configuration";

test("chatd binds where it is told, so a caller off this machine can reach it", () => {
	const configuration = loadConfiguration({
		CHATD_BOT_USER_NAME: "internkim",
		CHATD_MATTERMOST_BASE_URL: "http://127.0.0.1:8065",
		CHATD_MATTERMOST_BOT_TOKEN: "bot",
		CHATD_BLUECLAW_INGRESS_URL: "http://127.0.0.1:8080/connectors/mattermost/events",
		CHATD_LISTEN_HOSTNAME: "172.31.0.1",
	});

	expect(configuration.listenHostname).toBe("172.31.0.1");
});

test("chatd keeps to this machine when nobody says otherwise", () => {
	const configuration = loadConfiguration({
		CHATD_BOT_USER_NAME: "internkim",
		CHATD_MATTERMOST_BASE_URL: "http://127.0.0.1:8065",
		CHATD_MATTERMOST_BOT_TOKEN: "bot",
		CHATD_BLUECLAW_INGRESS_URL: "http://127.0.0.1:8080/connectors/mattermost/events",
	});

	expect(configuration.listenHostname).toBe("127.0.0.1");
});

test("chatd sends inbound events to the relay door when one is configured", () => {
	const configuration = loadConfiguration({
		CHATD_BOT_USER_NAME: "internkim",
		CHATD_MATTERMOST_BASE_URL: "http://127.0.0.1:8065",
		CHATD_MATTERMOST_BOT_TOKEN: "bot",
		CHATD_BLUECLAW_INGRESS_URL: "http://127.0.0.1:8080/connectors/mattermost/events",
		CHATD_RELAY_INBOUND_URL: "  https://relay.example.com/inbound  ",
	});

	expect(configuration.relayInboundURL).toBe("https://relay.example.com/inbound");
});

test("chatd keeps the connectors route when no relay door is named", () => {
	const configuration = loadConfiguration({
		CHATD_BOT_USER_NAME: "internkim",
		CHATD_MATTERMOST_BASE_URL: "http://127.0.0.1:8065",
		CHATD_MATTERMOST_BOT_TOKEN: "bot",
		CHATD_BLUECLAW_INGRESS_URL: "http://127.0.0.1:8080/connectors/mattermost/events",
		CHATD_RELAY_INBOUND_URL: "   ",
	});

	expect(configuration.relayInboundURL).toBeUndefined();
});

test("the key webhooks sign with is optional, and refused when it is no key", () => {
	const buzz = { CHATD_BOT_USER_NAME: "internkim", CHATD_BUZZ_RELAY_URL: "ws://127.0.0.1:3000", CHATD_BUZZ_PRIVATE_KEY: "1".repeat(64) };

	expect(loadConfiguration(buzz).buzz?.webhookPrivateKeyHex).toBeUndefined();
	expect(loadConfiguration({ ...buzz, CHATD_BUZZ_WEBHOOK_PRIVATE_KEY: "A".repeat(64) }).buzz?.webhookPrivateKeyHex).toBe("a".repeat(64));
	expect(() => loadConfiguration({ ...buzz, CHATD_BUZZ_WEBHOOK_PRIVATE_KEY: "short" })).toThrow("CHATD_BUZZ_WEBHOOK_PRIVATE_KEY must be 64 hex characters");
});

test("chatd holds the agent's messages for the file journal at the socket it is given, and for none when given none", () => {
  const buzz = { CHATD_BOT_USER_NAME: "internkim", CHATD_BUZZ_RELAY_URL: "ws://127.0.0.1:3000", CHATD_BUZZ_PRIVATE_KEY: "1".repeat(64) };

  expect(loadConfiguration({ ...buzz, CHATD_FILE_JOURNAL_SOCKET: "/run/internkim-file-follow/barrier.sock" }).buzz?.fileJournalSocketPath).toBe(
    "/run/internkim-file-follow/barrier.sock",
  );
  expect(loadConfiguration(buzz).buzz?.fileJournalSocketPath).toBeUndefined();
});
